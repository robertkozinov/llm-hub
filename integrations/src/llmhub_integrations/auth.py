import hmac

from starlette.datastructures import Headers
from starlette.types import ASGIApp, Receive, Scope, Send

from llmhub_integrations.errors import ApiError


class RequireToken:
    """401 invalid_api_key without the service password of this `serve` run.

    A middleware rather than a route dependency: it runs before routing and body
    parsing, so an unknown path or a broken body without the password is a 401 too.
    """

    def __init__(self, app: ASGIApp, token: str) -> None:
        self.app = app
        self._expected = f"Bearer {token}".encode()

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] == "http":
            sent = Headers(scope=scope).get("authorization", "").encode()
            if not hmac.compare_digest(sent, self._expected):
                error = ApiError(401, "invalid service password", code="invalid_api_key")
                await error.response()(scope, receive, send)
                return
        await self.app(scope, receive, send)
