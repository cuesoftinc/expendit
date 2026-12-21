package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/pubsub/v2"
	"cloud.google.com/go/pubsub/v2/apiv1/pubsubpb"
	"github.com/google/uuid"

	"github.com/cuesoftinc/expendit/api/common/internal/config"
)

const emulatorProject = "expendit-test"

// emulatorClient skips unless a Pub/Sub emulator is running (CI starts one
// and sets PUBSUB_EMULATOR_HOST; the Google client then talks to it without
// credentials).
func emulatorClient(t *testing.T) *pubsub.Client {
	t.Helper()
	if os.Getenv("PUBSUB_EMULATOR_HOST") == "" {
		t.Skip("PUBSUB_EMULATOR_HOST is not set; no Pub/Sub emulator to test against")
	}
	client, err := pubsub.NewClient(context.Background(), emulatorProject)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// pullFrom creates the topic and a pull subscription on it.
func pullFrom(t *testing.T, client *pubsub.Client, topic string) *pubsub.Subscriber {
	t.Helper()
	ctx := context.Background()
	if _, err := client.TopicAdminClient.CreateTopic(ctx, &pubsubpb.Topic{Name: fmt.Sprintf("projects/%s/topics/%s", emulatorProject, topic)}); err != nil {
		t.Fatal(err)
	}
	sub := topic + "-pull"
	if _, err := client.SubscriptionAdminClient.CreateSubscription(ctx, &pubsubpb.Subscription{
		Name:  fmt.Sprintf("projects/%s/subscriptions/%s", emulatorProject, sub),
		Topic: fmt.Sprintf("projects/%s/topics/%s", emulatorProject, topic),
	}); err != nil {
		t.Fatal(err)
	}
	return client.Subscriber(sub)
}

func receiveOne(t *testing.T, sub *pubsub.Subscriber) *pubsub.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var once sync.Once
	var got *pubsub.Message
	err := sub.Receive(ctx, func(_ context.Context, m *pubsub.Message) {
		once.Do(func() { got = m; m.Ack(); cancel() })
	})
	if err != nil || got == nil {
		t.Fatalf("no message received: %v", err)
	}
	return got
}

func TestPubSubProducerPublishesTheEnvelopeWithAttributes(t *testing.T) {
	client := emulatorClient(t)
	prefix := "expendit-" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	results := pullFrom(t, client, prefix+"-results")

	contract, blobs, _ := setupBus(t)
	ctx := context.Background()
	producer, err := NewPubSubProducer(ctx, config.PubSub{Project: emulatorProject, TopicPrefix: prefix}, contract, blobs)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()

	const requestID = "7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f"
	msg, err := producer.Message(ctx, Outgoing{Event: EventComputeResults, Key: "k", RequestID: requestID, Data: json.RawMessage(resultData)})
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Write(ctx, msg); err != nil {
		t.Fatal(err)
	}
	got := receiveOne(t, results)
	if string(got.Data) != string(msg.Value) {
		t.Fatalf("data = %s, want the envelope %s", got.Data, msg.Value)
	}
	want := map[string]string{"type": EventComputeResults, "request_id": requestID, "schema_version": "1.0", "product": "expendit"}
	if fmt.Sprint(got.Attributes) != fmt.Sprint(want) {
		t.Fatalf("attributes = %v, want %v", got.Attributes, want)
	}
	if got.OrderingKey != "" {
		t.Fatalf("ordering key %q; Expendit publishes unordered", got.OrderingKey)
	}

	// The envelope a subscriber receives opens through the shared Router.
	handled := 0
	router := NewRouter(TopicResults, map[string]Handler{EventComputeResults: func(_ context.Context, data json.RawMessage) error {
		handled++
		if string(data) != resultData {
			t.Errorf("payload = %s", data)
		}
		return nil
	}}, contract, blobs)
	if !router.Process(ctx, got.Data) || handled != 1 {
		t.Fatalf("the published envelope was not handled (handled=%d)", handled)
	}
}

func TestPubSubProducerOmitsAnEmptyRequestID(t *testing.T) {
	if _, ok := attributes(Message{Event: EventImportReady})["request_id"]; ok {
		t.Fatal("an empty request_id must not be an attribute")
	}
}

func TestPubSubProducerFailsWhenTheTopicIsMissing(t *testing.T) {
	emulatorClient(t)
	contract, blobs, _ := setupBus(t)
	producer, err := NewPubSubProducer(context.Background(), config.PubSub{Project: emulatorProject, TopicPrefix: "expendit-absent-" + uuid.NewString()[:8]}, contract, blobs)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	msg := Message{Event: EventImportReady, Topic: TopicRequests, Key: "k", Value: []byte(`{}`)}
	// No ack, so an error: the outbox must not mark the row published.
	if err := producer.Write(ctx, msg); err == nil {
		t.Fatal("a publish to a topic that does not exist reported success")
	}
}
