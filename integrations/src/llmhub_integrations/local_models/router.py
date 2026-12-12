from fastapi import APIRouter, Response

from llmhub_integrations.models import PullRequest, SearchHit
from llmhub_integrations.ports import LocalModelsPort


def router(local_models: LocalModelsPort) -> APIRouter:
    r = APIRouter()

    @r.get("/local/search")
    async def search(query: str) -> dict[str, list[SearchHit]]:
        return {"data": await local_models.search(query)}

    @r.post("/local/models/pull", status_code=202)
    async def pull(req: PullRequest) -> Response:
        local_models.start_pull(req)
        return Response(status_code=202)

    # The core sends the name as one segment with "/" escaped; the path the router
    # matches is already unescaped, so the parameter has to take slashes.
    @r.delete("/local/models/{ollama_name:path}", status_code=204)
    async def delete(ollama_name: str) -> Response:
        await local_models.delete(ollama_name)
        return Response(status_code=204)

    return r
