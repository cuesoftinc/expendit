from dataclasses import dataclass
from datetime import datetime


@dataclass
class RawTransaction:
    date: datetime
    amount: float
    description: str
    type: str  # "income" or "expense"
    source_part: int | None = None  # 1-based statement part the row was read from; None when the source has no parts
