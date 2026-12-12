"""One model download through Ollama's /api/pull, reported to the core as it goes."""

import json
import logging
import time
from typing import Any, Literal

import anyio
import httpx

from llmhub_integrations.core_client import CoreClient, CoreError
from llmhub_integrations.errors import ApiError
from llmhub_integrations.models import ModelStatus, PullRequest
from llmhub_integrations.runtimes.service import OllamaRuntime

log = logging.getLogger(__name__)

# The shared client's 30 s read timeout is too short: Ollama sends nothing while it
# verifies the digest of a blob of many GB.
PULL_TIMEOUT = httpx.Timeout(30.0, read=600.0)
# The final status is the one the core cannot do without; a progress one is not retried.
FINAL_ATTEMPTS = 3
FINAL_RETRY_DELAY_S = 0.5


class _ModelForgottenError(Exception):
    """The core has no such model any more: the user deleted it during the pull."""


class _Progress:
    """Bytes over all layers; never goes back when a new layer shows up."""

    def __init__(self) -> None:
        self._total: dict[str, int] = {}
        self._completed: dict[str, int] = {}
        self.fraction = 0.0

    def update(self, event: dict[str, Any]) -> bool:
        digest, total = event.get("digest"), event.get("total")
        if not isinstance(digest, str) or not isinstance(total, int) or total <= 0:
            return False
        self._total[digest] = total
        completed = event.get("completed")
        self._completed[digest] = completed if isinstance(completed, int) else 0
        done = sum(self._completed.values()) / sum(self._total.values())
        self.fraction = max(self.fraction, min(done, 1.0))
        return True

    @property
    def size_bytes(self) -> int | None:
        return sum(self._total.values()) or None


class Pull:
    def __init__(
        self,
        req: PullRequest,
        *,
        http: httpx.AsyncClient,
        core: CoreClient,
        runtimes: OllamaRuntime,
        min_interval_s: float,
    ) -> None:
        self.req = req
        self._http = http
        self._core = core
        self._runtimes = runtimes
        self._min_interval_s = min_interval_s
        self._progress = _Progress()
        self._last_report: float | None = None

    async def run(self) -> None:
        try:
            try:
                error = await self._pull()
            except _ModelForgottenError:
                raise
            except Exception:
                # The core asks for a pull again only after an error: without a final
                # status the model would stay "downloading" for good.
                log.exception("pull of %s failed", self.req.ollama_name)
                error = "internal error during the pull, see the integrations service log"
            if error is None:
                await self._report("ready", progress=1.0, attempts=FINAL_ATTEMPTS)
            else:
                await self._report("error", error=error, attempts=FINAL_ATTEMPTS)
        except _ModelForgottenError:
            log.info("pull of %s stopped: the core no longer has the model", self.req.ollama_name)

    def status(
        self,
        status: Literal["downloading", "ready", "error"],
        *,
        progress: float | None = None,
        error: str | None = None,
    ) -> ModelStatus:
        return ModelStatus(
            hf_repo=self.req.hf_repo,
            quantization=self.req.quantization,
            ollama_name=self.req.ollama_name,
            status=status,
            progress=progress,
            size_bytes=self._progress.size_bytes,
            error=error,
        )

    async def _pull(self) -> str | None:
        """None when Ollama has the model; otherwise the reason it does not."""
        try:
            url = await self._runtimes.ensure_ollama()
            async with self._http.stream(
                "POST",
                f"{url}/api/pull",
                json={"model": self.req.ollama_name, "stream": True},
                timeout=PULL_TIMEOUT,
            ) as response:
                if not response.is_success:
                    await response.aread()
                    return _error_of(response)
                async for line in response.aiter_lines():
                    if not line.strip():
                        continue
                    event = _event(line)
                    if "error" in event:
                        return str(event["error"])
                    if event.get("status") == "success":
                        return None
                    if self._progress.update(event):
                        await self._report_progress()
        except ApiError as e:
            return e.message
        except (httpx.HTTPError, httpx.StreamError) as e:
            return f"Ollama stopped answering: {type(e).__name__}"
        return "the Ollama pull stream ended before the model was ready"

    async def _report_progress(self) -> None:
        now = time.monotonic()
        if self._last_report is not None and now - self._last_report < self._min_interval_s:
            return
        self._last_report = now
        await self._report("downloading", progress=self._progress.fraction)

    async def _report(
        self,
        status: Literal["downloading", "ready", "error"],
        *,
        progress: float | None = None,
        error: str | None = None,
        attempts: int = 1,
    ) -> None:
        """Send a status; a failed progress report is skipped, not worth stopping for."""
        for attempt in range(1, attempts + 1):
            try:
                known = await self._core.post_model_status(
                    self.status(status, progress=progress, error=error)
                )
            except CoreError as e:
                log.warning(
                    "cannot report the pull of %s (attempt %d): %s",
                    self.req.ollama_name,
                    attempt,
                    e,
                )
                if attempt < attempts:
                    await anyio.sleep(FINAL_RETRY_DELAY_S)
                continue
            if not known:
                raise _ModelForgottenError
            return


def _event(line: str) -> dict[str, Any]:
    try:
        event = json.loads(line)
    except ValueError:
        return {"error": "Ollama sent a broken progress line"}
    return event if isinstance(event, dict) else {"error": "Ollama sent a broken progress line"}


def _error_of(response: httpx.Response) -> str:
    try:
        error = response.json()["error"]
    except (ValueError, KeyError, TypeError):
        return f"Ollama answered HTTP {response.status_code}"
    return str(error)
