import assert from "node:assert/strict";
import test from "node:test";
import type { CloudAgentEvent } from "@zakura/shared";
import { eventsToTimeline, type CloudSession } from "./cloud-agent";
import { activeRun, mergeEvents, sessionFeed, type FeedPage } from "./session-feed";

function event(seq: number, type: CloudAgentEvent["type"], runId = "r") {
  return { sessionId: "s", seq, type, runId, id: String(seq), payload: {} } as CloudAgentEvent;
}

function fixture(read: Parameters<typeof sessionFeed>[0]["read"]) {
  let events = [event(1, "user_message")];
  const snapshots: number[] = [];
  const notices: Array<string | null> = [];
  const feed = sessionFeed({
    sessionId: "s", afterSeq: 1, read,
    append: batch => { events = mergeEvents(events, batch); },
    snapshot: (_, seq) => snapshots.push(seq),
    notice: message => notices.push(message),
  });
  return { feed, snapshots, notices, seqs: () => events.map(e => e.seq) };
}

test("terminal errors and cancellation stop only the matching run, including truncated pages", () => {
  const failed = event(3, "run_error");
  failed.payload = { error: "startup failed" } as CloudAgentEvent["payload"];
  assert.equal(activeRun([failed], "r"), null);
  assert.equal(activeRun([event(2, "run_start"), failed], "r"), null);
  assert.equal(activeRun([event(2, "run_start"), event(3, "run_end")], "r"), null);
  assert.equal(activeRun([event(2, "run_start", "new"), failed], "r"), "new");
  const tool = event(2, "tool_call_start");
  tool.payload = { toolCallId: "tool", name: "read" };
  const timeline = eventsToTimeline([tool, failed]);
  assert.ok(timeline.some(item => item.kind === "error" && item.message === "startup failed"));
  assert.ok(timeline.some(item => item.kind === "tool" && item.call.status === "done"));
});

test("a gap is read from the last received cursor, including multiple pages and overlapping socket replay", async () => {
  const cursors: number[] = [];
  const { feed, seqs, snapshots } = fixture(async after => {
    cursors.push(after);
    return after === 1 ? { events: [event(2, "run_start")], hasMoreAfter: true }
      : { events: [event(4, "assistant_message"), event(5, "run_end")] };
  });
  feed.event(event(5, "run_end"));
  feed.event(event(5, "run_end"));
  feed.event({ ...event(6, "run_start"), sessionId: "other" });
  await feed.check();
  assert.deepEqual(cursors, [1, 2]);
  assert.deepEqual(seqs(), [1, 2, 4, 5]);
  assert.deepEqual(snapshots, [5]);
  feed.close();
});

test("ACK ahead of delivered events triggers recovery and never skips the missing tail", async () => {
  const cursors: number[] = [];
  const { feed, seqs } = fixture(async after => {
    cursors.push(after);
    return { events: [event(2, "run_start"), event(3, "run_end")] };
  });
  feed.ready(3);
  await Promise.resolve();
  assert.deepEqual(cursors, [1]);
  assert.deepEqual(seqs(), [1, 2, 3]);
  feed.close();
});

test("late recovery cannot replace a newer socket snapshot or mutate a closed session", async () => {
  let accept!: (page: FeedPage) => void;
  let signal!: AbortSignal;
  const { feed, seqs, snapshots } = fixture((_, s) => {
    signal = s;
    return new Promise(resolve => { accept = resolve; });
  });
  const check = feed.check();
  feed.event(event(2, "run_start"));
  accept({ events: [] });
  await check;
  assert.deepEqual(snapshots, []);
  const next = feed.check();
  feed.close();
  assert.ok(signal.aborted);
  accept({ events: [event(3, "run_error")] });
  await next;
  assert.deepEqual(seqs(), [1, 2]);
});

test("a silent accepted send recovers by GET, and failed checks do not declare the run finished", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  let calls = 0;
  const { feed, seqs, notices } = fixture(async () => {
    calls++;
    if (calls === 1) throw new Error("offline");
    return { events: calls === 2 ? [event(2, "run_start")] : [], session: { activeRunId: "r" } as CloudSession };
  });
  feed.confirm(1);
  t.mock.timers.tick(1500);
  await Promise.resolve();
  assert.match(notices.at(-1)!, /状态未知/);
  feed.disconnected("断开");
  feed.ready(1);
  await Promise.resolve();
  assert.deepEqual(seqs(), [1, 2]);
  feed.setActive(true);
  t.mock.timers.tick(5000);
  await Promise.resolve();
  assert.equal(notices.at(-1), null);
  feed.close();
  t.mock.timers.tick(60000);
  assert.equal(calls, 3);
});

test("sidebar progress repairs a lost terminal event even after the run is inactive", async () => {
  const cursors: number[] = [];
  const { feed, seqs, snapshots } = fixture(async after => {
    cursors.push(after);
    return { events: [event(3, "run_end")], session: { lastSeq: 4, activeRunId: null } as CloudSession };
  });
  feed.event(event(2, "run_start"));
  feed.advanced(4);
  await Promise.resolve();
  feed.advanced(4);
  assert.deepEqual(cursors, [2]);
  assert.deepEqual(seqs(), [1, 2, 3]);
  assert.deepEqual(snapshots, [3]);
  feed.close();
});

test("an empty stale read cannot revive a completed run", async () => {
  const { feed, snapshots } = fixture(async () => ({ events: [], session: { lastSeq: 1, activeRunId: "r" } as CloudSession }));
  feed.event(event(2, "run_end"));
  await feed.check();
  assert.deepEqual(snapshots, []);
  feed.close();
});

test("a user echo alone does not satisfy the run confirmation", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const { feed, seqs } = fixture(async after => {
    assert.equal(after, 2);
    return { events: [event(3, "run_start"), event(4, "run_end")] };
  });
  feed.event(event(2, "user_message"));
  feed.confirm(1);
  t.mock.timers.tick(1500);
  await Promise.resolve();
  assert.deepEqual(seqs(), [1, 2, 3, 4]);
  feed.close();
});

test("continuous live traffic cannot postpone a missing event check indefinitely", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const cursors: number[] = [];
  const { feed, seqs } = fixture(async after => {
    cursors.push(after);
    return { events: [event(2, "run_start")] };
  });
  for (let seq = 3; seq <= 5; seq++) {
    feed.event(event(seq, "session_update"));
    t.mock.timers.tick(100);
  }
  await Promise.resolve();
  assert.deepEqual(cursors, [1]);
  assert.deepEqual(seqs(), [1, 2, 3, 4, 5]);
  feed.close();
});

test("an ACK ahead of an outstanding read triggers one follow-up from the recovered cursor", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const cursors: number[] = [];
  const { feed, seqs } = fixture(async after => {
    cursors.push(after);
    return { events: [after === 1 ? event(2, "run_start") : event(3, "run_end")] };
  });
  const pending = feed.check();
  feed.ready(3);
  feed.ready(3);
  await pending;
  t.mock.timers.tick(250);
  await Promise.resolve();
  assert.deepEqual(cursors, [1, 2]);
  assert.deepEqual(seqs(), [1, 2, 3]);
  feed.close();
});

test("first token paints immediately, subsequent burst flushes together before terminal status", t => {
  const request = Object.getOwnPropertyDescriptor(globalThis, "requestAnimationFrame");
  const cancel = Object.getOwnPropertyDescriptor(globalThis, "cancelAnimationFrame");
  let scheduled = 0;
  Object.assign(globalThis, { requestAnimationFrame: () => ++scheduled, cancelAnimationFrame: () => {} });
  t.after(() => {
    for (const [key, value] of Object.entries({ requestAnimationFrame: request, cancelAnimationFrame: cancel })) {
      if (value) Object.defineProperty(globalThis, key, value);
      else Reflect.deleteProperty(globalThis, key);
    }
  });
  const { feed, seqs } = fixture(async () => ({ events: [] }));
  feed.event(event(2, "assistant_delta"));
  assert.deepEqual(seqs(), [1, 2]);
  for (let i = 3; i < 103; i++) feed.event(event(i, "assistant_delta"));
  assert.equal(scheduled, 1);
  assert.deepEqual(seqs(), [1, 2]);
  feed.event(event(103, "run_end"));
  assert.deepEqual(seqs(), Array.from({ length: 103 }, (_, i) => i + 1));
  feed.close();
});
