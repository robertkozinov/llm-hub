/// <reference types="vitest/config" />
import { writeFileSync } from "node:fs";
import react from "@vitejs/plugin-react";
import { defineConfig, type Connect, type Plugin } from "vite";

// `npm run dev` talks to a running `llm-hub --web` (127.0.0.1:4001), which forwards to serve.
// `npm run dev:mock` (mode "mock") answers from MSW in the browser instead.
const goSide = "http://127.0.0.1:4001";

const port = Number(process.env.WAILS_VITE_PORT) || 4002;
const self = `http://127.0.0.1:${port}`;

/**
 * The dev proxy carries the web mode's session, so it must not serve other pages: any page on
 * any local port could otherwise reach /api through it (and run MCP commands). Requests to
 * /api and /app pass only from this page's own origin; then they are dressed as the web mode's
 * page: its session cookie and Origin. The session comes from the one-time link that
 * `llm-hub --web` prints, given in LLMHUB_WEB_LINK and redeemed on the first request.
 */
function devProxyGuard(): Plugin {
  let session: Promise<string> | undefined;
  const redeem = async () => {
    const link = process.env.LLMHUB_WEB_LINK;
    if (!link) throw new Error("set LLMHUB_WEB_LINK to the link printed by `llm-hub --web`");
    const res = await fetch(link, { redirect: "manual" });
    const cookie = res.headers.getSetCookie().find((c) => c.startsWith("llmhub_session="));
    if (!cookie) throw new Error(`the link gave no session (${res.status}): print a new one`);
    return cookie.split(";")[0] as string;
  };
  const guard: Connect.NextHandleFunction = (req, res, next) => {
    const path = req.url ?? "";
    if (!/^\/(api|app)(\/|\?|$)/.test(path)) return next();
    const origin = req.headers.origin;
    const sameOrigin = origin ? origin === self : req.headers["sec-fetch-site"] === "same-origin";
    if (!sameOrigin) {
      res.statusCode = 403;
      res.setHeader("Content-Type", "application/json");
      res.end(
        JSON.stringify({
          error: {
            message: "cross-origin request",
            type: "invalid_request_error",
            code: "forbidden",
          },
        }),
      );
      return;
    }
    session ??= redeem();
    session.then(
      (cookie) => {
        req.headers.cookie = cookie;
        req.headers.origin = goSide;
        next();
      },
      (err: Error) => {
        session = undefined;
        res.statusCode = 502;
        res.end(err.message);
      },
    );
  };
  return {
    name: "dev-proxy-guard",
    apply: "serve",
    configureServer(server) {
      // Added here, not in a returned hook, so it runs before Vite's own proxy.
      server.middlewares.use(guard);
    },
  };
}

// The Go side embeds frontend/dist, so the folder must exist in a fresh clone for `go test`;
// the build empties it, this puts the tracked placeholder back.
const keepDist: Plugin = {
  name: "keep-dist",
  closeBundle() {
    writeFileSync("dist/.gitkeep", "");
  },
};

export default defineConfig(({ mode }) => ({
  plugins: [react(), keepDist, ...(mode === "mock" ? [] : [devProxyGuard()])],
  // The mock service worker is served only in mock mode and never ships.
  publicDir: mode === "mock" ? "mock-public" : false,
  server: {
    host: "127.0.0.1",
    port,
    strictPort: true,
    // Vite would answer CORS for any local origin, preflight included, before the guard.
    cors: false,
    proxy:
      mode === "mock"
        ? undefined
        : {
            "/api": { target: goSide, changeOrigin: true },
            "/app": { target: goSide, changeOrigin: true },
          },
  },
  build: { outDir: "dist", emptyOutDir: true },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["src/test/setup.ts"],
  },
}));
