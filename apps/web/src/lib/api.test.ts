import assert from "node:assert/strict";
import test from "node:test";
import { api, apiUrl, invalidateApiCache } from "./api.ts";

function abortableFetch(handler: (signal: AbortSignal | null | undefined, call: number) => Promise<Response>) {
  let calls = 0;
  return async (_input: string | URL | Request, init?: RequestInit) => {
    const call = ++calls;
    const signal = init?.signal;
    if (signal?.aborted) {
      throw signal.reason ?? new DOMException("signal is aborted without reason", "AbortError");
    }
    return await new Promise<Response>((resolve, reject) => {
      const onAbort = () => {
        reject(signal?.reason ?? new DOMException("signal is aborted without reason", "AbortError"));
      };
      signal?.addEventListener("abort", onAbort, { once: true });
      handler(signal, call).then(
        (res) => {
          signal?.removeEventListener("abort", onAbort);
          resolve(res);
        },
        (err) => {
          signal?.removeEventListener("abort", onAbort);
          reject(err);
        },
      );
    });
  };
}

test("aborting a GET request with signal does not poison a subsequent caller for the same URL", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  let fetchCount = 0;
  t.mock.method(
    globalThis,
    "fetch",
    abortableFetch(async (_signal, call) => {
      fetchCount = call;
      await new Promise((r) => setTimeout(r, 10));
      return Response.json({ bots: [{ id: "bot-1" }], call });
    }),
  );

  // Simulates React StrictMode mount -> cleanup (abort) -> remount synchronously
  const c1 = new AbortController();
  const req1 = api<{ bots: Array<{ id: string }>; call: number }>("/api/zakurabot/bots?spaceId=sp1", {
    cacheTtlMs: false,
    signal: c1.signal,
  });
  c1.abort();

  const c2 = new AbortController();
  const req2 = api<{ bots: Array<{ id: string }>; call: number }>("/api/zakurabot/bots?spaceId=sp1", {
    cacheTtlMs: false,
    signal: c2.signal,
  });

  await assert.rejects(req1);
  const res2 = await req2;
  assert.deepEqual(res2, { bots: [{ id: "bot-1" }], call: 2 });
  assert.equal(fetchCount, 2);
});

test("aborting a GET request with signal does not abort an unrelated concurrent caller", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  t.mock.method(
    globalThis,
    "fetch",
    abortableFetch(async (_signal, call) => {
      await new Promise((r) => setTimeout(r, 15));
      return Response.json({ ok: true, call });
    }),
  );

  const c1 = new AbortController();
  const req1 = api<{ ok: boolean; call: number }>("/api/zakurabot/bots?spaceId=sp2", {
    cacheTtlMs: false,
    signal: c1.signal,
  });
  const req2 = api<{ ok: boolean; call: number }>("/api/zakurabot/bots?spaceId=sp2", {
    cacheTtlMs: false,
  });

  c1.abort();

  await assert.rejects(req1);
  const res2 = await req2;
  assert.equal(res2.ok, true);
});

test("GET requests without signal still deduplicate in-flight requests", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  let calls = 0;
  t.mock.method(globalThis, "fetch", async () => {
    calls++;
    await new Promise((r) => setTimeout(r, 10));
    return Response.json({ value: 42 });
  });

  const [a, b] = await Promise.all([
    api<{ value: number }>("/api/test/dedupe", { cacheTtlMs: false }),
    api<{ value: number }>("/api/test/dedupe", { cacheTtlMs: false }),
  ]);

  assert.equal(calls, 1);
  assert.deepEqual(a, { value: 42 });
  assert.deepEqual(b, { value: 42 });
});

test("api resolves split-domain runtime apiBaseUrl and sends credentials include", async (t) => {
  invalidateApiCache();
  const g = globalThis as unknown as { window?: { __ZAKURA_CONFIG__?: { apiBaseUrl?: string } } };
  const prevWindow = g.window;
  g.window = { __ZAKURA_CONFIG__: { apiBaseUrl: "https://api.moonrend.com/" } };
  t.after(() => {
    invalidateApiCache();
    if (prevWindow === undefined) delete g.window;
    else g.window = prevWindow;
  });

  assert.equal(apiUrl("/api/me"), "https://api.moonrend.com/api/me");

  let seenUrl = "";
  let seenCredentials: RequestCredentials | undefined;
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    seenUrl = String(input);
    seenCredentials = init?.credentials;
    return Response.json({ ok: true });
  });

  await api("/api/mcp/upstream-oauth/start", { method: "POST", json: { instanceId: "i1" } });
  assert.equal(seenUrl, "https://api.moonrend.com/api/mcp/upstream-oauth/start");
  assert.equal(seenCredentials, "include");
});

test("a timed out request releases in-flight deduplication and never replays a POST", async (t) => {
  let calls = 0;
  const deadline = new AbortController();
  t.mock.method(AbortSignal, "timeout", () => deadline.signal);
  t.mock.method(globalThis, "fetch", abortableFetch(async (_, call) => {
    calls++;
    if (call <= 2) return new Promise<Response>(() => {});
    return Response.json({ ok: true });
  }));
  const url = "/api/test/session-timeout";
  const first = api(url, { timeoutMs: 50 });
  const post = api(url, { method: "POST", timeoutMs: 50, json: {} });
  deadline.abort(new DOMException("deadline", "TimeoutError"));
  await assert.rejects(first, { name: "TimeoutError" });
  await assert.rejects(post, { name: "TimeoutError" });
  assert.equal(calls, 2);
  t.mock.restoreAll();
  const retry = t.mock.method(globalThis, "fetch", async () => Response.json({ ok: true }));
  assert.deepEqual(await api(url, { timeoutMs: 50 }), { ok: true });
  assert.equal(retry.mock.callCount(), 1);
});

test("old Agent responses lose invocation errors before GET deduplication and caching", async t => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());
  const clean = {
    id: "a", workspaceStatus: "running",
    config: { cloud: { model: "m" }, plugin: { lastError: "plugin" } },
    tools: [{ last_error: "tool" }],
  };
  const old = {
    ...clean, lastError: "old-run", last_error: "old-run",
    config: { ...clean.config, last_error: "old-root", cloud: { model: "m", lastError: "old-cloud" } },
  };
  let response: unknown = [old];
  const fetch = t.mock.method(globalThis, "fetch", async () => Response.json(response));
  const path = "/api/agents?spaceId=s";
  assert.deepEqual(await Promise.all([api(path), api(path)]), [[clean], [clean]]);
  assert.deepEqual(await api(path), [clean]);
  assert.equal(fetch.mock.callCount(), 1);
  assert.deepEqual(await api("/api/agents?ref=bot"), [clean]);
  response = old;
  assert.deepEqual(await api("/api/agents/a"), clean);
  for (const path of ["/api/agents", "/api/agents/a/duplicate", "/api/agents/a/start", "/api/agents/a/stop"]) {
    assert.deepEqual(await api(path, { method: "POST" }), clean);
  }
  response = { cloud: old.config.cloud };
  assert.deepEqual(await api("/api/agents/a/cloud/config"), { cloud: { model: "m" } });
  response = { bots: [old] };
  assert.deepEqual(await api("/api/zakurabot/bots?spaceId=s"), { bots: [clean] });
  response = { agent: old };
  assert.deepEqual(await api("/api/zakurabot/agents/a"), { agent: clean });
  response = { lastError: "worker", error: "task failed" };
  assert.deepEqual(await api("/api/zakurabot/agents/a/work?sessionId=s"), response);
  assert.deepEqual(await api("/api/agents/a/cloud/sessions/s"), response);
  assert.deepEqual(await api("/api/spaces/s"), response);
});

test("old progress retains only current workspace failures", async t => {
  for (const [phase, error, expected] of [
    ["ready", "old-run", null], ["starting", "old-run", null], ["idle", "old-run", null],
    ["error", "old-run", "工作区不可用"], ["error", "Workspace unavailable", "Workspace unavailable"],
  ] as const) {
    const progress = { phase, done: phase === "ready", error };
    const agent = { id: "a", lastError: "old-run" };
    const fetch = t.mock.method(globalThis, "fetch", async () => Response.json({ agent, progress }));
    assert.deepEqual(await api("/api/agents/a/progress", { cacheTtlMs: false }), {
      agent: { id: "a" }, progress: { ...progress, error: expected },
    });
    fetch.mock.restore();
  }
});

test("interrupted JSON after successful headers is not cached as an empty response", async t => {
  t.mock.method(globalThis, "fetch", async () => new Response('{"events":['));
  await assert.rejects(api("/api/test/broken-body", { timeoutMs: 100 }), /响应不完整/);
});
