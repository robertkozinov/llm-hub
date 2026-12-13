import asyncio
import contextlib
import logging
import os
import signal
from collections.abc import AsyncIterator, Callable
from contextlib import asynccontextmanager
from dataclasses import dataclass

import anyio
import httpx
from fastapi import FastAPI

from llmhub_integrations.auth import RequireToken
from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.core_watch import watch_core
from llmhub_integrations.errors import install_error_handlers
from llmhub_integrations.local_models.router import router as local_models_router
from llmhub_integrations.local_models.service import LocalModels
from llmhub_integrations.mcp_catalog.router import router as catalog_router
from llmhub_integrations.mcp_catalog.service import CatalogService
from llmhub_integrations.mcp_servers.router import router as mcp_router
from llmhub_integrations.mcp_servers.service import McpManager
from llmhub_integrations.ports import (
    CatalogPort,
    Closable,
    LocalModelsPort,
    McpPort,
    RuntimesPort,
)
from llmhub_integrations.runtimes.service import Runtimes
from llmhub_integrations.settings import Settings

log = logging.getLogger(__name__)


# As if the core sent SIGTERM: uvicorn stops and runs the lifespan shutdown, which stops
# the MCP servers.
def _terminate() -> None:
    os.kill(os.getpid(), signal.SIGTERM)


@dataclass
class Deps:
    settings: Settings
    # Shared by the core client and the services; closed last, on shutdown.
    http: httpx.AsyncClient
    core: CoreClient
    catalog: CatalogPort
    mcp: McpPort
    local_models: LocalModelsPort
    runtimes: RuntimesPort
    # Called once the core is gone (core_watch.py).
    stop: Callable[[], None] = _terminate


def create_app(deps: Deps) -> FastAPI:
    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        await deps.catalog.start()
        s = deps.settings
        # A task, not a task group: the lifespan may be left from another task than the
        # one it was entered in.
        watch = asyncio.create_task(
            watch_core(s.core_url, deps.stop, s.core_watch_interval_s, s.core_watch_misses)
        )
        try:
            yield
        finally:
            watch.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await watch
            await _close(deps)

    app = FastAPI(lifespan=lifespan, openapi_url=None, docs_url=None, redoc_url=None)
    install_error_handlers(app)
    app.add_middleware(RequireToken, token=deps.settings.core_token)

    @app.get("/health")
    async def health() -> dict[str, str]:
        return {"status": "ok"}

    app.include_router(catalog_router(deps.catalog))
    app.include_router(mcp_router(deps.mcp))
    app.include_router(local_models_router(deps.local_models))
    return app


# The core sends SIGKILL 5 s after SIGTERM, and uvicorn takes up to 1 s of that for
# open requests. The services close side by side: stopping MCP servers takes up to
# ~4.5 s for one that ignores EOF and SIGTERM (StopTimings), the final pull statuses up
# to 2 s. So in the worst case the core's SIGKILL comes first. That costs nothing: the
# core sends SIGTERM and SIGKILL to the whole process group, MCP servers included, and
# the usual server exits on EOF at once, leaving the time to the pull statuses.
# Runtimes and the shared client go last: the others may still use them while closing.
async def _close(deps: Deps) -> None:
    async with anyio.create_task_group() as tg:
        for service in (deps.mcp, deps.local_models, deps.catalog):
            tg.start_soon(_close_one, service)
    await _close_one(deps.runtimes)
    await deps.http.aclose()


# One failing close does not keep the others running.
async def _close_one(service: Closable) -> None:
    try:
        await service.aclose()
    except Exception:
        log.exception("closing %s failed", type(service).__name__)


def build_deps(settings: Settings) -> Deps:
    # Calls that take longer (a model pull, an MCP package download) set their own timeout.
    http = httpx.AsyncClient(timeout=30.0)
    core = CoreClient(http, settings.core_url, settings.core_token)
    runtimes = Runtimes(settings, http)
    return Deps(
        settings=settings,
        http=http,
        core=core,
        catalog=CatalogService(settings, http, core),
        mcp=McpManager(settings, core, runtimes),
        local_models=LocalModels(settings, http, core, runtimes),
        runtimes=runtimes,
    )
