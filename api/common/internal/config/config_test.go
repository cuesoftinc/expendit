package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadReportsEveryMissingSetting(t *testing.T) {
	for _, k := range []string{"DATABASE_URL", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "JWT_SECRET", "SESSION_SECRET", "KAFKA_BROKERS", "STORAGE_BUCKET", "STORAGE_PREFIX", "UPLOAD_TICKET_PRIVATE_KEY", "STORAGE_DRIVER"} {
		t.Setenv(k, "")
	}
	_, err := Load()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, k := range []string{"DATABASE_URL", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "JWT_SECRET", "SESSION_SECRET", "KAFKA_BROKERS", "STORAGE_BUCKET", "STORAGE_PREFIX", "UPLOAD_TICKET_PRIVATE_KEY"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error does not name %s: %v", k, err)
		}
	}
}

func TestLoadParsesTheTicketKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("GOOGLE_CLIENT_ID", "id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("SESSION_SECRET", "session")
	t.Setenv("JWT_ACCESS_TTL", "")
	t.Setenv("JWT_EXPIRY_HOURS", "")
	t.Setenv("KAFKA_BROKERS", "a:9092, b:9092")
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("STORAGE_ENDPOINT", "localhost:9000")
	t.Setenv("STORAGE_BUCKET", "b")
	t.Setenv("STORAGE_PREFIX", "expendit/local/")
	t.Setenv("UPLOAD_TICKET_PRIVATE_KEY", "k1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Ticket.KeyID != "k1" || len(cfg.Ticket.PrivateKey) != 64 {
		t.Fatalf("ticket key: %+v", cfg.Ticket.KeyID)
	}
	if len(cfg.Kafka.Brokers) != 2 || cfg.Storage.Prefix != "expendit/local" || cfg.UploadMaxBytes != 15<<20 {
		t.Fatalf("parsed: %+v %q", cfg.Kafka.Brokers, cfg.Storage.Prefix)
	}

	t.Setenv("UPLOAD_TICKET_PRIVATE_KEY", "k1:short")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "UPLOAD_TICKET_PRIVATE_KEY") {
		t.Fatalf("want a key error, got %v", err)
	}
}

func TestLoadReadsTheSessionSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("GOOGLE_CLIENT_ID", "id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("SESSION_SECRET", "session")
	t.Setenv("KAFKA_BROKERS", "a:9092")
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("STORAGE_ENDPOINT", "localhost:9000")
	t.Setenv("STORAGE_BUCKET", "b")
	t.Setenv("STORAGE_PREFIX", "expendit/local")
	t.Setenv("UPLOAD_TICKET_PRIVATE_KEY", "k1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	t.Setenv("JWT_ACCESS_TTL", "")
	t.Setenv("JWT_EXPIRY_HOURS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.JWTAccessTTL != 24*time.Hour || cfg.Auth.SessionCookieName != "expendit_session" || cfg.Auth.SecureCookies {
		t.Fatalf("defaults: %+v", cfg.Auth)
	}

	t.Setenv("JWT_EXPIRY_HOURS", "2")
	if cfg, _ = Load(); cfg.Auth.JWTAccessTTL != 2*time.Hour {
		t.Fatalf("hours fallback: %v", cfg.Auth.JWTAccessTTL)
	}
	t.Setenv("JWT_ACCESS_TTL", "30m")
	t.Setenv("GOOGLE_REDIRECT_URI", "https://app.example.com/api/v1/auth/sso/google/callback")
	if cfg, _ = Load(); cfg.Auth.JWTAccessTTL != 30*time.Minute || !cfg.Auth.SecureCookies {
		t.Fatalf("explicit ttl: %+v", cfg.Auth)
	}

	t.Setenv("JWT_ACCESS_TTL", "soon")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "JWT_ACCESS_TTL") {
		t.Fatalf("want a ttl error, got %v", err)
	}
	t.Setenv("JWT_ACCESS_TTL", "")
	t.Setenv("JWT_SECRET", "short")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("want a secret error, got %v", err)
	}
}

func TestLoadReadsTheSettleSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("GOOGLE_CLIENT_ID", "id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("SESSION_SECRET", "session")
	t.Setenv("KAFKA_BROKERS", "a:9092")
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("STORAGE_ENDPOINT", "localhost:9000")
	t.Setenv("STORAGE_BUCKET", "b")
	t.Setenv("STORAGE_PREFIX", "expendit/local")
	t.Setenv("UPLOAD_TICKET_PRIVATE_KEY", "k1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	t.Setenv("K_SERVICE", "")
	t.Setenv("SETTLE_INVOKERS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OnCloudRun || len(cfg.SettleInvokers) != 0 {
		t.Fatalf("defaults: onCloudRun=%v invokers=%v", cfg.OnCloudRun, cfg.SettleInvokers)
	}

	t.Setenv("K_SERVICE", "expendit-api-common")
	t.Setenv("SETTLE_INVOKERS", " a@p.iam.gserviceaccount.com, b@p.iam.gserviceaccount.com ")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.OnCloudRun || len(cfg.SettleInvokers) != 2 || cfg.SettleInvokers[1] != "b@p.iam.gserviceaccount.com" {
		t.Fatalf("settings: onCloudRun=%v invokers=%v", cfg.OnCloudRun, cfg.SettleInvokers)
	}
}

// baseEnv sets everything Load needs besides the bus, and clears the bus.
func baseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("GOOGLE_CLIENT_ID", "id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("SESSION_SECRET", "session")
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("STORAGE_ENDPOINT", "localhost:9000")
	t.Setenv("STORAGE_BUCKET", "b")
	t.Setenv("STORAGE_PREFIX", "expendit/local")
	t.Setenv("UPLOAD_TICKET_PRIVATE_KEY", "k1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	for _, k := range []string{"BUS_DRIVER", "KAFKA_BROKERS", "KAFKA_USERNAME", "WAKE_EXTRACT_URL", "AIVEN_API_TOKEN",
		"PUBSUB_PROJECT", "GOOGLE_CLOUD_PROJECT", "PUBSUB_TOPIC_PREFIX", "PUBSUB_PUSH_INVOKERS"} {
		t.Setenv(k, "")
	}
}

func TestBusDriverDefaultsToKafkaAndNeedsBrokers(t *testing.T) {
	baseEnv(t)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "KAFKA_BROKERS") {
		t.Fatalf("kafka by default must require KAFKA_BROKERS, got %v", err)
	}
	t.Setenv("KAFKA_BROKERS", "a:9092")
	t.Setenv("WAKE_EXTRACT_URL", "https://extract")
	t.Setenv("AIVEN_API_TOKEN", "t")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BusDriver != DriverKafka || cfg.Wake.Extract != "https://extract" || cfg.Aiven.APIToken != "t" || len(cfg.Kafka.Brokers) != 1 {
		t.Fatalf("kafka driver reads its settings: %+v", cfg)
	}
}

func TestPubSubDriverStartsWithoutAnyKafkaSetting(t *testing.T) {
	baseEnv(t)
	t.Setenv("BUS_DRIVER", "pubsub")
	t.Setenv("PUBSUB_PROJECT", "proj")
	t.Setenv("PUBSUB_PUSH_INVOKERS", "push@proj.iam.gserviceaccount.com, other@x.io")
	// Set, but pubsub must not read them.
	t.Setenv("WAKE_EXTRACT_URL", "https://extract")
	t.Setenv("AIVEN_API_TOKEN", "t")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("pubsub needs no KAFKA_*: %v", err)
	}
	if cfg.BusDriver != DriverPubSub || cfg.PubSub.Project != "proj" || cfg.PubSub.TopicPrefix != "expendit" ||
		len(cfg.PushInvokers) != 2 || cfg.PushInvokers[0] != "push@proj.iam.gserviceaccount.com" {
		t.Fatalf("pubsub settings: %+v %+v", cfg.PubSub, cfg.PushInvokers)
	}
	if len(cfg.Kafka.Brokers) != 0 || cfg.Wake != (Wake{}) || cfg.Aiven != (Aiven{}) {
		t.Fatalf("pubsub read kafka, wake or aiven settings: %+v %+v %+v", cfg.Kafka, cfg.Wake, cfg.Aiven)
	}
}

func TestPubSubReadsASharedKafkaOnlyWhenBrokersAreSet(t *testing.T) {
	baseEnv(t)
	t.Setenv("BUS_DRIVER", "pubsub")
	t.Setenv("PUBSUB_PROJECT", "proj")
	t.Setenv("KAFKA_BROKERS", "a:9092,b:9092")
	t.Setenv("KAFKA_USERNAME", "u")
	t.Setenv("AIVEN_API_TOKEN", "t")
	t.Setenv("WAKE_EXTRACT_URL", "https://extract")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Kafka.Brokers) != 2 || cfg.Kafka.Username != "u" || cfg.Aiven.APIToken != "t" {
		t.Fatalf("pubsub beside a shared Kafka reads it for the heartbeat: %+v %+v", cfg.Kafka, cfg.Aiven)
	}
	if cfg.Wake != (Wake{}) {
		t.Fatalf("pubsub never wakes services: %+v", cfg.Wake)
	}
}

func TestPubSubProjectFallsBackToTheGoogleCloudProject(t *testing.T) {
	baseEnv(t)
	t.Setenv("BUS_DRIVER", "pubsub")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PUBSUB_PROJECT") {
		t.Fatalf("a project is required with pubsub, got %v", err)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "fallback")
	t.Setenv("PUBSUB_TOPIC_PREFIX", "expendit-stg")
	cfg, err := Load()
	if err != nil || cfg.PubSub.Project != "fallback" || cfg.PubSub.TopicPrefix != "expendit-stg" {
		t.Fatalf("%+v %v", cfg.PubSub, err)
	}
}

func TestUnknownBusDriverFailsAtStartup(t *testing.T) {
	baseEnv(t)
	t.Setenv("BUS_DRIVER", "rabbitmq")
	t.Setenv("KAFKA_BROKERS", "a:9092")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "BUS_DRIVER") {
		t.Fatalf("want a BUS_DRIVER error, got %v", err)
	}
}
