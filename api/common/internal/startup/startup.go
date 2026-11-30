// Package startup waits for dependencies a new instance cannot reach yet.
package startup

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// A new Cloud Run revision on Direct VPC egress has no outbound route for its first 40 to 55 s; the startup probe
// allows 240 s, and one attempt can run 10 s past the deadline.
const (
	Budget   = 150 * time.Second
	Interval = 5 * time.Second
	Attempt  = 10 * time.Second
)

// Policy is one deadline shared by every dependency a process waits for.
type Policy struct {
	Deadline time.Time
	Interval time.Duration
	Attempt  time.Duration
}

func Default() Policy {
	return Policy{Deadline: time.Now().Add(Budget), Interval: Interval, Attempt: Attempt}
}

// Dep is one dependency: Ping returns nil once it answers. A Dep that is not Required only logs when the deadline passes.
type Dep struct {
	Name     string
	Ping     func(context.Context) error
	Required bool
}

// Wait pings each dep until it answers or the deadline passes; every dep gets at least one attempt.
func (p Policy) Wait(ctx context.Context, deps ...Dep) error {
	for _, d := range deps {
		err := p.until(ctx, d)
		switch {
		case err == nil:
		case d.Required:
			return fmt.Errorf("%s not reachable: %w", d.Name, err)
		default:
			slog.Warn("dependency not reachable at startup; continuing", "dependency", d.Name, "error", err.Error())
		}
	}
	return nil
}

func (p Policy) until(ctx context.Context, d Dep) error {
	for {
		attempt, cancel := context.WithTimeout(ctx, p.Attempt)
		err := d.Ping(attempt)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !time.Now().Add(p.Interval).Before(p.Deadline) {
			return err
		}
		slog.Warn("dependency not reachable yet", "dependency", d.Name, "error", err.Error())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.Interval):
		}
	}
}
