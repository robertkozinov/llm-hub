from collections.abc import Callable, Coroutine
from typing import Any

import httpx

MockHandler = (
    Callable[[httpx.Request], httpx.Response]
    | Callable[[httpx.Request], Coroutine[Any, Any, httpx.Response]]
)
MockHttpFactory = Callable[[MockHandler], httpx.AsyncClient]
