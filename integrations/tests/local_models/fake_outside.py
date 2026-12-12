import json
from collections.abc import AsyncIterator, Callable
from pathlib import Path
from typing import Any

import anyio
import httpx

from llmhub_integrations.settings import Settings

FIXTURES = Path(__file__).parent.parent / "fixtures"


def fixture_lines(name: str) -> list[str]:
    return (FIXTURES / "ollama" / name).read_text().splitlines()


def progress_line(completed: int, total: int = 10**9) -> str:
    return json.dumps(
        {
            "status": "pulling 2e8040ceae78",
            "digest": "sha256:2e80",
            "total": total,
            "completed": completed,
        }
    )


class _PullStream(httpx.AsyncByteStream):
    """The body of Ollama's /api/pull: NDJSON lines, then more progress if `forever`."""

    def __init__(
        self, lines: list[str], forever: bool, closed: anyio.Event, fail: Exception | None
    ) -> None:
        self._lines = lines
        self._forever = forever
        self._closed = closed
        self._fail = fail

    async def __aiter__(self) -> AsyncIterator[bytes]:
        for line in self._lines:
            yield (line + "\n").encode()
        if self._fail is not None:
            raise self._fail
        completed = 0
        while self._forever:
            completed += 1
            yield (progress_line(completed) + "\n").encode()
            await anyio.sleep(0.005)

    async def aclose(self) -> None:
        self._closed.set()


class FakeOutside:
    """Hugging Face and Ollama as the service's http client sees them.

    Answers come from tests/fixtures (recorded from the real services, or for Ollama
    taken from its API docs); every request is recorded as (method, url, json body).
    """

    def __init__(self, settings: Settings) -> None:
        self._hf = settings.hf_endpoint
        self._ollama = settings.ollama_url
        self.hf_models: Any = json.loads((FIXTURES / "hf" / "models_search.json").read_text())
        self.hf_status = 200
        self.heads: dict[str, Any] = json.loads(
            (FIXTURES / "hf" / "resolve_heads.json").read_text()
        )
        # Set: every file metadata request answers with this status.
        self.head_status: int | None = None
        # Set: file metadata requests never answer, as a stalled CDN would.
        self.head_hangs = False
        self.pull_status = 200
        self.pull_lines = fixture_lines("pull_stream.ndjson")
        # Set: a download that never ends; after the manifest line only progress
        # follows, until the service closes the stream.
        self.pull_forever = False
        # Set: raised by the pull stream after its lines, as a dropped connection.
        self.pull_fails_with: Exception | None = None
        self.pull_closed = anyio.Event()
        self.ollama_models: set[str] = set()
        self.requests: list[tuple[str, str, Any]] = []

    def requests_to(self, method: str, url: str) -> list[Any]:
        return [body for m, u, body in self.requests if m == method and u.split("?")[0] == url]

    async def handle(self, request: httpx.Request) -> httpx.Response:
        body = json.loads(request.content) if request.content else None
        url = str(request.url)
        self.requests.append((request.method, url, body))
        routes: dict[tuple[str, str], Callable[[httpx.Request, Any], httpx.Response]] = {
            ("GET", f"{self._hf}/api/models"): self._search,
            ("POST", f"{self._ollama}/api/pull"): self._pull,
            ("DELETE", f"{self._ollama}/api/delete"): self._delete,
        }
        route = routes.get((request.method, url.split("?")[0]))
        if route is not None:
            return route(request, body)
        if request.method == "HEAD" and url.startswith(self._hf):
            if self.head_hangs:
                await anyio.sleep_forever()
            return self._head(url.removeprefix(self._hf))
        return httpx.Response(404, json={"error": "Not Found"})

    def _search(self, _: httpx.Request, __: Any) -> httpx.Response:
        if self.hf_status != 200:
            return httpx.Response(self.hf_status, json={"error": "Internal Error"})
        return httpx.Response(200, json=self.hf_models)

    def _head(self, path: str) -> httpx.Response:
        if self.head_status is not None:
            return httpx.Response(self.head_status)
        head = self.heads.get(path)
        if head is None:
            return httpx.Response(404, headers={"x-error-code": "EntryNotFound"})
        return httpx.Response(head["status"], headers=head["headers"])

    def _pull(self, _: httpx.Request, __: Any) -> httpx.Response:
        if self.pull_status != 200:
            return httpx.Response(self.pull_status, json=json.loads(self.pull_lines[-1]))
        lines = self.pull_lines[:1] if self.pull_forever else self.pull_lines
        return httpx.Response(
            200,
            headers={"Content-Type": "application/x-ndjson"},
            stream=_PullStream(lines, self.pull_forever, self.pull_closed, self.pull_fails_with),
        )

    def _delete(self, _: httpx.Request, body: Any) -> httpx.Response:
        if body["model"] in self.ollama_models:
            self.ollama_models.remove(body["model"])
            return httpx.Response(200)
        return httpx.Response(
            404, content=(FIXTURES / "ollama" / "delete_not_found.json").read_bytes()
        )
