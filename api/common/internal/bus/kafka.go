package bus

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	kgo "github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl/scram"

	"github.com/cuesoftinc/expendit/api/common/internal/config"
)

// The Kafka driver (BUS_DRIVER=kafka, the default): a producer and one
// consumer loop per lane.

func dialer(cfg config.Kafka) (*kgo.Dialer, *kgo.Transport, error) {
	d := &kgo.Dialer{Timeout: 10 * time.Second, DualStack: true}
	t := &kgo.Transport{}
	if cfg.Username == "" {
		return d, t, nil
	}
	// SASL/SCRAM over TLS, one user per service (S-11).
	mechanism, err := scram.Mechanism(scram.SHA256, cfg.Username, cfg.Password)
	if err != nil {
		return nil, nil, err
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.SSLCA != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(cfg.SSLCA)) {
			return nil, nil, errors.New("KAFKA_SSL_CA is not a PEM certificate")
		}
		tlsCfg.RootCAs = pool
	}
	d.SASLMechanism, d.TLS = mechanism, tlsCfg
	t.SASL, t.TLS = mechanism, tlsCfg
	return d, t, nil
}

// KafkaProducer publishes envelopes to Kafka; only the outbox publisher uses it.
type KafkaProducer struct {
	*Builder
	writer *kgo.Writer
}

func NewKafkaProducer(cfg config.Kafka, contract *Contract, blobs Blobs) (*KafkaProducer, error) {
	_, transport, err := dialer(cfg)
	if err != nil {
		return nil, err
	}
	return &KafkaProducer{
		Builder: NewBuilder(contract, blobs),
		writer: &kgo.Writer{
			Addr:         kgo.TCP(cfg.Brokers...),
			Balancer:     &kgo.Hash{},
			RequiredAcks: kgo.RequireAll,
			Transport:    transport,
			BatchTimeout: 20 * time.Millisecond,
		},
	}, nil
}

func (p *KafkaProducer) Close() error { return p.writer.Close() }

// Write sends the batch and returns once the brokers acknowledged all of it.
func (p *KafkaProducer) Write(ctx context.Context, msgs ...Message) error {
	out := make([]kgo.Message, len(msgs))
	for i, m := range msgs {
		out[i] = kgo.Message{Topic: m.Topic, Key: []byte(m.Key), Value: m.Value}
	}
	return p.writer.WriteMessages(ctx, out...)
}

// Heartbeat sends one EventHeartbeat straight to Kafka (not through the
// outbox, so no service is woken for it).
func (p *KafkaProducer) Heartbeat(ctx context.Context, source string) error {
	data, err := json.Marshal(map[string]string{"sent_at": time.Now().UTC().Format(time.RFC3339), "source": source})
	if err != nil {
		return err
	}
	msg, err := p.Message(ctx, Outgoing{Event: EventHeartbeat, Key: "heartbeat", Data: data})
	if err != nil {
		return err
	}
	return p.Write(ctx, msg)
}

type messageReader interface {
	FetchMessage(ctx context.Context) (kgo.Message, error)
	CommitMessages(ctx context.Context, msgs ...kgo.Message) error
	Close() error
}

// Consumer reads one topic and hands each message to its Router, which
// routes it to the handler for its event type.
type Consumer struct {
	*Router
	reader  messageReader
	running bool
	// group and lag answer CaughtUp; poll is the wait between checks.
	group string
	lag   lagClient
	poll  time.Duration
}

// lagClient is the slice of the broker client a lag check needs.
type lagClient interface {
	Metadata(ctx context.Context, req *kgo.MetadataRequest) (*kgo.MetadataResponse, error)
	ListOffsets(ctx context.Context, req *kgo.ListOffsetsRequest) (*kgo.ListOffsetsResponse, error)
	OffsetFetch(ctx context.Context, req *kgo.OffsetFetchRequest) (*kgo.OffsetFetchResponse, error)
}

func NewConsumer(cfg config.Kafka, group string, router *Router) (*Consumer, error) {
	d, transport, err := dialer(cfg)
	if err != nil {
		return nil, err
	}
	return &Consumer{
		Router: router,
		reader: kgo.NewReader(kgo.ReaderConfig{
			Brokers:     cfg.Brokers,
			GroupID:     group,
			Topic:       router.topic,
			Dialer:      d,
			StartOffset: kgo.FirstOffset,
			MaxWait:     time.Second,
		}),
		group: group, lag: &kgo.Client{Addr: kgo.TCP(cfg.Brokers...), Transport: transport, Timeout: 10 * time.Second},
	}, nil
}

func (c *Consumer) Running() bool { return c.running }

// Ping reports whether a broker answers a metadata request.
func (c *Consumer) Ping(ctx context.Context) error {
	_, err := c.lag.Metadata(ctx, &kgo.MetadataRequest{Topics: []string{c.topic}})
	return err
}

// CaughtUp reports whether the group has committed every message now on the
// topic, across all partitions and whichever instance holds them. On
// request-based CPU a consumer makes progress only while a request runs, so a
// request that must see its messages handled waits for this.
func (c *Consumer) CaughtUp(ctx context.Context) (bool, error) {
	meta, err := c.lag.Metadata(ctx, &kgo.MetadataRequest{Topics: []string{c.topic}})
	if err != nil {
		return false, err
	}
	if len(meta.Topics) != 1 || meta.Topics[0].Error != nil {
		return false, fmt.Errorf("metadata for %s: %v", c.topic, meta.Topics)
	}
	ids := make([]int, 0, len(meta.Topics[0].Partitions))
	reqs := make([]kgo.OffsetRequest, 0, 2*len(meta.Topics[0].Partitions))
	for _, p := range meta.Topics[0].Partitions {
		ids = append(ids, p.ID)
		reqs = append(reqs, kgo.FirstOffsetOf(p.ID), kgo.LastOffsetOf(p.ID))
	}
	offsets, err := c.lag.ListOffsets(ctx, &kgo.ListOffsetsRequest{Topics: map[string][]kgo.OffsetRequest{c.topic: reqs}})
	if err != nil {
		return false, err
	}
	committed, err := c.lag.OffsetFetch(ctx, &kgo.OffsetFetchRequest{GroupID: c.group, Topics: map[string][]int{c.topic: ids}})
	if err != nil {
		return false, err
	}
	if committed.Error != nil {
		return false, committed.Error
	}
	at := map[int]int64{}
	for _, p := range committed.Topics[c.topic] {
		if p.Error != nil {
			return false, p.Error
		}
		at[p.Partition] = p.CommittedOffset
	}
	for _, p := range offsets.Topics[c.topic] {
		if p.Error != nil {
			return false, p.Error
		}
		next, ok := at[p.Partition]
		if !ok || next < 0 {
			next = p.FirstOffset // never committed: the group starts at the first offset
		}
		if next < p.LastOffset {
			return false, nil
		}
	}
	return true, nil
}

// WaitCaughtUp polls CaughtUp until it holds or within passes.
func (c *Consumer) WaitCaughtUp(ctx context.Context, within time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	poll := c.poll
	if poll == 0 {
		poll = 250 * time.Millisecond
	}
	for {
		ok, err := c.CaughtUp(ctx)
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			if err != nil {
				return err
			}
			return fmt.Errorf("%s: group %s still behind after %s", c.topic, c.group, within)
		case <-time.After(poll):
		}
	}
}

// Run blocks until ctx ends or Kafka fails. A message that ctx interrupts
// is left uncommitted and redelivered.
func (c *Consumer) Run(ctx context.Context) error {
	c.running = true
	defer func() { c.running = false; _ = c.reader.Close() }()
	for {
		msg, err := c.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !c.process(ctx, msg) {
			return nil
		}
		if err := c.reader.CommitMessages(ctx, msg); err != nil && ctx.Err() == nil {
			return err
		}
	}
}

// process commits what Router.Process says to: false only when ctx ended
// first.
func (c *Consumer) process(ctx context.Context, msg kgo.Message) bool {
	return c.Process(ctx, msg.Value, "offset", msg.Offset)
}
