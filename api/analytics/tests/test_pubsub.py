"""The Pub/Sub publisher against the emulator (PUBSUB_EMULATOR_HOST, e.g. localhost:8681;
CI starts one). Skipped when no emulator is configured."""

import json
import os
import uuid
from types import SimpleNamespace

import pytest
from google.cloud import pubsub_v1

from kafka import envelope, topics
from kafka.pubsub import PubSubProducer
from tests.conftest import example

pytestmark = pytest.mark.skipif(not os.environ.get("PUBSUB_EMULATOR_HOST"), reason="PUBSUB_EMULATOR_HOST is not set")

PROJECT = "expendit-test"
PREFIX_STORAGE = "expendit/test"


def pull_one(subscriber, subscription: str):
    for _ in range(10):
        response = subscriber.pull(request={"subscription": subscription, "max_messages": 1}, timeout=10)
        if response.received_messages:
            subscriber.acknowledge(request={"subscription": subscription, "ack_ids": [response.received_messages[0].ack_id]})
            return response.received_messages[0].message
    raise AssertionError("nothing was published")


async def test_a_result_is_published_with_its_envelope_and_attributes(contract, store):
    prefix = f"expendit-t{uuid.uuid4().hex[:8]}"
    topic = f"projects/{PROJECT}/topics/{prefix}-results"
    subscription = f"projects/{PROJECT}/subscriptions/{prefix}-pull"
    admin = pubsub_v1.PublisherClient()
    subscriber = pubsub_v1.SubscriberClient()
    admin.create_topic(request={"name": topic})
    subscriber.create_subscription(request={"name": subscription, "topic": topic})

    settings = SimpleNamespace(pubsub_project_id=PROJECT, pubsub_topic_prefix=prefix, storage_prefix=PREFIX_STORAGE)
    producer = PubSubProducer(settings, contract, store)
    await producer.start()
    data = example("import.processed")["data"]
    token = envelope.REQUEST_ID.set("req-42")
    try:
        await producer.send(topics.IMPORT_PROCESSED, data["job_id"], data)
    finally:
        envelope.REQUEST_ID.reset(token)
        await producer.stop()

    try:
        message = pull_one(subscriber, subscription)
    finally:
        subscriber.delete_subscription(request={"subscription": subscription})
        admin.delete_topic(request={"topic": topic})
        subscriber.close()
        admin.stop()

    assert dict(message.attributes) == {
        "type": topics.IMPORT_PROCESSED,
        "request_id": "req-42",
        "schema_version": "1.0",
        "product": "expendit",
    }
    assert message.ordering_key == ""
    sent = json.loads(message.data)
    contract.validate_envelope(sent)
    assert sent["type"] == topics.IMPORT_PROCESSED and sent["request_id"] == "req-42"
    # The same claim-check as on Kafka: the payload is in the store, not on the bus.
    assert "data" not in sent
    assert json.loads(store.objects[sent["data_ref"]["key"]]) == data


async def test_request_id_is_left_out_when_there_is_none(contract, store):
    prefix = f"expendit-t{uuid.uuid4().hex[:8]}"
    topic = f"projects/{PROJECT}/topics/{prefix}-results"
    subscription = f"projects/{PROJECT}/subscriptions/{prefix}-pull"
    admin = pubsub_v1.PublisherClient()
    subscriber = pubsub_v1.SubscriberClient()
    admin.create_topic(request={"name": topic})
    subscriber.create_subscription(request={"name": subscription, "topic": topic})

    producer = PubSubProducer(SimpleNamespace(pubsub_project_id=PROJECT, pubsub_topic_prefix=prefix, storage_prefix=PREFIX_STORAGE), contract, store)
    await producer.start()
    data = example("import.processed")["data"]
    try:
        await producer.send(topics.IMPORT_PROCESSED, data["job_id"], data)
    finally:
        await producer.stop()
    try:
        message = pull_one(subscriber, subscription)
    finally:
        subscriber.delete_subscription(request={"subscription": subscription})
        admin.delete_topic(request={"topic": topic})
        subscriber.close()
        admin.stop()
    assert "request_id" not in message.attributes and message.attributes["product"] == "expendit"


async def test_a_missing_topic_fails_the_send(contract, store):
    producer = PubSubProducer(
        SimpleNamespace(pubsub_project_id=PROJECT, pubsub_topic_prefix=f"expendit-absent{uuid.uuid4().hex[:8]}", storage_prefix=PREFIX_STORAGE),
        contract,
        store,
    )
    await producer.start()
    data = example("import.processed")["data"]
    try:
        with pytest.raises(Exception, match="NotFound|not found|404"):
            await producer.send(topics.IMPORT_PROCESSED, data["job_id"], data)
    finally:
        await producer.stop()


def test_topic_ids_follow_the_lane_mapping():
    assert topics.pubsub_topic_id("expendit", topics.IMPORT_PROCESSED) == "expendit-results"
    assert topics.pubsub_topic_id("expendit", topics.STATEMENT_MAPPED) == "expendit-results"
    assert topics.pubsub_topic_id("expendit", topics.COMPUTE_RESULTS) == "expendit-results"
    assert topics.pubsub_topic_id("x", topics.IMPORT_READY) == "x-requests"
    assert topics.pubsub_topic_id("x", topics.UPLOAD_RECEIVED) == "x-uploads"
