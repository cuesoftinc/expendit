// Package jobs builds the scheduled-job map shared by cmd/jobs (by hand) and
// POST /internal/jobs/{name} (Cloud Scheduler).
package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/cuesoftinc/expendit/api/common/internal/aiven"
	"github.com/cuesoftinc/expendit/api/common/internal/app"
	"github.com/cuesoftinc/expendit/api/common/internal/bus"
	"github.com/cuesoftinc/expendit/api/common/internal/config"
	"github.com/cuesoftinc/expendit/api/common/internal/service"
	"github.com/cuesoftinc/expendit/api/common/internal/sweep"
	"github.com/cuesoftinc/expendit/api/common/internal/wake"
)

// keepAwake builds the heartbeat writer for a shared Kafka beside pubsub;
// tests replace it.
var keepAwake = func(a *app.App) (bus.Heartbeater, error) {
	return bus.NewKafkaProducer(a.Config.Kafka, a.Contract, a.Store)
}

// New returns every sweep job, plus heartbeat wherever a Kafka is kept awake
// (check the Kafka connection, or wake an idle Kafka service); migrate is
// added by cmd/jobs only. settle runs the reaper's settle step: on kafka it
// drains common's own consumers, on pubsub it only publishes the outbox; nil
// where the consumers run on their own (cmd/jobs). On pubsub the reaper never
// wakes services; it keeps the heartbeat and Aiven power-on only while
// KAFKA_BROKERS is set (a shared Kafka other products still use).
func New(a *app.App, producer bus.Producer, settle func(context.Context) error) map[string]func(context.Context) error {
	cfg := a.Config
	sweeper := &sweep.Sweeper{DB: a.DB, Store: a.Store, Now: time.Now, Settle: settle,
		Resend: func(ctx context.Context) (int, error) {
			stuck, err := service.ResendStuck(ctx, a.DB, a.Imports, a.Statements)
			if err != nil {
				return stuck, err
			}
			compute, err := service.ResendCompute(ctx, a.DB)
			return stuck + compute, err
		},
	}
	switch {
	case cfg.BusDriver == config.DriverKafka:
		sweeper.Wake, sweeper.WakeURLs = wake.New(), cfg.Wake
		sweeper.Aiven = aiven.New(cfg.Aiven.APIToken, cfg.Aiven.Project, cfg.Aiven.KafkaService)
		if hb, ok := producer.(bus.Heartbeater); ok {
			sweeper.Heartbeat = func(ctx context.Context) error { return hb.Heartbeat(ctx, "reaper") }
		}
	case len(cfg.Kafka.Brokers) > 0:
		// pubsub beside a shared Kafka: a writer for the heartbeat alone.
		sweeper.Aiven = aiven.New(cfg.Aiven.APIToken, cfg.Aiven.Project, cfg.Aiven.KafkaService)
		if hb, err := keepAwake(a); err != nil {
			slog.Error("no Kafka heartbeat: writer not built; the shared Kafka may power off", "err", err)
		} else {
			sweeper.Heartbeat = func(ctx context.Context) error { return hb.Heartbeat(ctx, "reaper") }
		}
	}
	jobs := map[string]func(context.Context) error{}
	for name, fn := range sweeper.Jobs() {
		jobs[name] = fn
	}
	if sweeper.Heartbeat != nil {
		jobs["heartbeat"] = sweeper.Heartbeat
	}
	return jobs
}
