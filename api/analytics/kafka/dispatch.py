"""The per-message routine both bus drivers share: the Kafka consumer loop and
the Pub/Sub push route are two front ends to Dispatcher.process.

Given one decoded envelope it checks the envelope and resolves the payload,
runs the handler with retries, and after repeated failure sends the event's
failed result. process returns once the message may be acknowledged (a Kafka
offset committed, a push answered 2xx); every outcome that returns is
acknowledged, as the consumer always did. The one outcome that is not is the
work being cancelled mid-message: CancelledError propagates, the offset stays
uncommitted and the push is answered 5xx, so the message comes again. Never
log the payload (never-log list).
"""

import asyncio
import enum
import logging
from collections.abc import Awaitable, Callable, Sequence

from contract import Contract, ContractError
from kafka import envelope
from kafka.topics import TOPIC_FOR
from storage import ObjectMissing, ObjectStore

log = logging.getLogger(__name__)

Handler = Callable[[dict], Awaitable[None]]

# Three attempts per message.
BACKOFF: Sequence[float] = (1.0, 4.0)


class Outcome(enum.Enum):
    HANDLED = "handled"
    # The envelope or payload can never succeed: dropped.
    INVALID = "invalid"
    # Kept failing: the event's failed result was sent (or could not be: the
    # owner's re-send is the backstop).
    FAILED = "failed"


class Dispatcher:
    """`handlers` maps each event this pool handles to its handler;
    `failures` maps an event to the handler that sends its failed result
    once the event keeps failing."""

    def __init__(
        self,
        handlers: dict[str, Handler],
        contract: Contract,
        store: ObjectStore,
        prefix: str,
        failures: dict[str, Handler] | None = None,
        backoff: Sequence[float] = BACKOFF,
    ):
        self.handlers = handlers
        self._failures = failures or {}
        self._backoff = backoff
        self._contract = contract
        self._store = store
        self._prefix = prefix

    def handles(self, event: str | None) -> bool:
        return event in self.handlers

    @staticmethod
    def lane_of(event: str) -> str:
        """The Kafka lane the event travels on: the name envelope.check expects
        on either driver."""
        return TOPIC_FOR[event]

    async def process(self, lane: str, value: dict, where: dict) -> Outcome:
        """Handles one of this pool's messages (the caller has checked
        handles(value["type"])). `where` says where it came from (topic and
        offset, or subscription and message id) and goes on every log line."""
        event = value["type"]
        request_id = value.get("request_id")
        extra = where | {"event": event, "request_id": request_id}
        data: dict | None = None
        token = envelope.REQUEST_ID.set(request_id)
        try:
            for attempt in range(len(self._backoff) + 1):
                if attempt:
                    await asyncio.sleep(self._backoff[attempt - 1])
                try:
                    if data is None:
                        _, data = await envelope.unwrap(lane, value, self._contract, self._store, self._prefix)
                except (ContractError, ObjectMissing, ValueError, KeyError):
                    # Can never succeed; skip rather than block the partition.
                    log.exception("dropping invalid message", extra=extra)
                    return Outcome.INVALID
                except Exception:  # noqa: BLE001 - storage may be briefly away
                    log.warning("could not read the payload; will retry", extra=extra | {"attempt": attempt + 1})
                    continue
                try:
                    await self.handlers[event](data)
                    return Outcome.HANDLED
                except Exception:  # noqa: BLE001 - retried, then a failed result
                    log.warning("handler failed; will retry", extra=extra | {"attempt": attempt + 1}, exc_info=True)
            log.error("message kept failing; sending a failed result and acknowledging", extra=extra)
            fail = self._failures.get(event)
            if fail is not None and data is not None:
                try:
                    await fail(data)
                except Exception:  # noqa: BLE001 - the owner's re-send is the backstop
                    log.exception("could not send the failed result", extra=extra)
            return Outcome.FAILED
        finally:
            envelope.REQUEST_ID.reset(token)
