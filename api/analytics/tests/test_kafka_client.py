import ssl
from pathlib import Path

import pytest
from aiokafka.errors import KafkaConnectionError

from kafka import client
from kafka.client import ssl_context, start_with_retry

# A throwaway self-signed CA (CN=test-ca) used only by this test.
CA = Path(__file__).with_name("test-ca.crt")


def _has_test_ca(context: ssl.SSLContext) -> bool:
    return any(c["subject"] == ((("commonName", "test-ca"),),) for c in context.get_ca_certs())


def test_pem_text_is_loaded_like_the_go_and_node_services():
    # KAFKA_SSL_CA holds the CA certificate's PEM text.
    assert _has_test_ca(ssl_context(CA.read_text()))


def test_a_file_path_still_works_for_native_runs():
    assert _has_test_ca(ssl_context(str(CA)))


def test_empty_uses_system_trust():
    assert isinstance(ssl_context(""), ssl.SSLContext)


@pytest.fixture
def clock(monkeypatch):
    """A fake clock that asyncio.sleep advances, so backoff costs no time."""
    now = [0.0]

    async def sleep(seconds):
        now[0] += seconds

    monkeypatch.setattr(client.time, "monotonic", lambda: now[0])
    monkeypatch.setattr(client.asyncio, "sleep", sleep)
    return now


class SlowStart:
    """Fails with a connection error until `fail_for` fake seconds have passed."""

    def __init__(self, clock, fail_for):
        self.clock, self.fail_for, self.calls = clock, fail_for, 0

    async def __call__(self):
        self.calls += 1
        if self.clock[0] < self.fail_for:
            raise KafkaConnectionError("unable to connect")


async def test_a_slow_first_connection_is_retried_until_it_works(clock):
    start = SlowStart(clock, fail_for=25)
    await start_with_retry("producer", start)
    assert start.calls > 1


async def test_startup_gives_up_once_the_window_has_passed(clock):
    start = SlowStart(clock, fail_for=10_000)
    with pytest.raises(KafkaConnectionError):
        await start_with_retry("producer", start)
    assert client.START_SECONDS - client.START_PAUSE_MAX <= clock[0] <= client.START_SECONDS


async def test_an_error_that_is_not_a_connection_failure_is_not_retried(clock):
    calls = []

    async def start():
        calls.append(1)
        raise ValueError("bad config")

    with pytest.raises(ValueError):
        await start_with_retry("producer", start)
    assert calls == [1]


async def test_clients_sharing_a_deadline_spend_one_window_between_them(clock):
    deadline = clock[0] + 20
    first = SlowStart(clock, fail_for=10_000)
    with pytest.raises(KafkaConnectionError):
        await start_with_retry("producer", first, deadline=deadline)
    spent = clock[0]
    second = SlowStart(clock, fail_for=10_000)
    with pytest.raises(KafkaConnectionError):
        await start_with_retry("consumer", second, deadline=deadline)
    assert clock[0] <= deadline
    assert clock[0] - spent < 20


def test_the_window_outlasts_the_vpc_route_gap():
    assert client.START_SECONDS >= 150
