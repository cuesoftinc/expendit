// Package bus is the message transport: topic and event names, the envelope
// with its claim-check (S-3), a producer for the outbox, and the one routine
// that handles a received message (Router). Two drivers share all of it,
// chosen by BUS_DRIVER:
//
//   - kafka (default; compose and Helm): a producer and consumers that
//     commit after their handler succeeds or, after bounded retries, after
//     recording the failure (at-least-once, §9.2; never block a shared
//     partition).
//   - pubsub (hosted): a Pub/Sub producer, and push subscriptions that call
//     the same Router over HTTP (push.go); a 2xx acks exactly where Kafka
//     would commit.
package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cuesoftinc/expendit/api/common/internal/config"
)

// Events (S-13): the envelope's type, and the schema its data must match
// (api/common/contract/<event>.schema.json).
const (
	EventUploadReceived   = "expendit.upload.received"
	EventImportReady      = "expendit.import.ready"
	EventStatementReady   = "expendit.statement.ready"
	EventImportProcessed  = "expendit.import.processed"
	EventStatementMapped  = "expendit.statement.mapped"
	EventComputeRequested = "expendit.compute.requested"
	EventComputeResults   = "expendit.compute.results"
	// EventHeartbeat keeps the shared managed Kafka from powering off when idle
	// (§16 I-17). Consumers drop it. Only the kafka driver sends it.
	EventHeartbeat = "expendit.system.heartbeat"
)

// Topics are the lanes of the message bus. On Kafka they are the topics every
// product reads and writes (system-design.md §16 I-18); the event type says
// whose message it is. On Pub/Sub each lane is the topic
// <PUBSUB_TOPIC_PREFIX>-uploads, -requests or -results.
const (
	TopicUploads  = "cuelabs.uploads"  // upload gateways -> control planes
	TopicRequests = "cuelabs.requests" // control planes -> processing
	TopicResults  = "cuelabs.results"  // processing -> control planes
)

// Product prefixes every event type this service may handle; it is also the
// product attribute of a Pub/Sub message.
const Product = "expendit."

// TopicFor names the lane an event travels on.
var TopicFor = map[string]string{
	EventUploadReceived:   TopicUploads,
	EventImportReady:      TopicRequests,
	EventStatementReady:   TopicRequests,
	EventComputeRequested: TopicRequests,
	EventHeartbeat:        TopicRequests,
	EventImportProcessed:  TopicResults,
	EventStatementMapped:  TopicResults,
	EventComputeResults:   TopicResults,
}

// inline lists the events whose data may ride in the message: only ids,
// enums and timestamps. Everything else goes by data_ref, because every
// product on the bus can read every lane.
var inline = map[string]bool{EventHeartbeat: true}

// Envelope versions are "<major>.<minor>"; a consumer rejects another major.
const (
	envelopeVersion = "1.0"
	envelopeMajor   = "1"
)

type Envelope struct {
	Type       string          `json:"type"`
	Version    string          `json:"version"`
	ID         string          `json:"id"`
	ProducedAt string          `json:"produced_at"`
	RequestID  string          `json:"request_id,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
	DataRef    *ObjectRef      `json:"data_ref,omitempty"`
}

type ObjectRef struct {
	Bucket      string `json:"bucket"`
	Key         string `json:"key"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
}

// Blobs is the slice of object storage the claim-check needs. Get wraps
// fs.ErrNotExist when the object is missing.
type Blobs interface {
	Bucket() string
	Prefix() string
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
	Exists(ctx context.Context, key string) (bool, error)
}

// Outgoing is one message to build. ClaimKey names its claim-check object:
// set, the object is written once and reused by later publish attempts;
// empty, the message id names it.
type Outgoing struct {
	Event     string
	Key       string
	RequestID string
	ClaimKey  string
	Data      json.RawMessage
}

// Message is a built, validated envelope addressed to a lane, whichever
// driver sends it. Value is the envelope's JSON.
type Message struct {
	Event     string
	Topic     string // the lane: TopicUploads, TopicRequests or TopicResults
	Key       string
	RequestID string
	Value     []byte
}

// Producer is what the outbox publisher needs of a driver: build a message,
// then send a batch of them and return once the bus has accepted every one
// (mark-after-ack, §9.2).
type Producer interface {
	Message(ctx context.Context, out Outgoing) (Message, error)
	Write(ctx context.Context, msgs ...Message) error
	Close() error
}

// Heartbeater is implemented by the drivers that need a keep-alive message
// (kafka); pubsub has none.
type Heartbeater interface {
	Heartbeat(ctx context.Context, source string) error
}

// NewProducer builds the producer of the configured driver. It reads no
// Kafka setting on pubsub and builds no Kafka client.
func NewProducer(ctx context.Context, cfg *config.Config, contract *Contract, blobs Blobs) (Producer, error) {
	switch cfg.BusDriver {
	case config.DriverKafka:
		return NewKafkaProducer(cfg.Kafka, contract, blobs)
	case config.DriverPubSub:
		return NewPubSubProducer(ctx, cfg.PubSub, contract, blobs)
	}
	return nil, fmt.Errorf("unknown BUS_DRIVER %q", cfg.BusDriver)
}

// Builder turns an Outgoing into a Message; both drivers' producers embed it.
type Builder struct {
	contract *Contract
	blobs    Blobs
}

func NewBuilder(contract *Contract, blobs Blobs) *Builder {
	return &Builder{contract: contract, blobs: blobs}
}

// Message builds a validated envelope for an event, addressed to its lane.
// The data goes to compute/ in storage and the message carries the pointer
// (S-3 claim-check), except for the few events that hold no user data.
func (b *Builder) Message(ctx context.Context, out Outgoing) (Message, error) {
	topic, ok := TopicFor[out.Event]
	if !ok {
		return Message{}, fmt.Errorf("%w: no topic for event %s", ErrContract, out.Event)
	}
	if err := b.contract.Validate(out.Event, out.Data); err != nil {
		return Message{}, fmt.Errorf("%w: %s: %v", ErrContract, out.Event, err)
	}
	env := Envelope{Type: out.Event, Version: envelopeVersion, ID: uuid.NewString(),
		ProducedAt: time.Now().UTC().Format(time.RFC3339Nano), RequestID: out.RequestID}
	if !inline[out.Event] {
		name := out.ClaimKey
		if name == "" {
			name = env.ID
		}
		objKey := fmt.Sprintf("%s/compute/%s.json", b.blobs.Prefix(), name)
		written := false
		if out.ClaimKey != "" {
			var err error
			if written, err = b.blobs.Exists(ctx, objKey); err != nil {
				return Message{}, err
			}
		}
		if !written {
			if err := b.blobs.Put(ctx, objKey, out.Data, "application/json"); err != nil {
				return Message{}, err
			}
		}
		env.DataRef = &ObjectRef{Bucket: b.blobs.Bucket(), Key: objKey, Size: int64(len(out.Data)), ContentType: "application/json"}
	} else {
		env.Data = out.Data
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return Message{}, err
	}
	if err := b.contract.Validate("envelope", raw); err != nil {
		return Message{}, fmt.Errorf("%w: envelope: %v", ErrContract, err)
	}
	return Message{Event: out.Event, Topic: topic, Key: out.Key, RequestID: out.RequestID, Value: raw}, nil
}

// Handler processes one validated payload. An error is retried with
// backoff; one that persists is recorded as failed and the message is
// acknowledged, so no message blocks a shared partition.
type Handler func(ctx context.Context, data json.RawMessage) error

// Failer records, against the event's status row, a message whose handler
// kept failing.
type Failer func(ctx context.Context, data json.RawMessage) error

// defaultBackoff gives each message three attempts.
var defaultBackoff = []time.Duration{time.Second, 4 * time.Second}

// Router handles the messages of one lane, whichever way they arrive: the
// Kafka Consumer loop and the Pub/Sub push handler are two front ends over
// Process, so a message is opened, resolved, retried and recorded the same
// way on both drivers.
type Router struct {
	topic    string
	handlers map[string]Handler
	// Failures maps an event to the Failer that records it; optional.
	Failures map[string]Failer
	contract *Contract
	blobs    Blobs
	backoff  []time.Duration
}

// NewRouter routes the lane's messages to the handler for their event type.
func NewRouter(topic string, handlers map[string]Handler, contract *Contract, blobs Blobs) *Router {
	return &Router{topic: topic, handlers: handlers, contract: contract, blobs: blobs, backoff: defaultBackoff}
}

// Process handles one message and reports whether to commit (Kafka) or ack
// (Pub/Sub) it: false only when ctx ended first, so the bus redelivers. attrs
// are extra log attributes naming where the message came from (offset,
// message id).
func (r *Router) Process(ctx context.Context, raw []byte, attrs ...any) bool {
	env, err := r.open(raw)
	if errors.Is(err, errNotOurs) {
		// Another product's event, or one another pool handles.
		return true
	}
	if err != nil {
		// Can never succeed; skip rather than block the partition.
		// Never log the payload (never-log list).
		slog.Error("dropping invalid message", append([]any{"topic", r.topic, "request_id", requestIDOf(env), "error", err}, attrs...)...)
		return true
	}
	log := slog.With(append([]any{"topic", r.topic, "event", env.Type, "request_id", env.RequestID}, attrs...)...)
	var data json.RawMessage
	var lastErr error
	for attempt := 0; attempt <= len(r.backoff); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(r.backoff[attempt-1]):
			}
		}
		if data == nil {
			if data, err = r.resolve(ctx, env); err != nil && permanent(err) {
				log.Error("dropping message: payload missing or invalid", "error", err)
				return true
			}
		}
		if data != nil {
			if err = r.handlers[env.Type](ctx, data); err == nil {
				return true
			}
		}
		if ctx.Err() != nil {
			return false
		}
		lastErr = err
		log.Warn("message failed; will retry", "attempt", attempt+1, "error", err)
	}
	log.Error("message kept failing; recorded as failed and committed", "attempts", len(r.backoff)+1, "error", lastErr)
	if fail := r.Failures[env.Type]; fail != nil && data != nil {
		if err := fail(ctx, data); err != nil {
			log.Error("could not record the failure", "error", err)
		}
	}
	return true
}

func requestIDOf(env *Envelope) string {
	if env == nil {
		return ""
	}
	return env.RequestID
}

// ErrContract marks a message that can never be sent or handled as it is
// (it fails its schema). Any other error from Message (storage, say) is
// worth retrying.
var ErrContract = errors.New("violates the contract")

// errNotOurs marks a message this router skips without a word: the lanes
// are shared, so most messages on them belong to someone else.
var errNotOurs = errors.New("not handled here")

// permanent errors are never retried: the contract, or a missing object.
func permanent(err error) bool {
	return errors.Is(err, ErrContract) || errors.Is(err, fs.ErrNotExist)
}

// open reads and checks the envelope of one of this router's events.
func (r *Router) open(raw []byte) (*Envelope, error) {
	// Read the type first: other products' envelopes are not ours to validate.
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil || !strings.HasPrefix(head.Type, Product) {
		return nil, errNotOurs
	}
	if _, ok := r.handlers[head.Type]; !ok || TopicFor[head.Type] != r.topic {
		return nil, errNotOurs
	}
	var env Envelope
	if err := r.contract.Validate("envelope", raw); err != nil {
		_ = json.Unmarshal(raw, &env)
		return &env, fmt.Errorf("%w: envelope: %v", ErrContract, err)
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%w: envelope: %v", ErrContract, err)
	}
	if major, _, _ := strings.Cut(env.Version, "."); major != envelopeMajor {
		return &env, fmt.Errorf("%w: unsupported envelope version %s", ErrContract, env.Version)
	}
	return &env, r.checkPayload(&env)
}

// checkPayload allows inline data only for the events that hold no user
// data, and pointers only into Expendit's own compute/ and tmp/ prefixes.
func (r *Router) checkPayload(env *Envelope) error {
	if env.Data != nil && !inline[env.Type] {
		return fmt.Errorf("%w: %s must go by data_ref", ErrContract, env.Type)
	}
	if ref := env.DataRef; ref != nil {
		prefix := r.blobs.Prefix()
		owned := strings.HasPrefix(ref.Key, prefix+"/compute/") || strings.HasPrefix(ref.Key, prefix+"/tmp/")
		if ref.Bucket != r.blobs.Bucket() || !owned || strings.Contains(ref.Key, "..") {
			return fmt.Errorf("%w: data_ref outside Expendit's storage", ErrContract)
		}
	}
	return nil
}

// resolve fetches a data_ref and validates the payload against its event.
func (r *Router) resolve(ctx context.Context, env *Envelope) (json.RawMessage, error) {
	data := env.Data
	if env.DataRef != nil {
		var err error
		if data, err = r.blobs.Get(ctx, env.DataRef.Key); err != nil {
			return nil, err
		}
	}
	if err := r.contract.Validate(env.Type, data); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrContract, env.Type, err)
	}
	return data, nil
}
