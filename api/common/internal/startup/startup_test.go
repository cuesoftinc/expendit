package startup

import (
	"context"
	"errors"
	"testing"
	"time"
)

var errAway = errors.New("no route to host")

func quick(budget time.Duration) Policy {
	return Policy{Deadline: time.Now().Add(budget), Interval: time.Millisecond, Attempt: time.Second}
}

type flaky struct{ failures, calls int }

func (f *flaky) ping(context.Context) error {
	f.calls++
	if f.calls <= f.failures {
		return errAway
	}
	return nil
}

func TestWaitRetriesUntilTheDependencyAnswers(t *testing.T) {
	f := &flaky{failures: 3}
	if err := quick(time.Minute).Wait(context.Background(), Dep{Name: "database", Ping: f.ping, Required: true}); err != nil {
		t.Fatal(err)
	}
	if f.calls != 4 {
		t.Fatalf("calls = %d, want 4", f.calls)
	}
}

func TestWaitGivesUpOnARequiredDependencyOnceTheDeadlinePasses(t *testing.T) {
	f := &flaky{failures: 1 << 30}
	err := quick(30*time.Millisecond).Wait(context.Background(), Dep{Name: "database", Ping: f.ping, Required: true})
	if !errors.Is(err, errAway) {
		t.Fatalf("err = %v, want the last ping error", err)
	}
	if f.calls < 2 {
		t.Fatalf("calls = %d, want more than one attempt", f.calls)
	}
}

func TestWaitContinuesPastAnOptionalDependency(t *testing.T) {
	f := &flaky{failures: 1 << 30}
	if err := quick(10*time.Millisecond).Wait(context.Background(), Dep{Name: "redis", Ping: f.ping}); err != nil {
		t.Fatalf("an optional dependency failed the start: %v", err)
	}
}

func TestEveryDependencyGetsOneAttemptAfterTheDeadline(t *testing.T) {
	late := &flaky{}
	err := quick(-time.Second).Wait(context.Background(), Dep{Name: "kafka", Ping: late.ping, Required: true})
	if err != nil || late.calls != 1 {
		t.Fatalf("err = %v, calls = %d, want one attempt that lands", err, late.calls)
	}
}

func TestEachAttemptIsBounded(t *testing.T) {
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	p := Policy{Deadline: time.Now().Add(50 * time.Millisecond), Interval: time.Millisecond, Attempt: 5 * time.Millisecond}
	started := time.Now()
	if err := p.Wait(context.Background(), Dep{Name: "database", Ping: hang, Required: true}); err == nil {
		t.Fatal("a dependency that never answers passed")
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("an attempt outlived its bound")
	}
}

func TestWaitStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &flaky{failures: 1 << 30}
	if err := quick(time.Minute).Wait(ctx, Dep{Name: "database", Ping: f.ping, Required: true}); err == nil {
		t.Fatal("a cancelled start passed")
	}
}
