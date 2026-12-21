// Package config is the typed environment config (CueLABS standard: fail
// fast on missing settings). Names follow docs/system-design.md §10.3.
// Nothing else in the service reads the environment.
package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port        string
	CORSOrigins []string
	DatabaseURL string

	// BusDriver picks the message bus: DriverKafka (default; self-host) or
	// DriverPubSub (hosted). Wake is read only on DriverKafka; PubSub and
	// PushInvokers only on DriverPubSub. On DriverPubSub, Kafka and Aiven are
	// read only when KAFKA_BROKERS is set: the reaper then keeps a shared
	// managed Kafka awake for products still on it (heartbeat only).
	BusDriver string
	Kafka     Kafka
	PubSub    PubSub
	Redis     Redis
	Storage   Storage
	Wake      Wake
	Aiven     Aiven

	Auth Auth

	Ticket Ticket

	// Cloud Scheduler's OIDC token: audience and invoker service account.
	// Unset, /internal/jobs answers 503.
	SchedulerAudience     string
	SchedulerInvokerEmail string
	// SettleInvokers are the service accounts besides the scheduler's that
	// may call /internal/settle with an ID token for SchedulerAudience.
	SettleInvokers []string
	// PushInvokers are the service accounts (the Pub/Sub push subscriptions'
	// identity) that may call /internal/pubsub/* with an ID token for
	// SchedulerAudience. Used only with DriverPubSub.
	PushInvokers []string

	// OnCloudRun is true in a Cloud Run service, where CPU is allocated only
	// while a request runs.
	OnCloudRun bool

	// Limits enforced before a ticket exists (engineering.md §3).
	UploadsPerHour  int
	UploadsPerDay   int
	UploadBytesDay  int64
	UploadMaxBytes  int64
	ImportReapAfter time.Duration
}

// Auth is Google sign-in plus the session the API issues after it.
type Auth struct {
	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURI  string
	JWTSecret          string
	JWTAccessTTL       time.Duration
	// SessionSecret seals the token held for a handoff replay.
	SessionSecret     string
	SessionCookieName string
	OAuthStateCookie  string
	// SecureCookies follows the redirect URI scheme: https sets Secure.
	SecureCookies bool
}

// The bus drivers BUS_DRIVER accepts.
const (
	DriverKafka  = "kafka"
	DriverPubSub = "pubsub"
)

// PubSub names the Google Pub/Sub topics: <TopicPrefix>-uploads, -requests
// and -results in Project. The runtime service account is the identity; there
// is no credential setting (PUBSUB_EMULATOR_HOST is read by the Google client).
type PubSub struct {
	Project     string
	TopicPrefix string
}

type Kafka struct {
	Brokers  []string
	Username string
	Password string
	SSLCA    string
}

// Wake holds the base URLs of the services to settle after publishing for
// them (scale to zero, system-design.md §16 I-16). Empty where every
// service always runs (compose, Helm).
type Wake struct {
	Extract string
	Compute string
}

// Aiven lets the reaper power the Kafka service back on when Aiven powered it
// off for being idle (§16 I-17). All three set, or the watchdog is off.
type Aiven struct {
	APIToken     string
	Project      string
	KafkaService string
}

type Redis struct {
	Host     string
	Port     string
	Username string
	Password string
	TLS      bool
	DB       int
	// KeyPrefix leads every key (the shared Valkey ACL allows expendit:* only).
	KeyPrefix string
}

type Storage struct {
	Driver    string // gcs | s3
	Bucket    string
	Prefix    string // e.g. expendit/stg
	Endpoint  string
	AccessKey string
	SecretKey string
	UseSSL    bool
}

type Ticket struct {
	KeyID      string
	PrivateKey ed25519.PrivateKey
	TTL        time.Duration
}

// Load reads the environment; it returns every missing setting at once.
func Load() (*Config, error) {
	var missing []string
	need := func(name string) string {
		v := strings.TrimSpace(os.Getenv(name))
		if v == "" {
			missing = append(missing, name)
		}
		return v
	}

	cfg := &Config{
		Port:        or(os.Getenv("PORT"), "8080"),
		CORSOrigins: split(or(os.Getenv("CORS_ORIGINS"), "http://localhost:3000")),
		DatabaseURL: need("DATABASE_URL"),
		Auth: Auth{
			GoogleClientID:     need("GOOGLE_CLIENT_ID"),
			GoogleClientSecret: need("GOOGLE_CLIENT_SECRET"),
			GoogleRedirectURI:  or(os.Getenv("GOOGLE_REDIRECT_URI"), "http://localhost:3000/api/v1/auth/sso/google/callback"),
			JWTSecret:          need("JWT_SECRET"),
			SessionSecret:      need("SESSION_SECRET"),
			SessionCookieName:  or(os.Getenv("SESSION_COOKIE_NAME"), "expendit_session"),
			OAuthStateCookie:   or(os.Getenv("OAUTH_STATE_COOKIE"), "expendit_oauth_state"),
		},
		Redis: Redis{
			Host:      os.Getenv("REDIS_HOST"),
			Port:      or(os.Getenv("REDIS_PORT"), "6379"),
			Username:  os.Getenv("REDIS_USERNAME"),
			Password:  os.Getenv("REDIS_PASSWORD"),
			TLS:       os.Getenv("REDIS_TLS") == "true",
			DB:        atoi(os.Getenv("REDIS_DB"), 0),
			KeyPrefix: strings.TrimRight(or(os.Getenv("REDIS_KEY_PREFIX"), "expendit"), ":"),
		},
		Storage: Storage{
			Driver:    or(os.Getenv("STORAGE_DRIVER"), "gcs"),
			Bucket:    need("STORAGE_BUCKET"),
			Prefix:    strings.TrimRight(need("STORAGE_PREFIX"), "/"),
			Endpoint:  os.Getenv("STORAGE_ENDPOINT"),
			AccessKey: os.Getenv("STORAGE_ACCESS_KEY"),
			SecretKey: os.Getenv("STORAGE_SECRET_KEY"),
			UseSSL:    os.Getenv("STORAGE_USE_SSL") != "false",
		},
		SchedulerAudience:     strings.TrimRight(strings.TrimSpace(os.Getenv("SCHEDULER_AUDIENCE")), "/"),
		SchedulerInvokerEmail: strings.TrimSpace(os.Getenv("SCHEDULER_INVOKER_EMAIL")),
		SettleInvokers:        split(os.Getenv("SETTLE_INVOKERS")),
		OnCloudRun:            os.Getenv("K_SERVICE") != "",
		UploadsPerHour:        atoi(os.Getenv("UPLOADS_PER_HOUR"), 10),
		UploadsPerDay:         atoi(os.Getenv("UPLOADS_PER_DAY"), 30),
		UploadBytesDay:        int64(atoi(os.Getenv("UPLOAD_BYTES_PER_DAY"), 200<<20)),
		UploadMaxBytes:        15 << 20, // S-6
		ImportReapAfter:       10 * time.Minute,
	}

	cfg.BusDriver = or(os.Getenv("BUS_DRIVER"), DriverKafka)
	switch cfg.BusDriver {
	case DriverKafka:
		cfg.Kafka = kafkaFromEnv(split(need("KAFKA_BROKERS")))
		cfg.Wake = Wake{
			Extract: strings.TrimSpace(os.Getenv("WAKE_EXTRACT_URL")),
			Compute: strings.TrimSpace(os.Getenv("WAKE_COMPUTE_URL")),
		}
		cfg.Aiven = aivenFromEnv()
	case DriverPubSub:
		// Staging shares one managed Kafka with Apparule until it moves too (D4):
		// while KAFKA_BROKERS is delivered, the reaper sends the heartbeat that
		// keeps it from powering off. Expendit itself never uses Kafka here.
		if brokers := split(os.Getenv("KAFKA_BROKERS")); len(brokers) > 0 {
			cfg.Kafka = kafkaFromEnv(brokers)
			cfg.Aiven = aivenFromEnv()
		}
		cfg.PubSub = PubSub{
			Project:     or(os.Getenv("PUBSUB_PROJECT"), os.Getenv("GOOGLE_CLOUD_PROJECT")),
			TopicPrefix: or(os.Getenv("PUBSUB_TOPIC_PREFIX"), "expendit"),
		}
		if cfg.PubSub.Project == "" {
			missing = append(missing, "PUBSUB_PROJECT (or GOOGLE_CLOUD_PROJECT)")
		}
		cfg.PushInvokers = split(os.Getenv("PUBSUB_PUSH_INVOKERS"))
	default:
		missing = append(missing, fmt.Sprintf("BUS_DRIVER (kafka|pubsub, not %q)", cfg.BusDriver))
	}

	if cfg.Storage.Driver != "gcs" && cfg.Storage.Driver != "s3" {
		missing = append(missing, "STORAGE_DRIVER (gcs|s3)")
	}
	if cfg.Storage.Driver == "s3" && cfg.Storage.Endpoint == "" {
		missing = append(missing, "STORAGE_ENDPOINT")
	}

	cfg.Auth.SecureCookies = strings.HasPrefix(cfg.Auth.GoogleRedirectURI, "https://")
	cfg.Auth.JWTAccessTTL = accessTTL(&missing)
	if len(cfg.Auth.JWTSecret) < 32 && cfg.Auth.JWTSecret != "" {
		missing = append(missing, "JWT_SECRET (at least 32 characters)")
	}

	ticket, err := parseTicketKey(need("UPLOAD_TICKET_PRIVATE_KEY"))
	if err != nil && !errors.Is(err, errEmpty) {
		missing = append(missing, "UPLOAD_TICKET_PRIVATE_KEY ("+err.Error()+")")
	}
	cfg.Ticket = ticket

	if len(missing) > 0 {
		return nil, fmt.Errorf("missing or invalid configuration: %s", strings.Join(missing, ", "))
	}
	return cfg, nil
}

// accessTTL reads JWT_ACCESS_TTL (a Go duration), else JWT_EXPIRY_HOURS, else 24h.
func accessTTL(missing *[]string) time.Duration {
	if v := strings.TrimSpace(os.Getenv("JWT_ACCESS_TTL")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			*missing = append(*missing, "JWT_ACCESS_TTL (want a positive duration such as 24h)")
			return 0
		}
		return d
	}
	return time.Duration(atoi(os.Getenv("JWT_EXPIRY_HOURS"), 24)) * time.Hour
}

var errEmpty = errors.New("empty")

// parseTicketKey reads kid:<base64url 32-byte Ed25519 seed>.
func parseTicketKey(raw string) (Ticket, error) {
	if raw == "" {
		return Ticket{}, errEmpty
	}
	kid, encoded, ok := strings.Cut(raw, ":")
	seed, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(encoded, "="))
	if !ok || kid == "" || err != nil || len(seed) != ed25519.SeedSize {
		return Ticket{}, errors.New("want kid:<base64url 32-byte seed>")
	}
	return Ticket{KeyID: kid, PrivateKey: ed25519.NewKeyFromSeed(seed), TTL: 5 * time.Minute}, nil
}

func or(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

func split(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func atoi(v string, fallback int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		return n
	}
	return fallback
}

func kafkaFromEnv(brokers []string) Kafka {
	return Kafka{
		Brokers:  brokers,
		Username: os.Getenv("KAFKA_USERNAME"),
		Password: os.Getenv("KAFKA_PASSWORD"),
		SSLCA:    os.Getenv("KAFKA_SSL_CA"),
	}
}

func aivenFromEnv() Aiven {
	return Aiven{
		APIToken:     strings.TrimSpace(os.Getenv("AIVEN_API_TOKEN")),
		Project:      strings.TrimSpace(os.Getenv("AIVEN_PROJECT")),
		KafkaService: strings.TrimSpace(os.Getenv("AIVEN_KAFKA_SERVICE")),
	}
}
