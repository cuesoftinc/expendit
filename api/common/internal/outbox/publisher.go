// Package outbox publishes rows written by business transactions (§6.6).
// Every instance publishes; a short lease keeps them off each other's rows, and
// a row is marked published only after the bus (Kafka or Pub/Sub) acknowledged
// it. On Kafka, a flush ends by settling the services that consume what it
// sent (§16 I-16); on Pub/Sub nothing needs settling, so Wake is nil.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/cuesoftinc/expendit/api/common/internal/bus"
	"github.com/cuesoftinc/expendit/api/common/internal/repository"
)

const (
	batchSize = 100
	// publishLease outlives sendBudget, so a batch still being sent is never
	// leased to another pass.
	publishLease   = time.Minute
	sendBudget     = publishLease - 20*time.Second
	releaseTimeout = 5 * time.Second
	// lockWait bounds how long a caller waits for the batch another caller is
	// sending.
	lockWait     = sendBudget + releaseTimeout
	markAttempts = 3
)

// gate lets one caller in at a time and gives up when its context ends, which
// a sync.Mutex cannot; the zero value is ready.
type gate struct {
	once sync.Once
	ch   chan struct{}
}

func (g *gate) acquire(ctx context.Context) error {
	g.once.Do(func() { g.ch = make(chan struct{}, 1) })
	select {
	case g.ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *gate) release() { <-g.ch }

// Sender is the part of bus.Producer the publisher uses.
type Sender interface {
	Message(ctx context.Context, out bus.Outgoing) (bus.Message, error)
	Write(ctx context.Context, msgs ...bus.Message) error
}

type Publisher struct {
	DB       *repository.DB
	Producer Sender
	Interval time.Duration
	// Wake is called once per flush with the events it published, and
	// returns once the services that consume them have answered; nil on pubsub.
	Wake    func(ctx context.Context, sent map[string]int)
	healthy bool
	// mu runs one batch at a time in this process, holding no connection while
	// a second caller waits, so a request that flushes still finds its rows
	// published when it answers; a waiter stops when its context or lockWait ends.
	mu gate
	// batch publishes one batch; tests replace it.
	batch func(ctx context.Context) (map[string]int, int, error)
}

func (p *Publisher) Healthy() bool { return p.healthy }

// Run flushes every Interval until ctx ends: where CPU is always allocated.
// On request-based CPU nothing runs it; requests and settles call Flush.
func (p *Publisher) Run(ctx context.Context) {
	ticker := time.NewTicker(p.Interval)
	defer ticker.Stop()
	for {
		if _, err := p.Flush(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("outbox publish failed; will retry", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Flush publishes batches until the outbox is empty, then settles the
// consumers of what it sent. The bus being down leaves rows queued (§9.2).
func (p *Publisher) Flush(ctx context.Context) (int, error) {
	batch := p.batch
	if batch == nil {
		batch = p.publishBatch
	}
	sent := map[string]int{}
	total := 0
	var err error
	for {
		var got map[string]int
		var n int
		got, n, err = batch(ctx)
		for event, count := range got {
			sent[event] += count
		}
		total += n
		if err != nil || n < batchSize {
			break
		}
	}
	p.healthy = err == nil
	if len(sent) > 0 && p.Wake != nil {
		p.Wake(ctx, sent)
	}
	return total, err
}

// publishBatch leases, sends and marks one batch; the lease and the mark each
// hold the connection for one statement and the storage and bus calls in
// between hold none.
func (p *Publisher) publishBatch(ctx context.Context) (map[string]int, int, error) {
	waitCtx, cancel := context.WithTimeout(ctx, lockWait)
	err := p.mu.acquire(waitCtx)
	cancel()
	if err != nil {
		return nil, 0, err
	}
	defer p.mu.release()
	// The owner token keeps a pass whose lease lapsed from freeing or marking
	// rows another pass has leased since.
	owner := uuid.NewString()
	var rows []repository.OutboxRow
	if err := p.DB.AsSystem(ctx, func(tx pgx.Tx) (err error) {
		rows, err = repository.LeaseOutbox(ctx, tx, batchSize, publishLease, owner)
		return err
	}); err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	ids, err := p.send(ctx, rows)
	if err != nil {
		p.release(ctx, rows, owner)
		return nil, 0, err
	}
	if err := p.mark(ctx, ids, owner); err != nil {
		return nil, 0, err
	}
	perEvent := map[string]int{}
	for _, row := range rows {
		perEvent[row.Event]++
	}
	for event, count := range perEvent {
		slog.Info("published to the bus", "step", "outbox", "event", event, "topic", bus.TopicFor[event], "messages", count)
	}
	return perEvent, len(rows), nil
}

// mark records the sent rows, retrying at once: a mark that fails would leave
// sent rows leased until the lease lapses and then send them again. The mark
// does not stop when ctx does, or a sent batch would go out twice.
func (p *Publisher) mark(ctx context.Context, ids []int64, owner string) (err error) {
	for attempt := 0; attempt < markAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 250 * time.Millisecond)
		}
		mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		err = p.DB.AsSystem(mctx, func(tx pgx.Tx) error { return repository.MarkPublished(mctx, tx, ids, owner) })
		cancel()
		if err == nil {
			return nil
		}
		slog.Warn("outbox mark failed; retrying", "attempt", attempt+1, "error", err)
	}
	return err
}

// send builds and writes the leased rows within the lease and returns the ids
// to mark published. A crash before the mark re-sends after the lease; the
// claim-check object is reused (ClaimKey) and the consumers are idempotent
// (system-design.md §9.2).
func (p *Publisher) send(ctx context.Context, rows []repository.OutboxRow) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, sendBudget)
	defer cancel()
	msgs := make([]bus.Message, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		msg, err := p.Producer.Message(ctx, bus.Outgoing{Event: row.Event, Key: row.Key, RequestID: row.RequestID,
			ClaimKey: ClaimKey(row), Data: row.Payload})
		if errors.Is(err, bus.ErrContract) {
			// A row that fails its schema can never be sent; park it
			// as published so it doesn't block the queue, and say so.
			slog.Error("outbox row violates the contract; skipped", "id", row.ID, "event", row.Event, "error", err)
			ids = append(ids, row.ID)
			continue
		} else if err != nil {
			// Storage for the claim-check is unavailable: retry the batch.
			return nil, err
		}
		msgs = append(msgs, msg)
		ids = append(ids, row.ID)
	}
	if len(msgs) > 0 {
		if err := p.Producer.Write(ctx, msgs...); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// release frees the lease of a batch that was not sent so the next pass
// retries it at once and in order; a failed release leaves the lease to lapse.
func (p *Publisher) release(ctx context.Context, rows []repository.OutboxRow, owner string) {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	if err := p.DB.AsSystem(ctx, func(tx pgx.Tx) error { return repository.ReleaseOutbox(ctx, tx, ids, owner) }); err != nil {
		slog.Warn("outbox lease not released; it lapses on its own", "error", err)
	}
}

// ClaimKey names a row's claim-check object, so every publish attempt of
// the row reuses one object; created_at keeps it unique if ids restart.
func ClaimKey(row repository.OutboxRow) string {
	return fmt.Sprintf("outbox-%d-%d", row.ID, row.CreatedAt.UnixMicro())
}
