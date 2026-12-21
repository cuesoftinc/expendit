"""api/analytics: every processing decision (system-design.md §4).

No public ingress. HTTP serves /health, /ready, POST /internal/settle and
POST /internal/pubsub. BUS_DRIVER picks how the work arrives. kafka (default;
compose, Helm, self-host): consumers run in this process, and in cloud the
pools scale to zero on request-based CPU, so common settles a pool after
publishing for it and the pool handles everything waiting before it answers
(§16 I-16). pubsub (GCP): no consumer and no drain; Pub/Sub pushes each message
to POST /internal/pubsub and the pool handles it inside that request, while a
publisher sends the results. ANALYTICS_POOL picks the worker pool: extract
(parsing, AI) or compute (ratios, tax, validation), or both in one process for
compose and Helm (D8).
"""

import logging
import time
from contextlib import asynccontextmanager

from fastapi import FastAPI

from app import push, settle
from app.config import get_settings
from compute.handler import ComputeHandler
from contract import Contract
from extract.ai.enhancer import AIEnhancer
from extract.mapping.pipeline import StatementPipeline
from extract.pipeline import ImportPipeline
from health import router as health_router
from kafka import topics
from kafka.client import START_SECONDS
from kafka.consumer import Consumer
from kafka.dispatch import Dispatcher
from kafka.producer import Producer
from storage import from_settings
from telemetry import configure as configure_logging

log = logging.getLogger("analytics")


@asynccontextmanager
async def lifespan(app: FastAPI):
    settings = get_settings()
    configure_logging(settings.log_level)

    contract = Contract(settings.contract_dir)
    store = from_settings(settings)
    pubsub = settings.bus_driver == "pubsub"
    if pubsub:
        from kafka.pubsub import PubSubProducer  # keeps the Pub/Sub client out of Kafka runs

        producer = PubSubProducer(settings, contract, store)
    else:
        producer = Producer(settings, contract, store)
    ai = AIEnhancer.from_settings(settings)
    # One entry per worker pool this process runs: its name, the events it
    # handles and the handlers that send a failed result.
    pools: list[tuple[str, dict, dict]] = []

    if settings.runs_extract:
        imports = ImportPipeline(store, ai)
        statements = StatementPipeline(store)

        async def on_import_ready(msg: dict) -> None:
            start = time.monotonic()
            log.info("import received", extra={"step": "import.ready", "job_id": msg["job_id"], "org_id": msg["org_id"],
                                               "source": msg["source"], "file_type": msg.get("file_type"), "ai_allowed": msg["ai_allowed"]})
            result = await imports.run(msg)
            await producer.send(topics.IMPORT_PROCESSED, msg["job_id"], result)
            log.info("import processed; result sent", extra={
                "step": "import.processed", "job_id": msg["job_id"], "status": result["status"],
                "error_code": result.get("error_code"), "parsed": result.get("total_parsed", 0),
                "duplicates": result.get("duplicates_found", 0), "anomalies": len(result.get("anomalies", [])),
                "ms": round((time.monotonic() - start) * 1000)})

        async def on_statement_ready(msg: dict) -> None:
            start = time.monotonic()
            log.info("statement received", extra={"step": "statement.ready", "statement_id": msg["statement_id"],
                                                  "org_id": msg["org_id"], "kind": msg["kind"], "file_type": msg["file_type"]})
            result = await statements.run(msg)
            await producer.send(topics.STATEMENT_MAPPED, msg["statement_id"], result)
            log.info("statement mapped; result sent", extra={
                "step": "statement.mapped", "statement_id": msg["statement_id"], "status": result["status"],
                "error_code": result.get("error_code"), "line_items": len(result.get("line_items", [])),
                "ms": round((time.monotonic() - start) * 1000)})

        async def on_import_failed(msg: dict) -> None:
            await producer.send(topics.IMPORT_PROCESSED, msg["job_id"], {
                "job_id": msg["job_id"], "org_id": msg["org_id"], "status": "failed", "error_code": "processing_error"})

        async def on_statement_failed(msg: dict) -> None:
            await producer.send(topics.STATEMENT_MAPPED, msg["statement_id"], {
                "statement_id": msg["statement_id"], "org_id": msg["org_id"], "status": "failed",
                "error_code": "processing_error"})

        pools.append(
            (
                "extract",
                {topics.IMPORT_READY: on_import_ready, topics.STATEMENT_READY: on_statement_ready},
                {topics.IMPORT_READY: on_import_failed, topics.STATEMENT_READY: on_statement_failed},
            )
        )

    if settings.runs_compute:
        compute = ComputeHandler(ai)

        async def on_compute_requested(msg: dict) -> None:
            start = time.monotonic()
            log.info("computation received", extra={"step": "compute.requested", "kind": msg["kind"],
                                                    "org_id": msg["org_id"], "request_id": msg["request_id"]})
            result = await compute.run(msg)
            await producer.send(topics.COMPUTE_RESULTS, msg["org_id"], result)
            log.info("computation done; result sent", extra={
                "step": "compute.results", "kind": msg["kind"], "request_id": msg["request_id"], "status": result["status"],
                "error_code": result.get("error_code"), "ms": round((time.monotonic() - start) * 1000)})

        async def on_heartbeat(msg: dict) -> None:
            """Keep-alive traffic for Kafka only (§16 I-17): nothing to do."""

        async def on_compute_failed(msg: dict) -> None:
            await producer.send(topics.COMPUTE_RESULTS, msg["org_id"], compute.failed(msg))

        # The heartbeat is Kafka-only: pubsub never publishes it, so no handler.
        compute_handlers = {topics.COMPUTE_REQUESTED: on_compute_requested}
        if not pubsub:
            compute_handlers[topics.HEARTBEAT] = on_heartbeat
        pools.append(("compute", compute_handlers, {topics.COMPUTE_REQUESTED: on_compute_failed}))

    consumers: list[Consumer] = []
    deadline = time.monotonic() + START_SECONDS
    await producer.start(deadline)
    if pubsub:
        # No consumer and nothing to drain: Pub/Sub pushes each message to
        # /internal/pubsub, and /internal/settle has no work left.
        dispatchers = [
            Dispatcher(handlers, contract, store, settings.storage_prefix, failures) for _, handlers, failures in pools
        ]
        if not settings.internal_audience or not settings.pubsub_push_invoker_list:
            log.error("INTERNAL_AUDIENCE and PUBSUB_PUSH_INVOKERS must be set: every push will be refused")
        app.include_router(push.router(dispatchers, settings.internal_audience, settings.pubsub_push_invoker_list))
        app.include_router(settle.idle_router(settings.internal_audience, settings.internal_invoker_list))
        app.state.ready = lambda: True
    else:
        for group, handlers, failures in pools:
            consumers.append(Consumer(group, handlers, settings, contract, store, failures=failures))
        for consumer in consumers:
            await consumer.start(deadline)
        app.state.consumers = consumers
        app.state.ready = lambda: bool(consumers) and all(c.running for c in consumers)
        drain = settle.drain_all(consumers)

        async def run_settle(budget: float) -> dict:
            return await settle.settle_pass(budget, drain)

        app.include_router(settle.router(run_settle, settings.internal_audience, settings.internal_invoker_list))
    try:
        yield
    finally:
        for consumer in consumers:
            await consumer.stop()
        await producer.stop()
        if ai is not None:
            await ai.aclose()


app = FastAPI(title="expendit-api-analytics", lifespan=lifespan, docs_url=None, redoc_url=None, openapi_url=None)
app.include_router(health_router)
