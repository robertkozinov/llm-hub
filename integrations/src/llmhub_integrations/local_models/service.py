import asyncio
import logging

import anyio
import httpx

from llmhub_integrations.core_client import CoreClient, CoreError
from llmhub_integrations.errors import ApiError
from llmhub_integrations.local_models import hf_search
from llmhub_integrations.local_models.puller import Pull
from llmhub_integrations.models import PullRequest, SearchHit
from llmhub_integrations.ports import RuntimesPort
from llmhub_integrations.settings import Settings

log = logging.getLogger(__name__)

# aclose waits this long for cancelled pulls and then for the reports of them: 2 s in
# all, side by side with the MCP servers' shutdown, inside the core's 5 s before SIGKILL.
_CLOSE_WAIT_S = 1.0
_CLOSE_REPORT_TIMEOUT_S = 1.0
# Under the core's 30 s for the call; the same for a delete that has to start Ollama.
_SEARCH_SIZES_TIMEOUT_S = 8.0
_DELETE_PORT_WAIT_S = 20.0


class LocalModels:
    def __init__(
        self,
        settings: Settings,
        http: httpx.AsyncClient,
        core: CoreClient,
        runtimes: RuntimesPort,
        *,
        size_timeout_s: float = _SEARCH_SIZES_TIMEOUT_S,
    ) -> None:
        self._settings = settings
        self._http = http
        self._core = core
        self._runtimes = runtimes
        self._size_timeout_s = size_timeout_s
        self._pulls: dict[str, tuple[Pull, asyncio.Task[None]]] = {}

    async def search(self, query: str) -> list[SearchHit]:
        return await hf_search.search(
            self._http, self._settings.hf_endpoint, query, size_timeout_s=self._size_timeout_s
        )

    def start_pull(self, req: PullRequest) -> None:
        """Start the pull without waiting; progress goes to the core's status route."""
        name = req.ollama_name
        # Ollama shares one download between calls, so a second reporter adds nothing.
        if name in self._pulls:
            return
        pull = Pull(
            req,
            http=self._http,
            core=self._core,
            runtimes=self._runtimes,
            min_interval_s=self._settings.status_min_interval_s,
        )
        task = asyncio.create_task(pull.run(), name=f"pull {name}")
        self._pulls[name] = (pull, task)
        task.add_done_callback(lambda done: self._forget(name, done))

    def _forget(self, name: str, task: asyncio.Task[None]) -> None:
        if name in self._pulls and self._pulls[name][1] is task:
            del self._pulls[name]
        if not task.cancelled() and (e := task.exception()) is not None:
            log.error("pull of %s failed", name, exc_info=e)

    async def delete(self, ollama_name: str) -> None:
        """Cancel its pull if one runs; no such model is ApiError 404 local_model_not_found."""
        running = self._pulls.pop(ollama_name, None)
        if running is not None:
            # Closing the stream stops the download in Ollama; no status follows,
            # as the core is deleting the row.
            running[1].cancel()
            await asyncio.wait([running[1]])
        # A delete does not install Ollama: without it there is no model to delete.
        url = await self._runtimes.find_ollama(port_wait_s=_DELETE_PORT_WAIT_S)
        if url is None:
            raise ApiError(404, "Ollama is not installed", code="local_model_not_found")
        try:
            response = await self._http.request(
                "DELETE", f"{url}/api/delete", json={"model": ollama_name}
            )
        except httpx.HTTPError as e:
            raise ApiError(
                502, f"Ollama did not answer: {type(e).__name__}", code="ollama_error"
            ) from e
        if response.status_code == 404:
            raise ApiError(404, f"no model {ollama_name} in Ollama", code="local_model_not_found")
        if not response.is_success:
            raise ApiError(
                502,
                f"Ollama failed to delete {ollama_name}: HTTP {response.status_code}",
                code="ollama_error",
            )

    async def aclose(self) -> None:
        pulls = list(self._pulls.values())
        self._pulls.clear()
        if not pulls:
            return
        for _, task in pulls:
            task.cancel()
        await asyncio.wait([task for _, task in pulls], timeout=_CLOSE_WAIT_S)
        # Otherwise the core shows these models as downloading for good: it only asks
        # for a pull again after an error. Best effort, a known limitation: when `serve`
        # stops, the core may have closed its HTTP server before this report comes, and
        # the model stays "downloading" until the user deletes it or pulls it again.
        with anyio.move_on_after(_CLOSE_REPORT_TIMEOUT_S):
            for pull, _ in pulls:
                status = pull.status("error", error="the integrations service stopped")
                try:
                    await self._core.post_model_status(status)
                except CoreError as e:
                    log.warning("cannot report the stopped pull of %s: %s", pull.req.ollama_name, e)
