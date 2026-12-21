package bus

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// maxPushBody bounds a push request: envelopes are a pointer plus a few
// fields, far under this.
const maxPushBody = 1 << 20

// flushTimeout bounds publishing the outbox rows a push handled.
const flushTimeout = 60 * time.Second

// pushBody is the Pub/Sub push format: the message with its data base64
// encoded (which encoding/json decodes into Data).
type pushBody struct {
	Message struct {
		Data       []byte            `json:"data"`
		Attributes map[string]string `json:"attributes"`
		MessageID  string            `json:"messageId"`
	} `json:"message"`
	Subscription    string `json:"subscription"`
	DeliveryAttempt int    `json:"deliveryAttempt"`
}

// Push serves one push subscription: it decodes the request and hands the
// envelope to the lane's Router, the same routine the Kafka consumer runs. It
// answers 204 (ack) wherever Kafka would have committed the offset, including
// a body no redelivery can fix, and 503 only where Kafka would not: the
// context ended mid-work. The caller guards the route (middleware.InternalAuth).
type Push struct {
	Router *Router
	// Flush publishes the outbox rows the handler queued, before the answer,
	// while the instance still has CPU (request-based CPU); optional.
	Flush func(context.Context)
}

func (p *Push) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPushBody))
	var body pushBody
	if err == nil {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil || len(body.Message.Data) == 0 {
		// Redelivery cannot fix it; Kafka would drop it too. Never log the body.
		slog.ErrorContext(r.Context(), "dropping unreadable push", "topic", p.Router.topic, "subscription", body.Subscription, "error", err)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx := r.Context()
	if !p.Router.Process(ctx, body.Message.Data, "message_id", body.Message.MessageID,
		"subscription", body.Subscription, "delivery_attempt", body.DeliveryAttempt) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if p.Flush != nil {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
		p.Flush(fctx)
		cancel()
	}
	w.WriteHeader(http.StatusNoContent)
}
