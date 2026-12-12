import httpx

from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.models import PullRequest, SearchHit
from llmhub_integrations.ports import RuntimesPort
from llmhub_integrations.settings import Settings


# Task I3 fills this in.
class LocalModels:
    def __init__(
        self,
        settings: Settings,
        http: httpx.AsyncClient,
        core: CoreClient,
        runtimes: RuntimesPort,
    ) -> None:
        self._settings = settings
        self._http = http
        self._core = core
        self._runtimes = runtimes

    async def search(self, query: str) -> list[SearchHit]:
        raise NotImplementedError

    def start_pull(self, req: PullRequest) -> None:
        """Start the pull without waiting; progress goes to the core's status route."""
        raise NotImplementedError

    async def delete(self, ollama_name: str) -> None:
        """Cancel its pull if one runs; no such model is ApiError 404 local_model_not_found."""
        raise NotImplementedError

    async def aclose(self) -> None:
        pass
