import assert from "node:assert/strict";
import test from "node:test";
import { connectHostDesktop } from "./host-desktop.ts";

test("direct desktop scales input to the frame, pauses in background and releases the screen", async t => {
  const sent: unknown[] = [];
  let connected = 0, disconnected = 0, draws = 0, released = 0, removed = 0;
  class Socket {
    static OPEN = 1;
    readyState = Socket.OPEN;
    constructor() { socket = this; }
    onopen!: () => void;
    onmessage!: (message: { data: Blob }) => Promise<void>;
    onclose!: () => void;
    send(raw: string) { sent.push(JSON.parse(raw)); }
    close() { this.readyState = 3; }
  }
  let socket!: Socket;
  const canvas = {
    setAttribute() {}, focus() {},
    getContext: () => ({ drawImage() { draws++; } }),
    getBoundingClientRect: () => ({ left: 12, top: 30, width: 640, height: 400 }),
  } as unknown as HTMLCanvasElement;
  const doc = Object.assign(new EventTarget(), {
    hidden: false,
    createElement: (tag: string) => tag === "canvas" ? canvas : { append() {}, remove() { removed++; } },
  });
  const bitmap = async () => ({ width: 1280, height: 800, close() { released++; } });
  for (const [name, value] of Object.entries({ document: doc, WebSocket: Socket, createImageBitmap: bitmap })) {
    const original = Object.getOwnPropertyDescriptor(globalThis, name);
    t.after(() => {
      if (original) Object.defineProperty(globalThis, name, original);
      else Reflect.deleteProperty(globalThis, name);
    });
    Object.defineProperty(globalThis, name, { configurable: true, value });
  }
  const host = { replaceChildren() {} } as unknown as HTMLElement;
  const viewer = connectHostDesktop(host, "wss://fixture", () => connected++, () => disconnected++);
  socket.onopen();
  const key = (key: string, metaKey = false) => canvas.onkeydown!({ key, metaKey, preventDefault() {} } as KeyboardEvent);
  key("a");
  doc.dispatchEvent(new Event("visibilitychange"));
  assert.deepEqual(sent, [{ action: "frame" }]);
  const frame = { data: new Blob(["fixture"]) };
  await socket.onmessage(frame);
  assert.equal(connected, 1);
  canvas.onpointerdown!({ button: 2, clientX: 112, clientY: 80, preventDefault() {} } as PointerEvent);
  canvas.onwheel!({ deltaY: -1, preventDefault() {} } as WheelEvent);
  key("中");
  key("ArrowLeft", true);
  doc.hidden = true;
  key("b");
  await socket.onmessage(frame);
  assert.deepEqual(sent.slice(1), [
    { action: "frame" },
    { action: "computer_click", button: "right", x: 200, y: 100 },
    { action: "scroll", scroll: 3 },
    { action: "computer_type", text: "中" },
    { action: "computer_key", key: "cmd+Left" },
  ]);
  doc.hidden = false;
  doc.dispatchEvent(new Event("visibilitychange"));
  assert.deepEqual(sent.at(-1), { action: "frame" });
  const pending = socket.onmessage(frame);
  socket.onclose();
  await pending;
  viewer.disconnect();
  assert.equal(socket.readyState, 3);
  assert.deepEqual({ connected, disconnected, draws, released, removed }, { connected: 1, disconnected: 1, draws: 2, released: 3, removed: 1 });
});
