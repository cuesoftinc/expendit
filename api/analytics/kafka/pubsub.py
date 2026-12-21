"""Pub/Sub publisher for BUS_DRIVER=pubsub: the same validated envelope as the
Kafka producer, published to <PUBSUB_TOPIC_PREFIX>-<lane> (kafka/topics.py).

The message data is the envelope's JSON bytes, unchanged. Attributes carry what
a subscription filter or a dashboard needs without opening the body: `type`,
`request_id` (left out when empty), `schema_version` and `product`. There is no
ordering key: every handler is idempotent by database state. The runtime
service account is the identity (ADC); no credential is configured here, and
PUBSUB_EMULATOR_HOST, when set, points the client at the emulator.
"""

import asyncio
import json
import logging

from google.cloud import pubsub_v1

from app.config import Settings
from contract import Contract
from kafka import envelope
from kafka.topics import pubsub_topic_id
from storage import ObjectStore

log = logging.getLogger(__name__)

PRODUCT = "expendit"

# Longest a send waits for the publish result. The client retries a failed
# publish itself; this only bounds a request that is stuck.
PUBLISH_SECONDS = 45.0


class PubSubProducer:
    """Same surface as kafka.producer.Producer. send returns once Pub/Sub has
    acknowledged the message, so a result is never reported sent before it is
    safe (the handler's retries and the owner's re-send cover a failure)."""

    def __init__(self, settings: Settings, contract: Contract, store: ObjectStore, client: pubsub_v1.PublisherClient | None = None):
        self._project = settings.pubsub_project_id
        self._topic_prefix = settings.pubsub_topic_prefix.strip()
        self._storage_prefix = settings.storage_prefix
        self._contract = contract
        self._store = store
        self._client = client

    async def start(self, deadline: float | None = None) -> None:
        """Builds the client (no network call is made until the first publish)."""
        if self._client is None:
            self._client = pubsub_v1.PublisherClient()
        log.info("pubsub publisher ready", extra={"project": self._project, "topic_prefix": self._topic_prefix})

    async def stop(self) -> None:
        if self._client is not None:
            # Flushes anything still batched; blocks, so off the event loop.
            await asyncio.to_thread(self._client.stop)
            self._client = None

    async def send(self, event: str, key: str, data: dict) -> None:
        """`key` is the Kafka partition key; Pub/Sub needs none."""
        if self._client is None:
            raise RuntimeError("pubsub publisher is not started")
        message = await envelope.wrap(event, data, self._contract, self._store, self._storage_prefix)
        body = json.dumps(message, separators=(",", ":")).encode()
        attributes = {"type": event, "schema_version": str(message["version"]), "product": PRODUCT}
        if message.get("request_id"):
            attributes["request_id"] = message["request_id"]
        topic = self._client.topic_path(self._project, pubsub_topic_id(self._topic_prefix, event))
        future = self._client.publish(topic, body, **attributes)
        await asyncio.wait_for(asyncio.wrap_future(future), PUBLISH_SECONDS)
