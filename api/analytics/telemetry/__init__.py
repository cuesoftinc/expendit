"""Structured JSON logs to stdout (Cloud Run) — engineering.md §5.

The never-log list applies: no transaction descriptions or amounts, no
statement text, no AI prompts with user data. Log ids and counts only.
"""

import json
import logging
import os
import sys
from datetime import UTC, datetime

# uvicorn adds color_message, an ANSI-coloured copy of the message.
_RESERVED = set(logging.LogRecord("", 0, "", 0, "", None, None).__dict__) | {"message", "asctime", "color_message"}


class JSONFormatter(logging.Formatter):
    def format(self, record: logging.LogRecord) -> str:
        entry = {
            "time": datetime.fromtimestamp(record.created, UTC).isoformat(),
            "severity": record.levelname,
            "logger": record.name,
            "message": record.getMessage(),
        }
        entry.update({k: v for k, v in record.__dict__.items() if k not in _RESERVED})
        version = os.environ.get("DD_VERSION", "").strip()
        if version:
            entry["dd.version"] = version
        if record.exc_info:
            entry["exception"] = self.formatException(record.exc_info)
        return json.dumps(entry, default=str)


def configure(level: str) -> None:
    handler = logging.StreamHandler(sys.stdout)
    handler.setFormatter(JSONFormatter())
    logging.basicConfig(level=level, handlers=[handler], force=True)
