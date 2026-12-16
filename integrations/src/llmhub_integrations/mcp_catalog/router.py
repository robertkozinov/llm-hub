from fastapi import APIRouter, Response

from llmhub_integrations.ports import CatalogPort


def router(catalog: CatalogPort) -> APIRouter:
    r = APIRouter()

    # Handlers are async throughout: a sync one runs in a thread pool, away from the
    # event loop the services start their background tasks on.
    @r.post("/mcp/catalog/refresh", status_code=202)
    async def refresh() -> Response:
        catalog.request_refresh()
        return Response(status_code=202)

    return r
