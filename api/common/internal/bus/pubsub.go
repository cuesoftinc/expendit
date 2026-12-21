package bus

import (
	"context"
	"errors"
	"fmt"

	"cloud.google.com/go/pubsub/v2"

	"github.com/cuesoftinc/expendit/api/common/internal/config"
)

// The Pub/Sub driver (BUS_DRIVER=pubsub): a producer to the three lane
// topics. Receiving is by push subscription (push.go); there is no consumer
// loop to run.

// laneTopic is the topic id of each lane under PUBSUB_TOPIC_PREFIX
// (Pub/Sub ids cannot hold dots, so cuelabs.uploads becomes <prefix>-uploads).
var laneTopic = map[string]string{
	TopicUploads:  "uploads",
	TopicRequests: "requests",
	TopicResults:  "results",
}

// PubSubProducer publishes envelopes to Pub/Sub; only the outbox publisher
// uses it. The message data is the envelope's JSON, with no ordering key:
// Expendit's handlers are idempotent by database state.
type PubSubProducer struct {
	*Builder
	client *pubsub.Client
	topics map[string]*pubsub.Publisher
}

func NewPubSubProducer(ctx context.Context, cfg config.PubSub, contract *Contract, blobs Blobs) (*PubSubProducer, error) {
	if cfg.Project == "" {
		return nil, errors.New("pubsub: no project")
	}
	client, err := pubsub.NewClient(ctx, cfg.Project)
	if err != nil {
		return nil, fmt.Errorf("pubsub client: %w", err)
	}
	topics := map[string]*pubsub.Publisher{}
	for lane, suffix := range laneTopic {
		topics[lane] = client.Publisher(cfg.TopicPrefix + "-" + suffix)
	}
	return &PubSubProducer{Builder: NewBuilder(contract, blobs), client: client, topics: topics}, nil
}

// Write publishes the batch and returns once Pub/Sub has accepted every
// message (its publish result), so the outbox marks a row published only
// after the ack. A failure returns the first error; the messages already
// accepted are sent again with the batch, which the consumers tolerate.
func (p *PubSubProducer) Write(ctx context.Context, msgs ...Message) error {
	results := make([]*pubsub.PublishResult, len(msgs))
	for i, m := range msgs {
		topic, ok := p.topics[m.Topic]
		if !ok {
			return fmt.Errorf("%w: no topic for lane %s", ErrContract, m.Topic)
		}
		results[i] = topic.Publish(ctx, &pubsub.Message{Data: m.Value, Attributes: attributes(m)})
	}
	var errs []error
	for i, res := range results {
		if _, err := res.Get(ctx); err != nil {
			errs = append(errs, fmt.Errorf("publish %s: %w", msgs[i].Event, err))
		}
	}
	return errors.Join(errs...)
}

// attributes are what a subscription filter and a reader can see without
// opening the envelope.
func attributes(m Message) map[string]string {
	attrs := map[string]string{
		"type":           m.Event,
		"schema_version": envelopeVersion,
		"product":        "expendit",
	}
	if m.RequestID != "" {
		attrs["request_id"] = m.RequestID
	}
	return attrs
}

func (p *PubSubProducer) Close() error {
	for _, t := range p.topics {
		t.Stop()
	}
	return p.client.Close()
}
