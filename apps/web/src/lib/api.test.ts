import assert from "node:assert/strict";
import test from "node:test";
import { api, invalidateApiCache } from "./api.ts";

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
