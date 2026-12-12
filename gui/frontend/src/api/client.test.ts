import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { server } from "../mocks/server";
import { api, ApiError, apiList } from "./client";

describe("api", () => {
  it("returns the parsed JSON of a successful answer", async () => {
    server.use(http.get("/api/status", () => HttpResponse.json({ pid: 7 })));

    await expect(api<{ pid: number }>("/api/status")).resolves.toEqual({ pid: 7 });
  });

  it("sends json as the body with its content type", async () => {
    let seen: { type: string | null; body: unknown } | undefined;
    server.use(
      http.post("/api/skills", async ({ request }) => {
        seen = { type: request.headers.get("Content-Type"), body: await request.json() };
        return HttpResponse.json({ id: 1 }, { status: 201 });
      }),
    );

    await api("/api/skills", { method: "POST", json: { name: "x", prompt: "y" } });

    expect(seen).toEqual({ type: "application/json", body: { name: "x", prompt: "y" } });
  });

  it.each([
    { name: "GET", init: undefined },
    { name: "POST with JSON", init: { method: "POST", json: {} } },
  ])("marks a $name request as coming from the GUI", async ({ init }) => {
    let header: string | null = null;
    server.use(
      http.all("/api/status", ({ request }) => {
        header = request.headers.get("X-LLMHub-GUI");
        return HttpResponse.json({});
      }),
    );

    await api("/api/status", init);

    expect(header).toBe("1");
  });

  it("resolves to undefined on 204", async () => {
    server.use(http.delete("/api/skills/1", () => new HttpResponse(null, { status: 204 })));

    await expect(api("/api/skills/1", { method: "DELETE" })).resolves.toBeUndefined();
  });

  it.each([
    {
      name: "OpenAI error with code and param",
      status: 400,
      body: {
        error: {
          message: "bad name",
          type: "invalid_request_error",
          code: "invalid_parameter",
          param: "name",
        },
      },
      want: { status: 400, code: "invalid_parameter", param: "name", message: "bad name" },
    },
    {
      name: "OpenAI error without code",
      status: 502,
      body: { error: { message: "upstream said no", type: "api_error" } },
      want: { status: 502, code: undefined, param: undefined, message: "upstream said no" },
    },
    {
      name: "not an OpenAI error",
      status: 500,
      body: "panic: oops",
      want: { status: 500, code: undefined, param: undefined, message: "panic: oops" },
    },
  ])("turns $name into ApiError", async ({ status, body, want }) => {
    server.use(
      http.get("/api/providers", () =>
        typeof body === "string"
          ? new HttpResponse(body, { status })
          : HttpResponse.json(body, { status }),
      ),
    );

    const err = await api("/api/providers").catch((e: unknown) => e);

    expect(err).toBeInstanceOf(ApiError);
    const apiErr = err as ApiError;
    expect({
      status: apiErr.status,
      code: apiErr.code,
      param: apiErr.param,
      message: apiErr.message,
    }).toEqual(want);
  });
});

describe("apiList", () => {
  it("returns the data array of a list", async () => {
    server.use(http.get("/api/skills", () => HttpResponse.json({ data: [{ id: 1 }, { id: 2 }] })));

    await expect(apiList<{ id: number }>("/api/skills")).resolves.toEqual([{ id: 1 }, { id: 2 }]);
  });
});
