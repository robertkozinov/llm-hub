from collections.abc import Callable

import anyio


# The fakes record what happened and signal nothing, so a test polls what they recorded.
async def wait_for(condition: Callable[[], object], timeout_s: float = 10) -> None:
    with anyio.fail_after(timeout_s):
        while not condition():  # noqa: ASYNC110
            await anyio.sleep(0.005)
