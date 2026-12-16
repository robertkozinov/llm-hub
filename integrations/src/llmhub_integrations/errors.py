"""Errors in the OpenAI format (api.md section 1): the core passes them to the GUI as is."""

import logging
from typing import Any

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from starlette.exceptions import HTTPException
from starlette.responses import JSONResponse, Response
from starlette.types import ASGIApp, Message, Receive, Scope, Send

log = logging.getLogger(__name__)


class ApiError(Exception):
    def __init__(
        self,
        status: int,
        message: str | None = None,
        *,
        code: str,
        type: str | None = None,
        param: str | None = None,
    ) -> None:
        # The core takes an error without a message for a broken answer (502
        # integrations_error), so there always is one.
        self.message = message or code.replace("_", " ")
        super().__init__(self.message)
        self.status = status
        self.code = code
        self.type = type or _type_of(status)
        self.param = param

    def response(self) -> JSONResponse:
        error = {"message": self.message, "type": self.type, "code": self.code}
        if self.param is not None:
            error["param"] = self.param
        return JSONResponse({"error": error}, self.status)


def _type_of(status: int) -> str:
    if status == 429:
        return "rate_limit_error"
    if status >= 500:
        return "api_error"
    return "invalid_request_error"


def install_error_handlers(app: FastAPI) -> None:
    app.add_exception_handler(ApiError, _api_error)
    app.add_exception_handler(RequestValidationError, _validation_error)
    app.add_exception_handler(HTTPException, _http_error)
    app.add_middleware(_CatchUnhandled)


async def _api_error(_: Request, exc: Exception) -> Response:
    assert isinstance(exc, ApiError)
    return exc.response()


# Only the field name and pydantic's message go out, never the input: a wrong env
# value is a secret all the same.
async def _validation_error(_: Request, exc: Exception) -> Response:
    assert isinstance(exc, RequestValidationError)
    errors: list[dict[str, Any]] = list(exc.errors())
    for err in errors:
        where, *field = err["loc"]
        if where != "body":
            continue
        if err["type"] == "extra_forbidden":
            return _invalid_json(f"unknown field {'.'.join(map(str, field))}")
        if not field or err["type"] == "json_invalid":
            return _invalid_json(f"invalid JSON body: {err['msg']}")
    err = errors[0]
    param = str(err["loc"][1])
    return ApiError(
        400, f"invalid {param}: {err['msg']}", code="invalid_parameter", param=param
    ).response()


def _invalid_json(message: str) -> Response:
    return ApiError(400, message, code="invalid_json").response()


# Starlette raises it for an unknown path or method, FastAPI with 400 for a body it
# cannot parse. Service code raises ApiError; anything else keeps its own status.
async def _http_error(_: Request, exc: Exception) -> Response:
    assert isinstance(exc, HTTPException)
    if exc.status_code in (404, 405):
        return ApiError(404, "unknown URL", code="unknown_url").response()
    if exc.status_code == 400:
        return _invalid_json(f"invalid request body: {exc.detail}")
    return ApiError(exc.status_code, str(exc.detail), code="http_error").response()


class _CatchUnhandled:
    """500 internal_error in the OpenAI format; the details go to the log only.

    Starlette's own handler for Exception would answer and then re-raise, which in
    tests over ASGITransport fails the request instead of returning the 500.
    """

    def __init__(self, app: ASGIApp) -> None:
        self.app = app

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] != "http":
            await self.app(scope, receive, send)
            return
        started = False

        async def send_tracked(message: Message) -> None:
            nonlocal started
            started = started or message["type"] == "http.response.start"
            await send(message)

        try:
            await self.app(scope, receive, send_tracked)
        except Exception:
            # The request body is not logged: it holds MCP env and the user's data.
            log.exception("unhandled error in %s %s", scope["method"], scope["path"])
            if started:
                raise
            response = ApiError(500, "internal error, see the service log", code="internal_error")
            await response.response()(scope, receive, send)
