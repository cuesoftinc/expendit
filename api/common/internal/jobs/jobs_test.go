package jobs

import (
	"context"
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

func TestHeartbeatJobExistsOnlyOnKafka(t *testing.T) {
	kafka := New(&app.App{Config: &config.Config{BusDriver: config.DriverKafka}}, fakeKafkaProducer{}, nil)
	pubsub := New(&app.App{Config: &config.Config{BusDriver: config.DriverPubSub}}, fakeProducer{}, nil)
	if kafka["heartbeat"] == nil {
		t.Fatal("the kafka driver keeps its heartbeat job")
	}
	if pubsub["heartbeat"] != nil {
		t.Fatal("pubsub has no heartbeat job")
	}
	for _, name := range []string{"reaper", "tmp-cleanup", "retention"} {
		if kafka[name] == nil || pubsub[name] == nil {
			t.Fatalf("%s must exist on both drivers", name)
		}
	}
}
