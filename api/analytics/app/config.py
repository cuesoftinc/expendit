"""Typed environment config (CueLABS standard: fail fast on missing settings).

Variable names follow system-design.md §10.3. Nothing else in the service
reads os.environ.
"""

from functools import lru_cache
from typing import Literal

from pydantic import Field, model_validator
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    # hide_input_in_errors: a startup error must never print API keys or passwords.
    model_config = SettingsConfigDict(env_file=".env", extra="ignore", hide_input_in_errors=True)

    port: int = 8082
    log_level: str = "INFO"

    # Which worker pool this process runs (D8). Cloud runs one pool per
    # worker pool; compose and Helm run "all" in one process.
    analytics_pool: Literal["extract", "compute", "all"] = "all"

    # Which message bus carries the work. kafka: compose, Helm and self-host
    # (consumers in this process, drained by /internal/settle). pubsub: Google
    # Pub/Sub on GCP (publisher only; Pub/Sub pushes work to /internal/pubsub).
    # Anything else fails at startup.
    bus_driver: Literal["kafka", "pubsub"] = "kafka"

    # Kafka: required only when bus_driver is kafka.
    kafka_brokers: str = ""
    kafka_username: str = ""
    kafka_password: str = ""
    kafka_ssl_ca: str = ""
    kafka_group_prefix: str = "expendit-analytics"

    # Pub/Sub: used only when bus_driver is pubsub. Topics are
    # <prefix>-uploads|requests|results. The project falls back to
    # GOOGLE_CLOUD_PROJECT. The push subscriptions' service account(s)
    # (comma-separated) may call POST /internal/pubsub with a Google ID token for
    # INTERNAL_AUDIENCE. PUBSUB_EMULATOR_HOST is read by the Google client itself.
    pubsub_project: str = ""
    pubsub_topic_prefix: str = "expendit"
    pubsub_push_invokers: str = ""

    # POST /internal/settle accepts a Google ID token for this audience (the
    # service's own URL) from these service accounts (comma-separated; api/common's).
    # Unset, the route answers 503.
    internal_audience: str = ""
    internal_invokers: str = ""

    # Object storage (S-3). gcs in cloud (ADC); s3 for MinIO in compose/self-host.
    storage_driver: Literal["gcs", "s3"] = "gcs"
    storage_bucket: str = Field(min_length=1)
    storage_prefix: str = Field(min_length=1, description="e.g. expendit/stg")
    storage_endpoint: str = ""
    storage_access_key: str = ""
    storage_secret_key: str = ""
    storage_use_ssl: bool = True

    # AI (X-4): Vertex via ADC in cloud; Groq/Gemini keys for self-host.
    google_cloud_project: str = ""
    vertex_location: str = "us-central1"
    groq_api_key: str = ""
    gemini_api_key: str = ""

    # JSON Schemas copied from api/common/contract at build time.
    contract_dir: str = "contract"

    @model_validator(mode="after")
    def _bus_settings(self) -> "Settings":
        if self.bus_driver == "kafka" and not self.kafka_broker_list:
            raise ValueError("KAFKA_BROKERS is required when BUS_DRIVER=kafka")
        if self.bus_driver == "pubsub":
            if not self.pubsub_project_id:
                raise ValueError("PUBSUB_PROJECT (or GOOGLE_CLOUD_PROJECT) is required when BUS_DRIVER=pubsub")
            if not self.pubsub_topic_prefix.strip():
                raise ValueError("PUBSUB_TOPIC_PREFIX must not be empty")
        return self

    @property
    def pubsub_project_id(self) -> str:
        return self.pubsub_project.strip() or self.google_cloud_project.strip()

    @property
    def pubsub_push_invoker_list(self) -> list[str]:
        return [i.strip() for i in self.pubsub_push_invokers.split(",") if i.strip()]

    @property
    def kafka_broker_list(self) -> list[str]:
        return [b.strip() for b in self.kafka_brokers.split(",") if b.strip()]

    @property
    def internal_invoker_list(self) -> list[str]:
        return [i.strip() for i in self.internal_invokers.split(",") if i.strip()]

    @property
    def runs_extract(self) -> bool:
        return self.analytics_pool in ("extract", "all")

    @property
    def runs_compute(self) -> bool:
        return self.analytics_pool in ("compute", "all")


@lru_cache
def get_settings() -> Settings:
    return Settings()  # type: ignore[call-arg]  # values come from the environment
