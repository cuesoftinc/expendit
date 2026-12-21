"""POST /internal/pubsub: auth, the ack/nack answer and the app wired for BUS_DRIVER=pubsub."""

import asyncio
import base64
import copy
import json
from types import SimpleNamespace

import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

import app.main as main
from app import push
from kafka import envelope, topics
from kafka.dispatch import Dispatcher, Outcome
from tests.conftest import example

INVOKER = "expendit-pubsub-push@p.iam.gserviceaccount.com"
COMMON = "common@p.iam.gserviceaccount.com"
AUDIENCE = "https://analytics-extract.example/"
PREFIX = "expendit/test"
AUTH = {"Authorization": "Bearer good"}


def good(token, audience):
    if token != "good":
        raise ValueError("bad token")
    return {"email_verified": True, "email": INVOKER}


async def message(contract, store, event=topics.IMPORT_READY, **overrides) -> dict:
    data = copy.deepcopy(example("import.ready")["data"]) | overrides
    return await envelope.wrap(event, data, contract, store, PREFIX, request_id="req-1")


def push_body(value, **fields) -> dict:
    raw = value if isinstance(value, bytes) else json.dumps(value).encode()
    inner = {"data": base64.b64encode(raw).decode(), "attributes": {"type": "x"}, "messageId": "m-1", "publishTime": "2026-12-21T00:00:00Z"}
    return {"message": inner | fields, "subscription": "projects/p/subscriptions/expendit-extract", "deliveryAttempt": 1}


class Recorder:
    """An extract pool whose handler and failure sender are recorded."""

    def __init__(self, contract, store, fail=None):
        self.handled: list[dict] = []
        self.failed: list[dict] = []
        self.fail = fail

        async def on_ready(data):
            if self.fail is not None:
                raise self.fail
            self.handled.append(data)

        async def on_failed(data):
            self.failed.append(data)

        self.dispatcher = Dispatcher({topics.IMPORT_READY: on_ready}, contract, store, PREFIX, {topics.IMPORT_READY: on_failed}, backoff=())

    def client(self, audience=AUDIENCE, invokers=(INVOKER,), verify=good) -> TestClient:
        app = FastAPI()
        app.include_router(push.router([self.dispatcher], audience, list(invokers), verify))
        return TestClient(app)


@pytest.fixture
def pool(contract, store):
    return Recorder(contract, store)


async def test_a_handled_message_is_acknowledged(pool, contract, store):
    value = await message(contract, store)
    response = pool.client().post("/internal/pubsub", json=push_body(value), headers=AUTH)
    assert response.status_code == 204
    assert len(pool.handled) == 1 and pool.handled[0]["job_id"] == example("import.ready")["data"]["job_id"]
    assert pool.failed == []


async def test_a_message_that_keeps_failing_is_recorded_and_acknowledged(contract, store):
    pool = Recorder(contract, store, fail=RuntimeError("parser exploded"))
    response = pool.client().post("/internal/pubsub", json=push_body(await message(contract, store)), headers=AUTH)
    assert response.status_code == 204
    assert [d["job_id"] for d in pool.failed] == [example("import.ready")["data"]["job_id"]]


async def test_an_invalid_envelope_is_acknowledged_and_dropped(pool, contract, store):
    value = await message(contract, store) | {"version": "2.0"}
    response = pool.client().post("/internal/pubsub", json=push_body(value), headers=AUTH)
    assert response.status_code == 204
    assert pool.handled == [] and pool.failed == []


async def test_a_payload_that_is_gone_is_acknowledged_and_dropped(pool, contract, store):
    value = await message(contract, store)
    store.objects.clear()
    assert pool.client().post("/internal/pubsub", json=push_body(value), headers=AUTH).status_code == 204
    assert pool.handled == [] and pool.failed == []


async def test_events_that_are_not_this_pools_are_acknowledged_and_skipped(pool, contract, store):
    other_product = {"type": "someone.else.event", "version": "1.0", "id": "1"}
    other_pool = {"type": topics.COMPUTE_REQUESTED, "version": "1.0", "id": "2"}
    for value in (other_product, other_pool):
        assert pool.client().post("/internal/pubsub", json=push_body(value), headers=AUTH).status_code == 204
    assert pool.handled == [] and pool.failed == []


@pytest.mark.parametrize(
    "body",
    [
        b"not json",
        b"[]",
        json.dumps({"subscription": "s"}).encode(),
        json.dumps({"message": {"attributes": {}}}).encode(),
        json.dumps({"message": {"data": "!!not base64!!"}}).encode(),
        json.dumps({"message": {"data": base64.b64encode(b"not json").decode()}}).encode(),
        json.dumps({"message": {"data": base64.b64encode(b"[1]").decode()}}).encode(),
    ],
)
async def test_a_push_body_redelivery_cannot_fix_is_acknowledged(pool, body):
    response = pool.client().post("/internal/pubsub", content=body, headers=AUTH | {"Content-Type": "application/json"})
    assert response.status_code == 204
    assert pool.handled == [] and pool.failed == []


async def test_cancelled_work_is_not_acknowledged(contract, store):
    pool = Recorder(contract, store, fail=asyncio.CancelledError())
    response = pool.client().post("/internal/pubsub", json=push_body(await message(contract, store)), headers=AUTH)
    assert response.status_code == 503
    assert pool.failed == []  # no failed result: the message comes again


async def test_the_failed_result_sender_failing_still_acknowledges_like_kafka_commits(contract, store):
    async def boom(data):
        raise RuntimeError("bus away")

    async def never(data):
        raise RuntimeError("parser exploded")

    dispatcher = Dispatcher({topics.IMPORT_READY: never}, contract, store, PREFIX, {topics.IMPORT_READY: boom}, backoff=())
    value = await message(contract, store)
    assert await dispatcher.process(topics.TOPIC_REQUESTS, value, {}) is Outcome.FAILED


async def test_the_handler_is_retried_with_backoff_before_the_failed_result(contract, store, monkeypatch):
    sleeps = []

    async def sleep(seconds):
        sleeps.append(seconds)

    monkeypatch.setattr("kafka.dispatch.asyncio.sleep", sleep)
    calls = []

    async def flaky(data):
        calls.append(1)
        if len(calls) < 3:
            raise RuntimeError("busy")

    dispatcher = Dispatcher({topics.IMPORT_READY: flaky}, contract, store, PREFIX)
    assert await dispatcher.process(topics.TOPIC_REQUESTS, await message(contract, store), {}) is Outcome.HANDLED
    assert len(calls) == 3 and sleeps == [1.0, 4.0]


async def test_the_request_id_is_in_scope_while_the_handler_runs(contract, store):
    seen = []

    async def handler(data):
        seen.append(envelope.REQUEST_ID.get())

    dispatcher = Dispatcher({topics.IMPORT_READY: handler}, contract, store, PREFIX)
    await dispatcher.process(topics.TOPIC_REQUESTS, await message(contract, store), {})
    assert seen == ["req-1"] and envelope.REQUEST_ID.get() is None


# ── who may call ────────────────────────────────────────────────────────


async def test_a_call_without_a_valid_token_is_401(pool, contract, store):
    body = push_body(await message(contract, store))
    client = pool.client()
    assert client.post("/internal/pubsub", json=body).status_code == 401
    assert client.post("/internal/pubsub", json=body, headers={"Authorization": "Basic good"}).status_code == 401
    assert client.post("/internal/pubsub", json=body, headers={"Authorization": "Bearer forged"}).status_code == 401
    assert pool.handled == []


async def test_a_token_from_another_account_is_403(pool, contract, store):
    def stranger(token, audience):
        return {"email_verified": True, "email": "someone@else.iam.gserviceaccount.com"}

    def unverified(token, audience):
        return {"email_verified": False, "email": INVOKER}

    def verified_as_text(token, audience):
        return {"email_verified": "false", "email": INVOKER}

    body = push_body(await message(contract, store))
    for verify in (stranger, unverified, verified_as_text):
        assert pool.client(verify=verify).post("/internal/pubsub", json=body, headers=AUTH).status_code == 403
    assert pool.handled == []


async def test_the_token_is_verified_against_the_services_own_url(pool, contract, store):
    audiences = []

    def verify(token, audience):
        audiences.append(audience)
        return good(token, audience)

    pool.client(verify=verify).post("/internal/pubsub", json=push_body(await message(contract, store)), headers=AUTH)
    assert audiences == ["https://analytics-extract.example"]


@pytest.mark.parametrize("audience,invokers", [("", [INVOKER]), (AUDIENCE, []), ("", [])])
async def test_push_is_refused_when_auth_is_not_configured(pool, contract, store, audience, invokers):
    response = pool.client(audience=audience, invokers=invokers).post("/internal/pubsub", json=push_body(await message(contract, store)), headers=AUTH)
    assert response.status_code == 503


# ── the app on BUS_DRIVER=pubsub ────────────────────────────────────────


class FakePublisher:
    started = stopped = False

    def __init__(self, settings, contract, store):
        self.sent = []

    async def start(self, deadline=None):
        FakePublisher.started = True

    async def stop(self):
        FakePublisher.stopped = True

    async def send(self, event, key, data):
        self.sent.append((event, key))


def pubsub_settings(pool_name: str, contract_dir) -> SimpleNamespace:
    return SimpleNamespace(
        bus_driver="pubsub", log_level="INFO", contract_dir=str(contract_dir), storage_prefix=PREFIX, analytics_pool=pool_name,
        runs_extract=pool_name in ("extract", "all"), runs_compute=pool_name in ("compute", "all"), internal_audience=AUDIENCE,
        internal_invoker_list=[COMMON], pubsub_push_invoker_list=[INVOKER], google_cloud_project="",
        groq_api_key="", gemini_api_key="",
    )  # fmt: skip


@pytest.fixture
def pubsub_app(monkeypatch, store):
    from tests.conftest import CONTRACT_DIR

    def no_kafka(*args, **kwargs):
        raise AssertionError("a Kafka client was built on BUS_DRIVER=pubsub")

    monkeypatch.setattr(main, "Producer", no_kafka)
    monkeypatch.setattr(main, "Consumer", no_kafka)
    monkeypatch.setattr("kafka.pubsub.PubSubProducer", FakePublisher)
    monkeypatch.setattr(main, "from_settings", lambda settings: store)
    # The real verifier, with Google's check of the signature replaced.
    def verify(token, request, audience):
        if token == "common":
            return {"email_verified": True, "email": COMMON}
        return good(token, audience)

    monkeypatch.setattr("google.oauth2.id_token.verify_oauth2_token", verify)
    FakePublisher.started = FakePublisher.stopped = False

    def build(pool_name: str) -> FastAPI:
        monkeypatch.setattr(main, "get_settings", lambda: pubsub_settings(pool_name, CONTRACT_DIR))
        app = FastAPI(lifespan=main.lifespan)
        app.include_router(main.health_router)
        return app

    return build


def test_pubsub_runs_no_consumer_and_is_ready_once_the_publisher_is_up(pubsub_app):
    with TestClient(pubsub_app("extract")) as client:
        assert FakePublisher.started
        assert client.get("/ready").status_code == 200
        assert not getattr(client.app.state, "consumers", [])
    assert FakePublisher.stopped


def test_pubsub_settle_has_nothing_to_drain(pubsub_app):
    with TestClient(pubsub_app("extract")) as client:
        assert client.post("/internal/settle").status_code == 401
        assert client.post("/internal/settle", headers=AUTH).status_code == 401  # the push account is not settle's caller
        assert client.post("/internal/settle", headers={"Authorization": "Bearer common"}).status_code == 204


def test_the_compute_pool_on_pubsub_does_not_handle_the_heartbeat(pubsub_app, monkeypatch):
    seen = {}
    real = main.Dispatcher

    def spy(handlers, *args, **kwargs):
        seen.update(handlers)
        return real(handlers, *args, **kwargs)

    monkeypatch.setattr(main, "Dispatcher", spy)
    with TestClient(pubsub_app("compute")) as client:
        assert client.post("/internal/pubsub", headers=AUTH, json=push_body({"type": topics.HEARTBEAT})).status_code == 204
    assert set(seen) == {topics.COMPUTE_REQUESTED}


def test_an_extract_pool_push_for_a_compute_event_is_acknowledged_and_skipped(pubsub_app):
    with TestClient(pubsub_app("extract")) as client:
        body = push_body({"type": topics.COMPUTE_REQUESTED, "version": "1.0"})
        assert client.post("/internal/pubsub", headers=AUTH, json=body).status_code == 204
