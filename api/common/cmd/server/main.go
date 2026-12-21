// Command server is api/common: the HTTP API, the message consumers and the
// outbox publisher in one process (system-design.md §4). BUS_DRIVER picks the
// bus. On kafka (default) it scales to zero on request-based CPU: a write
// publishes its outbox rows before it answers, whatever publishes for it
// settles it (POST /internal/settle, §16 I-16), and it settles analytics in
// turn. On pubsub there are no consumer loops or settles: Pub/Sub pushes each
// message to POST /internal/pubsub/{uploads|results}, the handler publishes
// the outbox rows it queued before it answers, and /internal/settle only
// publishes the outbox.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/cuesoftinc/expendit/api/common/internal/app"
	"github.com/cuesoftinc/expendit/api/common/internal/bus"
	"github.com/cuesoftinc/expendit/api/common/internal/config"
	"github.com/cuesoftinc/expendit/api/common/internal/handler"
	"github.com/cuesoftinc/expendit/api/common/internal/jobs"
	"github.com/cuesoftinc/expendit/api/common/internal/logging"
	"github.com/cuesoftinc/expendit/api/common/internal/middleware"
	"github.com/cuesoftinc/expendit/api/common/internal/outbox"
	"github.com/cuesoftinc/expendit/api/common/internal/router"
	"github.com/cuesoftinc/expendit/api/common/internal/service"
	"github.com/cuesoftinc/expendit/api/common/internal/startup"
	"github.com/cuesoftinc/expendit/api/common/internal/wake"
	"github.com/cuesoftinc/expendit/api/common/migrations"
)

func main() {
	slog.SetDefault(logging.New(os.Stdout, os.Getenv("LOG_LEVEL")))
	if err := run(); err != nil {
		slog.Error("exiting", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.Close()

	if err := migrations.Apply(ctx, a.DB.Pool); err != nil {
		return err
	}
	if err := service.SeedRulesets(ctx, a.DB); err != nil {
		return err
	}

	producer, err := bus.NewProducer(ctx, cfg, a.Contract, a.Store)
	if err != nil {
		return err
	}
	defer producer.Close()
	publisher := &outbox.Publisher{DB: a.DB, Producer: producer, Interval: time.Second}
	publish := publishOutbox(publisher)

	// One Router per lane: the Kafka consumers and the Pub/Sub push handlers
	// both run it.
	handlers := map[string]map[string]bus.Handler{
		bus.TopicUploads: {
			bus.EventUploadReceived: func(ctx context.Context, raw json.RawMessage) error {
				return a.Imports.OnUploadReceived(ctx, raw, a.Statements.UploadRouter())
			},
		},
		bus.TopicResults: {
			bus.EventImportProcessed: a.Imports.OnImportProcessed,
			bus.EventStatementMapped: a.Statements.OnStatementMapped,
			bus.EventComputeResults:  a.Compute.OnComputeResults,
		},
	}
	failures := map[string]map[string]bus.Failer{
		bus.TopicUploads: {bus.EventUploadReceived: a.Imports.OnUploadReceivedFailed},
		bus.TopicResults: {
			bus.EventImportProcessed: a.Imports.OnImportProcessedFailed,
			bus.EventStatementMapped: a.Statements.OnStatementMappedFailed,
			bus.EventComputeResults:  a.Compute.OnComputeResultsFailed,
		},
	}
	routers := map[string]*bus.Router{}
	for topic, h := range handlers {
		routers[topic] = bus.NewRouter(topic, h, a.Contract, a.Store)
		routers[topic].Failures = failures[topic]
	}

	var (
		running  []*bus.Consumer // kafka only
		flush    func(context.Context)
		settle   func(context.Context) bool
		internal []router.Internal
	)
	switch cfg.BusDriver {
	case config.DriverKafka:
		settleFor := map[string]string{
			bus.EventImportReady:      cfg.Wake.Extract,
			bus.EventStatementReady:   cfg.Wake.Extract,
			bus.EventComputeRequested: cfg.Wake.Compute,
		}
		publisher.Wake = settleConsumers(wake.New(), settleFor)
		var waiters []waiter
		for _, r := range routers {
			c, err := bus.NewConsumer(cfg.Kafka, "expendit-common", r)
			if err != nil {
				return err
			}
			running = append(running, c)
			waiters = append(waiters, c)
		}
		// Consumers retry their own connect; waiting here keeps the first request from landing before Kafka is reachable.
		if err := a.Startup.Wait(ctx, startup.Dep{Name: "kafka", Ping: running[0].Ping}); err != nil {
			return err
		}
		drain := drainAll(waiters)
		settle = settler{drain: drain, publish: publish, budget: settleBudget}.run
		flush = flushOutbox(publish, drain)
	case config.DriverPubSub:
		// No loops, drains or wakes: Pub/Sub pushes, and a settle is a publish.
		settle = func(ctx context.Context) bool { publish(ctx); return true }
		flush = func(ctx context.Context) { publish(ctx) }
		internal = pushRoutes(middleware.GoogleVerifier{}, cfg.SchedulerAudience, cfg.PushInvokers, routers, flush)
	}

	sso := &handler.SSO{
		Settings: handler.SSOSettings{
			RedirectURI:       cfg.Auth.GoogleRedirectURI,
			SessionCookieName: cfg.Auth.SessionCookieName,
			OAuthStateCookie:  cfg.Auth.OAuthStateCookie,
			SessionTTL:        cfg.Auth.JWTAccessTTL,
			Secure:            cfg.Auth.SecureCookies,
			FrontendURL:       cfg.CORSOrigins[0],
			Origins:           cfg.CORSOrigins,
		},
		Store: a.SSOState, Google: a.Google, Handoffs: a.Handoffs, Users: a.Identity, Log: slog.Default(),
	}
	session := middleware.Session{Tokens: a.Tokens, CookieName: cfg.Auth.SessionCookieName, Origins: cfg.CORSOrigins}
	h := &handler.Handlers{Identity: a.Identity, Ledger: a.Ledger, Imports: a.Imports, Statements: a.Statements, Compute: a.Compute}
	ready := func(ctx context.Context) error {
		if err := a.DB.Ping(ctx); err != nil {
			return err
		}
		for _, c := range running {
			if !c.Running() {
				return errors.New("consumer stopped")
			}
		}
		return nil
	}
	reaperSettle := func(ctx context.Context) error {
		if !settle(ctx) {
			return errors.New("consumers still behind")
		}
		return nil
	}
	scheduled := middleware.SchedulerAuth(middleware.GoogleVerifier{}, cfg.SchedulerAudience, cfg.SchedulerInvokerEmail)(
		handler.RunJob(jobs.New(a, producer, reaperSettle)))
	settleCallers := append([]string{cfg.SchedulerInvokerEmail}, cfg.SettleInvokers...)
	settled := middleware.InternalAuth(middleware.GoogleVerifier{}, cfg.SchedulerAudience, settleCallers...)(
		handler.Settle(settle))
	var api http.Handler = router.New(h, sso, middleware.Authenticate(session, a.Identity), cfg.CORSOrigins, ready, scheduled, settled, internal...)
	if cfg.OnCloudRun {
		// Request-based CPU: publish before the first byte, never after it.
		api = flushBeforeResponse(api, flush)
	}
	srv := &http.Server{Addr: ":" + cfg.Port, Handler: api, ReadHeaderTimeout: 10 * time.Second}

	g, gctx := errgroup.WithContext(ctx)
	if !cfg.OnCloudRun {
		g.Go(func() error { publisher.Run(gctx); return nil })
	}
	for _, c := range running {
		g.Go(func() error { return c.Run(gctx) })
	}
	g.Go(func() error {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	g.Go(func() error {
		<-gctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	})
	// A consumer (kafka) stops only when Kafka fails: the platform restarts the
	// process and uncommitted messages are redelivered.
	return g.Wait()
}
