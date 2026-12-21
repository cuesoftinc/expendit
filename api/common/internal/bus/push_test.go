package bus

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// pushOf wraps envelope bytes in the Pub/Sub push body.
func pushOf(data []byte) string {
	return `{"message":{"data":"` + base64.StdEncoding.EncodeToString(data) +
		`","attributes":{"type":"expendit.compute.results"},"messageId":"m1"},"subscription":"projects/p/subscriptions/s","deliveryAttempt":1}`
}

type pushRig struct {
	push    *Push
	blobs   *memBlobs
	builder *Builder
	handled int
	failed  int
	flushes int
	handle  func(context.Context, json.RawMessage) error
}

func newPushRig(t *testing.T) *pushRig {
	t.Helper()
	contract, blobs, _ := setupBus(t)
	rig := &pushRig{blobs: blobs, builder: NewBuilder(contract, blobs)}
	router := NewRouter(TopicResults, map[string]Handler{EventComputeResults: func(ctx context.Context, data json.RawMessage) error {
		rig.handled++
		if rig.handle != nil {
			return rig.handle(ctx, data)
		}
		return nil
	}}, contract, blobs)
	router.backoff = []time.Duration{0, 0}
	router.Failures = map[string]Failer{EventComputeResults: func(context.Context, json.RawMessage) error { rig.failed++; return nil }}
	rig.push = &Push{Router: router, Flush: func(context.Context) { rig.flushes++ }}
	return rig
}

func (rig *pushRig) envelope(t *testing.T) []byte {
	t.Helper()
	msg, err := rig.builder.Message(context.Background(), Outgoing{Event: EventComputeResults, Key: "k", RequestID: "r", Data: json.RawMessage(resultData)})
	if err != nil {
		t.Fatal(err)
	}
	return msg.Value
}

func (rig *pushRig) serve(ctx context.Context, body string) int {
	req := httptest.NewRequest(http.MethodPost, "/internal/pubsub/results", strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	rig.push.ServeHTTP(rec, req)
	return rec.Code
}

func TestPushAcksWhereKafkaWouldCommit(t *testing.T) {
	cases := []struct {
		name    string
		body    func(*pushRig, *testing.T) string
		handle  func(context.Context, json.RawMessage) error
		handled int
		failed  int
		flushes int
	}{
		{name: "handled", body: func(r *pushRig, t *testing.T) string { return pushOf(r.envelope(t)) }, handled: 1, flushes: 1},
		{name: "failed three times and recorded",
			body:   func(r *pushRig, t *testing.T) string { return pushOf(r.envelope(t)) },
			handle: func(context.Context, json.RawMessage) error { return errors.New("database down") }, handled: 3, failed: 1, flushes: 1},
		{name: "invalid envelope",
			body: func(*pushRig, *testing.T) string {
				return pushOf([]byte(`{"type":"expendit.compute.results","version":"1.0","id":"x","produced_at":"x"}`))
			}, flushes: 1},
		{name: "payload object missing",
			body: func(r *pushRig, t *testing.T) string {
				raw := r.envelope(t)
				var env Envelope
				_ = json.Unmarshal(raw, &env)
				delete(r.blobs.objects, env.DataRef.Key)
				return pushOf(raw)
			}, flushes: 1},
		{name: "another product's event", body: func(*pushRig, *testing.T) string { return pushOf([]byte(`{"type":"apparule.capture.measured"}`)) }, flushes: 1},
		{name: "an event this lane does not handle", body: func(*pushRig, *testing.T) string {
			return pushOf([]byte(`{"type":"expendit.import.ready","version":"1.0","id":"x","produced_at":"x"}`))
		}, flushes: 1},
		{name: "not JSON", body: func(*pushRig, *testing.T) string { return `<html>` }},
		{name: "no message data", body: func(*pushRig, *testing.T) string { return `{"message":{"messageId":"m1"}}` }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newPushRig(t)
			rig.handle = tc.handle
			if code := rig.serve(context.Background(), tc.body(rig, t)); code != http.StatusNoContent {
				t.Fatalf("status %d, want 204 (Kafka would commit)", code)
			}
			if rig.handled != tc.handled || rig.failed != tc.failed || rig.flushes != tc.flushes {
				t.Fatalf("handled %d failed %d flushes %d; want %d %d %d", rig.handled, rig.failed, rig.flushes, tc.handled, tc.failed, tc.flushes)
			}
		})
	}
}

func TestPushAnswers5xxOnlyWhenKafkaWouldNotCommit(t *testing.T) {
	rig := newPushRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	rig.handle = func(context.Context, json.RawMessage) error {
		cancel() // the instance is shutting down mid-work
		return errors.New("interrupted")
	}
	if code := rig.serve(ctx, pushOf(rig.envelope(t))); code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 so Pub/Sub redelivers", code)
	}
	if rig.failed != 0 || rig.flushes != 0 {
		t.Fatalf("an interrupted message is neither recorded as failed (%d) nor flushed (%d)", rig.failed, rig.flushes)
	}
}

func TestPushFlushesBeforeItAnswers(t *testing.T) {
	rig := newPushRig(t)
	flushedAtHandle := -1
	rig.handle = func(context.Context, json.RawMessage) error { flushedAtHandle = rig.flushes; return nil }
	rig.serve(context.Background(), pushOf(rig.envelope(t)))
	if flushedAtHandle != 0 || rig.flushes != 1 {
		t.Fatalf("outbox rows the handler queued are published after it, once: flushes at handle %d, after %d", flushedAtHandle, rig.flushes)
	}
}
