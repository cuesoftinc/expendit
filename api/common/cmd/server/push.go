package main

import (
	"context"

	"github.com/cuesoftinc/expendit/api/common/internal/bus"
	"github.com/cuesoftinc/expendit/api/common/internal/middleware"
	"github.com/cuesoftinc/expendit/api/common/internal/router"
)

// pushRoutes serves the Pub/Sub push subscriptions of common's two lanes
// (expendit-common-uploads, expendit-common-results). Each call must carry an
// ID token for audience from one of invokers (the push service account);
// flush publishes the outbox rows a handled message queued.
func pushRoutes(v middleware.SchedulerVerifier, audience string, invokers []string, routers map[string]*bus.Router, flush func(context.Context)) []router.Internal {
	guard := middleware.InternalAuth(v, audience, invokers...)
	push := func(topic string) *bus.Push { return &bus.Push{Router: routers[topic], Flush: flush} }
	return []router.Internal{
		{Pattern: "POST /internal/pubsub/uploads", Handler: guard(push(bus.TopicUploads))},
		{Pattern: "POST /internal/pubsub/results", Handler: guard(push(bus.TopicResults))},
	}
}
