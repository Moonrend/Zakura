import type { CloudAgentEvent } from "@zakura/shared";
import type { CloudAgentQueuedMessage, CloudSession } from "./cloud-agent";

export function activeRun(events: CloudAgentEvent[], fallback: string | null) {
  // A terminal event may be the only part of the run in the current history page.
  const ended = new Set<string>();
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i]!;
    if (!ev.runId) continue;
    if (ev.type === "run_end" || ev.type === "run_error") ended.add(ev.runId);
    if (ev.type === "run_start") return ended.has(ev.runId) ? null : ev.runId;
  }
  return fallback && !ended.has(fallback) ? fallback : null;
}

export function mergeEvents(current: CloudAgentEvent[], incoming: CloudAgentEvent[]) {
  if (!incoming.length) return current;
  const last = current.at(-1)?.seq ?? 0;
  if (incoming[0]!.seq > last) return current.concat(incoming);
  const seen = new Set(current.map(e => e.seq));
  const added = incoming.filter(e => !seen.has(e.seq));
  return added.length ? current.concat(added).sort((a, b) => a.seq - b.seq) : current;
}

export type FeedPage = {
  events: CloudAgentEvent[];
  hasMoreAfter?: boolean;
  session?: CloudSession;
  queue?: CloudAgentQueuedMessage[];
};

/** One per selected session. Socket events and read-only recovery share a cursor.
 * Sequences need not be contiguous (the server filters private context events).
 * Never use the subscription ACK as proof that a particular event was rendered. */
export function sessionFeed(options: {
  sessionId: string;
  afterSeq: number;
  read: (after: number, signal: AbortSignal) => Promise<FeedPage>;
  append: (events: CloudAgentEvent[]) => void;
  snapshot: (page: FeedPage, seq: number) => void;
  notice: (message: string | null) => void;
}) {
  const controller = new AbortController();
  const { signal } = controller;
  let cursor = options.afterSeq;
  let checkedThrough = cursor;
  let pending: CloudAgentEvent[] = [];
  let frame: number | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let scheduledAt = Infinity;
  let reading = false;
  let checkAgain = false;
  let retryFrom: number | undefined;
  let offline = false;
  let active = false;
  let confirmation: number | undefined;
  let lastRunEvent = cursor;
  let failures = 0;
  let lastActivity = Date.now();
  let streamingRun: string | null | undefined;

  function flush() {
    if (frame !== undefined) cancelAnimationFrame(frame);
    frame = undefined;
    if (!pending.length || signal.aborted) return;
    const batch = pending;
    pending = [];
    options.append(batch);
  }

  function observe(ev: CloudAgentEvent) {
    if (ev.type === "run_start" || ev.type === "run_end" || ev.type === "run_error" || ev.type === "queue_update" ||
        (options.sessionId.startsWith("grp_") && ev.type === "user_message")) {
      lastRunEvent = Math.max(lastRunEvent, ev.seq);
      if (confirmation !== undefined && lastRunEvent > confirmation) confirmation = undefined;
    }
  }

  function schedule() {
    if (signal.aborted || reading) return;
    // Only the silence watchdog slides with live traffic. A pending repair
    // must keep its deadline even when token events arrive every few ms.
    const now = Date.now();
    const delay = failures ? Math.min(30000, 2000 * 2 ** failures)
      : retryFrom !== undefined || checkAgain ? 250
      : confirmation !== undefined ? 1500
      : offline ? 2500 : null;
    const due = delay !== null ? Math.min(scheduledAt, now + delay)
      : active ? lastActivity + 5000 : Infinity;
    if (due === scheduledAt) return;
    clearTimeout(timer);
    scheduledAt = due;
    if (due !== Infinity) timer = setTimeout(check, Math.max(0, due - now));
  }

  async function check() {
    if (signal.aborted) return;
    if (reading) {
      checkAgain = true;
      return;
    }
    clearTimeout(timer);
    scheduledAt = Infinity;
    checkAgain = false;
    reading = true;
    let after = retryFrom ?? cursor;
    retryFrom = undefined;
    const expected = confirmation;
    confirmation = undefined;
    try {
      for (;;) {
        const page = await options.read(after, signal);
        if (signal.aborted) return;
        flush();
        const events = page.events.filter(ev => ev.sessionId === options.sessionId && ev.seq > after);
        const end = events.at(-1)?.seq ?? after;
        events.forEach(observe);
        if (events.length) options.append(events);
        cursor = Math.max(cursor, end);
        if (page.hasMoreAfter && end > after) {
          after = end;
          continue;
        }
        // A later socket event wins over an older HTTP queue/run snapshot.
        if (cursor === end && (!page.session || page.session.lastSeq >= end)) {
          checkedThrough = Math.max(checkedThrough, page.session?.lastSeq ?? end);
          options.snapshot(page, end);
        }
        const unconfirmed = expected !== undefined && lastRunEvent <= expected && !page.session?.activeRunId && !page.queue?.length;
        options.notice(unconfirmed ? "未确认消息状态，请同步后再决定是否发送。"
          : offline ? "实时连接已断开，正在通过历史记录同步。" : null);
        failures = 0;
        break;
      }
    } catch {
      if (signal.aborted) return;
      retryFrom = Math.min(retryFrom ?? after, after);
      confirmation ??= expected;
      failures++;
      options.notice("暂时无法同步，执行状态未知。网络恢复后将继续检查。");
    } finally {
      reading = false;
      lastActivity = Date.now();
      schedule();
    }
  }

  return {
    event(ev: CloudAgentEvent) {
      if (signal.aborted || ev.sessionId !== options.sessionId || ev.seq <= cursor) return;
      if (ev.seq > cursor + 1) retryFrom ??= cursor;
      cursor = ev.seq;
      pending.push(ev);
      // Collapse bursts of token deltas into one transcript rebuild per frame.
      const delta = ev.type === "assistant_delta" || ev.type === "reasoning_delta" || ev.type === "tool_call_args";
      if (delta && streamingRun === ev.runId) {
        frame ??= requestAnimationFrame(flush);
      } else flush();
      streamingRun = delta ? ev.runId : undefined;
      lastActivity = Date.now();
      if (!offline && !failures) options.notice(null);
      observe(ev);
      schedule();
    },
    ready(ack: number) {
      if (signal.aborted) return;
      const reconnect = offline;
      offline = false;
      options.notice(null);
      if (reconnect || ack > cursor) void check();
      else schedule();
    },
    advanced(seq: number) {
      // A sidebar refresh can be the only evidence of a lost terminal event.
      // A private context event advances metadata but never the delivery cursor.
      if (seq > Math.max(cursor, checkedThrough)) void check();
    },
    disconnected(message: string) {
      if (signal.aborted) return;
      options.notice(message);
      if (offline) return;
      offline = true;
      schedule();
    },
    setActive(value: boolean) {
      active = value;
      schedule();
    },
    online() {
      if (signal.aborted) return;
      offline = false;
      void check();
    },
    confirm(before: number) {
      if (lastRunEvent <= before) confirmation = before;
      schedule();
    },
    check,
    close() {
      controller.abort();
      clearTimeout(timer);
      if (frame !== undefined) cancelAnimationFrame(frame);
    },
  };
}
