import json
import re
from collections.abc import Iterable
from urllib.parse import quote, quote_plus

# Shorter values ("1", "true", "dev") are settings rather than secrets, and masking
# them would garble every message they happen to occur in.
MIN_SECRET_LEN = 4
MASK = "***"
_LINE_BREAK = re.compile(r"\r?\n")


def _forms(value: str) -> set[str]:
    """How a value can show up in text: as is, escaped in JSON, quoted in a URL."""
    return {
        value,
        json.dumps(value)[1:-1],
        json.dumps(value, ensure_ascii=False)[1:-1],
        quote(value, safe=""),
        quote_plus(value),
    }


class Redactor:
    """Masks secret values in any text that leaves the service: errors, last_error, logs."""

    def __init__(self, secrets: Iterable[str]) -> None:
        masked: set[str] = set()
        for secret in secrets:
            # A multi-line value (a PEM key, a JSON blob) is printed line by line as often
            # as whole, and a line-based log sees only one line at a time.
            for part in (secret, *_LINE_BREAK.split(secret)):
                masked |= _forms(part)
        # Longest first, so a secret containing another one is masked whole.
        values = sorted((v for v in masked if len(v) >= MIN_SECRET_LEN), key=len, reverse=True)
        self._pattern = re.compile("|".join(map(re.escape, values))) if values else None
        self.longest = len(values[0]) if values else 0

    def __call__(self, text: str) -> str:
        return self._pattern.sub(MASK, text) if self._pattern else text
