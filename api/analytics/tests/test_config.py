"""BUS_DRIVER: kafka needs KAFKA_BROKERS; pubsub needs none of KAFKA_*; anything else fails."""

import pytest
from pydantic import ValidationError

from app.config import Settings

BASE = {"STORAGE_BUCKET": "bucket", "STORAGE_PREFIX": "expendit/test"}


@pytest.fixture(autouse=True)
def clean_env(monkeypatch):
    for name in (
        "BUS_DRIVER", "KAFKA_BROKERS", "KAFKA_USERNAME", "KAFKA_PASSWORD", "KAFKA_SSL_CA", "PUBSUB_PROJECT",
        "PUBSUB_TOPIC_PREFIX", "PUBSUB_PUSH_INVOKERS", "GOOGLE_CLOUD_PROJECT",
    ):
        monkeypatch.delenv(name, raising=False)
    for name, value in BASE.items():
        monkeypatch.setenv(name, value)


def settings(monkeypatch, **env: str) -> Settings:
    for name, value in env.items():
        monkeypatch.setenv(name, value)
    return Settings(_env_file=None)


def test_kafka_is_the_default_and_still_needs_brokers(monkeypatch):
    with pytest.raises(ValidationError, match="KAFKA_BROKERS"):
        settings(monkeypatch)
    with pytest.raises(ValidationError, match="KAFKA_BROKERS"):
        settings(monkeypatch, BUS_DRIVER="kafka", KAFKA_BROKERS=" , ")
    s = settings(monkeypatch, KAFKA_BROKERS="a:9092, b:9092")
    assert s.bus_driver == "kafka" and s.kafka_broker_list == ["a:9092", "b:9092"]


def test_pubsub_starts_without_any_kafka_setting(monkeypatch):
    s = settings(monkeypatch, BUS_DRIVER="pubsub", PUBSUB_PROJECT="expendit-stg")
    assert s.bus_driver == "pubsub" and s.kafka_brokers == ""
    assert s.pubsub_project_id == "expendit-stg" and s.pubsub_topic_prefix == "expendit"
    assert s.pubsub_push_invoker_list == []


def test_pubsub_project_falls_back_to_the_google_cloud_project(monkeypatch):
    assert settings(monkeypatch, BUS_DRIVER="pubsub", GOOGLE_CLOUD_PROJECT="adc-project").pubsub_project_id == "adc-project"
    s = settings(monkeypatch, PUBSUB_PROJECT="topics-project")
    assert s.pubsub_project_id == "topics-project"


def test_pubsub_needs_a_project(monkeypatch):
    with pytest.raises(ValidationError, match="PUBSUB_PROJECT"):
        settings(monkeypatch, BUS_DRIVER="pubsub")


def test_pubsub_push_invokers_are_a_comma_separated_list(monkeypatch):
    s = settings(
        monkeypatch, BUS_DRIVER="pubsub", PUBSUB_PROJECT="p", PUBSUB_PUSH_INVOKERS="a@p.iam.gserviceaccount.com, b@p.iam.gserviceaccount.com,",
        PUBSUB_TOPIC_PREFIX="expendit-stg",
    )
    assert s.pubsub_push_invoker_list == ["a@p.iam.gserviceaccount.com", "b@p.iam.gserviceaccount.com"]
    assert s.pubsub_topic_prefix == "expendit-stg"


@pytest.mark.parametrize("driver", ["rabbitmq", "Kafka", "", "pubsub "])
def test_an_unknown_driver_fails_at_startup(monkeypatch, driver):
    with pytest.raises(ValidationError, match="bus_driver"):
        settings(monkeypatch, BUS_DRIVER=driver, KAFKA_BROKERS="a:9092", PUBSUB_PROJECT="p")


def test_a_startup_error_never_prints_a_secret(monkeypatch):
    monkeypatch.setenv("GEMINI_API_KEY", "gemini-secret-value")
    monkeypatch.setenv("KAFKA_PASSWORD", "kafka-secret-value")
    with pytest.raises(ValidationError) as failed:
        settings(monkeypatch, BUS_DRIVER="pubsub")
    assert "secret-value" not in str(failed.value)
