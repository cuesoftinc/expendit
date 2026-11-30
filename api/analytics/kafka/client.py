"""aiokafka connection settings shared by the producer and consumers."""

import asyncio
import logging
import time
from collections.abc import Awaitable, Callable

from aiokafka.errors import KafkaConnectionError
from aiokafka.helpers import create_ssl_context

from app.config import Settings

log = logging.getLogger(__name__)

# Seconds the first connections may keep failing before startup gives up. A new Cloud Run revision on Direct VPC egress
# has no outbound route for its first 40 to 55 s, and the startup probe allows 240 s.
START_SECONDS = 150.0

# First wait between startup attempts; doubles up to START_PAUSE_MAX.
START_PAUSE = 2.0
START_PAUSE_MAX = 8.0


def ssl_context(ca: str):
    """KAFKA_SSL_CA is the CA certificate's PEM text, as in the Go and Node
    services (the broker's CA certificate text). A file path also works for
    native runs. Empty = the system trust store."""
    if not ca:
        return create_ssl_context()
    if "-----BEGIN" in ca:
        return create_ssl_context(cadata=ca)
    return create_ssl_context(cafile=ca)


def connection_kwargs(settings: Settings) -> dict:
    kwargs: dict = {"bootstrap_servers": settings.kafka_broker_list}
    if settings.kafka_username:
        # SASL/SCRAM over TLS, one user per service (S-11).
        kwargs.update(
            security_protocol="SASL_SSL",
            sasl_mechanism="SCRAM-SHA-256",
            sasl_plain_username=settings.kafka_username,
            sasl_plain_password=settings.kafka_password,
            ssl_context=ssl_context(settings.kafka_ssl_ca),
        )
    return kwargs


async def start_with_retry(
    name: str,
    start: Callable[[], Awaitable[None]],
    budget: float = START_SECONDS,
    deadline: float | None = None,
) -> None:
    """Runs a client's start, retrying a failed connection with backoff until
    budget seconds have passed, or until the time.monotonic value deadline when
    clients share one; the last error then propagates."""
    if deadline is None:
        deadline = time.monotonic() + budget
    pause = START_PAUSE
    while True:
        try:
            return await start()
        except (KafkaConnectionError, OSError, TimeoutError) as exc:
            if time.monotonic() + pause >= deadline:
                raise
            log.warning("kafka not reachable at startup; retrying", extra={"client": name, "error": type(exc).__name__, "retry_in": pause})
            await asyncio.sleep(pause)
            pause = min(pause * 2, START_PAUSE_MAX)
