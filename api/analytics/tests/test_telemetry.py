import json
import logging

from telemetry import JSONFormatter


def _line(message: str) -> dict:
    record = logging.LogRecord("analytics", logging.INFO, __file__, 1, message, None, None)
    return json.loads(JSONFormatter().format(record))


def test_lines_carry_the_release_when_dd_version_is_set(monkeypatch):
    monkeypatch.setenv("DD_VERSION", "sha-1a2b3c4")
    assert _line("line")["dd.version"] == "sha-1a2b3c4"


def test_lines_omit_the_release_when_dd_version_is_unset(monkeypatch):
    monkeypatch.delenv("DD_VERSION", raising=False)
    assert "dd.version" not in _line("line")
