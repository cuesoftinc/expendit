package jobs

import (
	"context"
	"errors"
	"testing"

	"github.com/cuesoftinc/expendit/api/common/internal/app"
	"github.com/cuesoftinc/expendit/api/common/internal/bus"
	"github.com/cuesoftinc/expendit/api/common/internal/config"
)

type fakeProducer struct{}

func (fakeProducer) Message(context.Context, bus.Outgoing) (bus.Message, error) {
	return bus.Message{}, nil
}
func (fakeProducer) Write(context.Context, ...bus.Message) error { return nil }
func (fakeProducer) Close() error                                { return nil }

type fakeKafkaProducer struct{ fakeProducer }

func (fakeKafkaProducer) Heartbeat(context.Context, string) error { return nil }

type recordingHeartbeater struct{ sources []string }

func (r *recordingHeartbeater) Heartbeat(_ context.Context, source string) error {
	r.sources = append(r.sources, source)
	return nil
}

func TestHeartbeatJobFollowsTheKafkaItKeepsAwake(t *testing.T) {
	built := 0
	sent := &recordingHeartbeater{}
	restore := keepAwake
	keepAwake = func(*app.App) (bus.Heartbeater, error) { built++; return sent, nil }
	t.Cleanup(func() { keepAwake = restore })

	kafka := New(&app.App{Config: &config.Config{BusDriver: config.DriverKafka}}, fakeKafkaProducer{}, nil)
	pubsub := New(&app.App{Config: &config.Config{BusDriver: config.DriverPubSub}}, fakeProducer{}, nil)
	shared := New(&app.App{Config: &config.Config{BusDriver: config.DriverPubSub,
		Kafka: config.Kafka{Brokers: []string{"kafka:9092"}}}}, fakeProducer{}, nil)
	if kafka["heartbeat"] == nil {
		t.Fatal("the kafka driver keeps its heartbeat job")
	}
	if pubsub["heartbeat"] != nil {
		t.Fatal("pubsub with no Kafka has no heartbeat job")
	}
	// Staging: pubsub while Apparule still runs on the shared Kafka (D4).
	if shared["heartbeat"] == nil || built != 1 {
		t.Fatalf("pubsub beside a shared Kafka keeps it awake (writers built: %d)", built)
	}
	if err := shared["heartbeat"](context.Background()); err != nil || len(sent.sources) != 1 || sent.sources[0] != "reaper" {
		t.Fatalf("the heartbeat job sends through the shared-Kafka writer: %v %v", err, sent.sources)
	}
	for _, m := range []map[string]func(context.Context) error{kafka, pubsub, shared} {
		for _, name := range []string{"reaper", "tmp-cleanup", "retention"} {
			if m[name] == nil {
				t.Fatalf("%s must exist on every driver", name)
			}
		}
	}
}

func TestNoHeartbeatWhenTheSharedKafkaWriterFails(t *testing.T) {
	restore := keepAwake
	keepAwake = func(*app.App) (bus.Heartbeater, error) { return nil, errors.New("bad CA") }
	t.Cleanup(func() { keepAwake = restore })
	jobs := New(&app.App{Config: &config.Config{BusDriver: config.DriverPubSub,
		Kafka: config.Kafka{Brokers: []string{"kafka:9092"}}}}, fakeProducer{}, nil)
	if jobs["heartbeat"] != nil || jobs["reaper"] == nil {
		t.Fatal("a failed writer drops only the heartbeat")
	}
}
