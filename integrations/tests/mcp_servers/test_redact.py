import json
from urllib.parse import quote, quote_plus

import pytest

from llmhub_integrations.mcp_servers.redact import Redactor

PEM = "\n".join(
    [
        "-----BEGIN PRIVATE KEY-----",
        "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC",
        "BKcwggSjAgEAAoIBAQC7",
        "-----END PRIVATE KEY-----",
    ]
)
JSON_SECRET = '{"client_secret": "päss wörd/ключ+1"}'


def pieces(secret: str) -> list[str]:
    """Parts of the secret that would give it away: its lines and its long words."""
    return [line for line in secret.replace("\r", "").split("\n") if len(line) >= 4]


@pytest.mark.parametrize(
    ("secret", "text"),
    [
        ("s3cr3t-value", "TOKEN=s3cr3t-value"),
        (PEM, f"KEY={PEM}"),
        # A server logging one line of a key at a time.
        (PEM, PEM.splitlines()[1]),
        (PEM.replace("\n", "\r\n"), PEM.replace("\n", "\r\n").splitlines()[2]),
        (PEM, "error: " + json.dumps(PEM)),
        (JSON_SECRET, "config " + json.dumps(JSON_SECRET)),
        (JSON_SECRET, "config " + json.dumps(JSON_SECRET, ensure_ascii=False)),
        (JSON_SECRET, "GET /?k=" + quote(JSON_SECRET, safe="")),
        (JSON_SECRET, "GET /?k=" + quote_plus(JSON_SECRET)),
    ],
    ids=[
        "plain",
        "pem",
        "pem-line",
        "pem-crlf-line",
        "json-escaped-pem",
        "json-ascii",
        "json-unicode",
        "url-quoted",
        "url-quoted-plus",
    ],
)
def test_masks_secret_in_any_form(secret: str, text: str) -> None:
    masked = Redactor([secret])(text)

    assert "***" in masked
    for form in (secret, *pieces(secret), json.dumps(secret)[1:-1], quote(secret, safe="")):
        assert form not in masked


def test_leaves_short_values_and_other_text() -> None:
    redact = Redactor(["1", "dev", "s3cr3t-value"])

    assert redact("dev mode 1, key s3cr3t-value") == "dev mode 1, key ***"
