"""POST /internal/pubsub: Pub/Sub push delivery (BUS_DRIVER=pubsub).

A push subscription per pool (IaC filters on the `type` attribute) posts each
message here with a Google ID token from the push service account. The route
checks that token the way /internal/settle does (INTERNAL_AUDIENCE, but the
callers are PUBSUB_PUSH_INVOKERS), decodes the envelope and runs the same
per-message routine the Kafka consumer runs (kafka/dispatch.py).

The answer is the acknowledgement: 2xx (204) whenever the Kafka consumer would
have committed: handled, failed and recorded, off-contract, not ours, or a push
body that redelivery could not fix. 5xx only when it would not have committed:
the work was cancelled mid-message, so Pub/Sub redelivers (and dead-letters
after its attempts). 401 and 403 are refused callers; Pub/Sub retries those, so
a wrong push account shows up as unacked message age.
"""

import asyncio
import base64
import binascii
import json
import logging

from fastapi import APIRouter, Request
from fastapi.responses import JSONResponse, Response

from app.settle import check_caller, verify_google_token
from kafka import envelope
from kafka.dispatch import Dispatcher

log = logging.getLogger(__name__)


def _error(status: int, code: str, message: str) -> JSONResponse:
    return JSONResponse({"error": {"code": code, "message": message, "details": {}}}, status_code=status)


async def _envelope_of(request: Request) -> tuple[dict | None, dict]:
    """The envelope inside a push body (None when it holds none) and where it
    came from, for the logs. Never raises on a malformed body."""
    try:
        body = await request.json()
        message = body["message"]
        where = {
            "subscription": str(body.get("subscription", "")),
            "message_id": str(message.get("messageId", "")),
            "delivery_attempt": body.get("deliveryAttempt"),
        }
    except (ValueError, KeyError, AttributeError, TypeError):
        return None, {}
    try:
        value = json.loads(base64.b64decode(message["data"], validate=True).decode())
    except (KeyError, TypeError, ValueError, binascii.Error):
        return None, where
    return (value if isinstance(value, dict) else None), where


def router(
    dispatchers: list[Dispatcher],
    audience: str = "",
    invokers: list[str] | tuple[str, ...] = (),
    verify=verify_google_token,
) -> APIRouter:
    r = APIRouter()

    @r.post("/internal/pubsub")
    async def push(request: Request):
        if not audience or not invokers:
            log.error("pubsub push auth not configured")
            return _error(503, "unavailable", "Internal auth is not configured")
        caller = await check_caller(request, audience, invokers, verify)
        if caller == "unauthenticated":
            return _error(401, "unauthorized", "internal callers only")
        if caller == "forbidden":
            return _error(403, "forbidden", "not an allowed push account")

        value, where = await _envelope_of(request)
        event = envelope.event_of(value)
        if event is None:
            # Redelivery cannot fix it, and the Kafka consumer skips the same.
            log.warning("push body holds no envelope; acknowledging", extra=where)
            return Response(status_code=204)
        dispatcher = next((d for d in dispatchers if d.handles(event)), None)
        if dispatcher is None:
            log.warning("push message is not for this pool; acknowledging", extra=where | {"event": event})
            return Response(status_code=204)
        try:
            outcome = await dispatcher.process(dispatcher.lane_of(event), value, where)
        except asyncio.CancelledError:
            log.warning("push handling cancelled; not acknowledging", extra=where | {"event": event})
            return _error(503, "unavailable", "Cancelled; redeliver")
        log.info("push message done", extra=where | {"event": event, "outcome": outcome.value})
        return Response(status_code=204)

    return r
