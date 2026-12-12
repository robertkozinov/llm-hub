import httpx

from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.settings import Settings


# Task I1 fills this in. start and aclose are no-ops so the service runs meanwhile.
class CatalogService:
    def __init__(self, settings: Settings, http: httpx.AsyncClient, core: CoreClient) -> None:
        self._settings = settings
        self._http = http
        self._core = core

    async def start(self) -> None:
        """Load the registry now and then every catalog_refresh_interval_s, in the background."""

    def request_refresh(self) -> None:
        """Start a load without waiting for it; one already running is not started twice."""
        raise NotImplementedError

    async def aclose(self) -> None:
        pass
