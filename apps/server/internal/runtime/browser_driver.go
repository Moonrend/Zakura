// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

// browserDriverJS runs inside the workspace container as
// `node --input-type=module -e <driver> <op> <base64 JSON args>`, so it never
// depends on a file in the workspace. It talks to the workspace Chromium over
// CDP and prints exactly one JSON line: {ok:true,...} or {ok:false,code,error}.
// ZAKURA_CDP_BASE exists for tests; the workspace always uses 127.0.0.1:9222.
const browserDriverJS = `const CDP_BASE = process.env.ZAKURA_CDP_BASE || "http://127.0.0.1:9222";
const ACTION_TIMEOUT_MS = 5000;
const NAVIGATE_TIMEOUT_MS = 15000;
const SETTLE_MS = 300;
const TEXT_LIMIT = 6000;
const ELEMENT_LIMIT = 150;
const SCREENSHOT_MAX_WIDTH = 1280;
const SCREENSHOT_MAX_BASE64 = 1500000;

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const output = (value) => process.stdout.write(JSON.stringify(value) + "\n");

class DriverError extends Error {
  constructor(code, message) {
    super(message);
    this.code = code;
  }
}

async function connectCDP() {
  const notReady = () => new DriverError("browser_not_ready", "the workspace browser is not running (CDP " + CDP_BASE + "); start the workspace computer and retry");
  let targets;
  try {
    const response = await fetch(CDP_BASE + "/json/list", { signal: AbortSignal.timeout(2000) });
    targets = await response.json();
  } catch {
    throw notReady();
  }
  let target = Array.isArray(targets)
    ? targets.find((item) => item && item.type === "page" && typeof item.webSocketDebuggerUrl === "string" && item.webSocketDebuggerUrl.length > 0)
    : undefined;
  if (target === undefined) {
    try {
      const response = await fetch(CDP_BASE + "/json/new?about:blank", { method: "PUT", signal: AbortSignal.timeout(2000) });
      target = await response.json();
    } catch {
      throw notReady();
    }
  }
  if (!target || typeof target.webSocketDebuggerUrl !== "string" || target.webSocketDebuggerUrl.length === 0) {
    throw notReady();
  }
  const socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(notReady()), 5000);
    socket.addEventListener("open", () => { clearTimeout(timer); resolve(); });
    socket.addEventListener("error", () => { clearTimeout(timer); reject(notReady()); });
  });
  let nextId = 1;
  const pending = new Map();
  const listeners = new Map();
  socket.addEventListener("message", (event) => {
    let message;
    try {
      message = JSON.parse(String(event.data));
    } catch {
      return;
    }
    if (message.id !== undefined && pending.has(message.id)) {
      const entry = pending.get(message.id);
      pending.delete(message.id);
      if (message.error) entry.reject(new DriverError("browser_cdp_error", message.error.message || "CDP error"));
      else entry.resolve(message.result || {});
      return;
    }
    if (typeof message.method === "string" && listeners.has(message.method)) {
      for (const listener of listeners.get(message.method)) listener(message.params || {});
    }
  });
  const send = (method, params) => new Promise((resolve, reject) => {
    const id = nextId++;
    pending.set(id, { resolve, reject });
    socket.send(JSON.stringify({ id, method, params: params || {} }));
  });
  const once = (method, timeoutMs) => new Promise((resolve, reject) => {
    const handler = (params) => {
      clearTimeout(timer);
      listeners.get(method).delete(handler);
      resolve(params);
    };
    const timer = setTimeout(() => {
      listeners.get(method).delete(handler);
      reject(new DriverError("browser_timeout", "timeout waiting for " + method));
    }, timeoutMs);
    if (!listeners.has(method)) listeners.set(method, new Set());
    listeners.get(method).add(handler);
  });
  const evaluate = async (expression) => {
    const result = await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    if (result.exceptionDetails) {
      const details = result.exceptionDetails;
      throw new DriverError("browser_script_error", details.exception && details.exception.description ? details.exception.description : details.text || "evaluate failed");
    }
    return result.result ? result.result.value : undefined;
  };
  return { send, once, evaluate, close: () => { try { socket.close(); } catch {} } };
}

// Collects the page state and tags interactive elements with data-zakura-ref
// so later calls can target them by ref until the page navigates.
const SNAPSHOT_JS = "(() => {" +
  "const sel = 'a[href],button,input:not([type=hidden]),textarea,select,summary,[role=button],[role=link],[role=checkbox],[role=radio],[role=tab],[role=menuitem],[role=option],[role=switch],[role=textbox],[role=combobox],[contenteditable=\"\"],[contenteditable=true],[onclick]';" +
  "const visible = (el) => { const r = el.getBoundingClientRect(); if (r.width < 1 || r.height < 1) return false; const s = getComputedStyle(el); return s.visibility !== 'hidden' && s.display !== 'none'; };" +
  "const inView = (el) => { const r = el.getBoundingClientRect(); return r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth; };" +
  "const clean = (v) => String(v || '').replace(/\\s+/g, ' ').trim().slice(0, 120);" +
  "const label = (el) => clean(el.getAttribute('aria-label') || (el.labels && el.labels[0] && el.labels[0].innerText) || el.innerText || el.value || el.getAttribute('placeholder') || el.getAttribute('title') || el.getAttribute('alt') || el.getAttribute('name'));" +
  "const all = Array.from(document.querySelectorAll(sel)).filter(visible);" +
  "const ordered = all.filter(inView).concat(all.filter((el) => !inView(el)));" +
  "let n = window.__zakuraRefSeq || 0; const elements = [];" +
  "for (const el of ordered.slice(0, " + ELEMENT_LIMIT + ")) {" +
  "let ref = el.getAttribute('data-zakura-ref'); if (!ref) { n += 1; ref = 'e' + n; el.setAttribute('data-zakura-ref', ref); }" +
  "const tag = el.tagName.toLowerCase(); const item = { ref, role: el.getAttribute('role') || tag, name: label(el) };" +
  "if (tag === 'input') item.type = el.type; if (tag === 'a' && el.href) item.href = String(el.href).slice(0, 200);" +
  "if ((tag === 'input' || tag === 'textarea' || tag === 'select') && el.value && el.type !== 'password') item.value = clean(el.value);" +
  "if (el.disabled) item.disabled = true; if (!inView(el)) item.offscreen = true; elements.push(item); }" +
  "window.__zakuraRefSeq = n;" +
  "const text = document.body ? document.body.innerText : '';" +
  "return JSON.stringify({ url: location.href, title: document.title, text: text.slice(0, " + TEXT_LIMIT + "), textTruncated: text.length > " + TEXT_LIMIT + ", elements, elementsTruncated: all.length > " + ELEMENT_LIMIT + " });" +
  "})()";

async function snapshot(cdp) {
  return { ok: true, ...JSON.parse(await cdp.evaluate(SNAPSHOT_JS)) };
}

async function pageInfo(cdp) {
  return JSON.parse(await cdp.evaluate("JSON.stringify({url: location.href, title: document.title})"));
}

function targetSelector(args) {
  if (args.ref) {
    const ref = String(args.ref);
    if (!/^e[0-9]+$/.test(ref)) throw new DriverError("browser_invalid_ref", "ref must look like e12 (from browser_snapshot)");
    return { selector: '[data-zakura-ref="' + ref + '"]', label: ref, ref: true };
  }
  if (args.selector) return { selector: String(args.selector), label: String(args.selector), ref: false };
  return null;
}

// Waits for the element, scrolls it into view and returns its center point.
async function locate(cdp, target, timeout) {
  const expression = "(async () => {" +
    "const deadline = Date.now() + " + String(timeout) + ";" +
    "while (true) {" +
    "let el = null; try { el = document.querySelector(" + JSON.stringify(target.selector) + "); } catch (e) { return { error: 'invalid selector' }; }" +
    "if (el) { el.scrollIntoView({ block: 'center', inline: 'center' }); const r = el.getBoundingClientRect();" +
    "return { x: r.left + r.width / 2, y: r.top + r.height / 2, w: r.width, h: r.height }; }" +
    "if (Date.now() >= deadline) return null;" +
    "await new Promise((resolve) => setTimeout(resolve, 100)); } })()";
  const found = await cdp.evaluate(expression);
  if (found && found.error) throw new DriverError("browser_invalid_selector", "invalid CSS selector: " + target.label);
  if (!found) {
    throw target.ref
      ? new DriverError("browser_ref_stale", "ref " + target.label + " is not on the page anymore; call browser_snapshot for fresh refs")
      : new DriverError("browser_element_not_found", "element not found: " + target.label);
  }
  return found;
}

async function runOpen(cdp, args) {
  await cdp.send("Page.enable");
  const loaded = cdp.once("Page.loadEventFired", NAVIGATE_TIMEOUT_MS);
  const nav = await cdp.send("Page.navigate", { url: String(args.url || "") });
  if (nav && nav.errorText) throw new DriverError("browser_navigation_failed", "could not open " + args.url + ": " + nav.errorText);
  await loaded.catch(() => {});
  await sleep(SETTLE_MS);
  return snapshot(cdp);
}

async function runClick(cdp, args) {
  const target = targetSelector(args);
  if (!target) throw new DriverError("browser_target_required", "ref or selector is required");
  const timeout = Number(args.timeout_ms) > 0 ? Number(args.timeout_ms) : ACTION_TIMEOUT_MS;
  const point = await locate(cdp, target, timeout);
  if (point.w >= 1 && point.h >= 1) {
    const base = { x: point.x, y: point.y, button: "left", clickCount: 1 };
    await cdp.send("Input.dispatchMouseEvent", { type: "mouseMoved", x: point.x, y: point.y });
    await cdp.send("Input.dispatchMouseEvent", { type: "mousePressed", ...base });
    await cdp.send("Input.dispatchMouseEvent", { type: "mouseReleased", ...base });
  } else {
    await cdp.evaluate("document.querySelector(" + JSON.stringify(target.selector) + ").click()");
  }
  await sleep(SETTLE_MS);
  return { ok: true, clicked: target.label, ...(await pageInfo(cdp)) };
}

async function runType(cdp, args) {
  const text = String(args.text !== undefined ? args.text : "");
  const target = targetSelector(args);
  if (target) await locate(cdp, target, ACTION_TIMEOUT_MS);
  const selector = target ? JSON.stringify(target.selector) : "null";
  const focused = await cdp.evaluate("(() => {" +
    "const el = " + selector + " ? document.querySelector(" + selector + ") : document.activeElement;" +
    "if (!el || el === document.body) return false; el.focus();" +
    "const tag = el.tagName ? el.tagName.toLowerCase() : '';" +
    "if (tag === 'input' || tag === 'textarea') { const proto = tag === 'textarea' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;" +
    "Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, ''); el.dispatchEvent(new Event('input', { bubbles: true })); }" +
    "else if (el.isContentEditable) { document.execCommand('selectAll', false); }" +
    "return true; })()");
  if (!focused) throw new DriverError("browser_no_focus", "no element to type into; pass a ref or selector from browser_snapshot");
  await cdp.send("Input.insertText", { text });
  if (args.submit === true) {
    const key = { key: "Enter", code: "Enter", windowsVirtualKeyCode: 13, nativeVirtualKeyCode: 13 };
    await cdp.send("Input.dispatchKeyEvent", { type: "keyDown", text: "\r", ...key });
    await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", ...key });
    await sleep(800);
  } else {
    await sleep(SETTLE_MS);
  }
  return { ok: true, typed: text.length, submitted: args.submit === true, ...(await pageInfo(cdp)) };
}

async function runBack(cdp) {
  const history = await cdp.send("Page.getNavigationHistory");
  if (!history || !(history.currentIndex > 0)) throw new DriverError("browser_no_history", "there is no previous page");
  const entry = history.entries[history.currentIndex - 1];
  await cdp.send("Page.enable");
  const loaded = cdp.once("Page.loadEventFired", NAVIGATE_TIMEOUT_MS);
  await cdp.send("Page.navigateToHistoryEntry", { entryId: entry.id });
  await loaded.catch(() => {});
  await sleep(SETTLE_MS);
  return { ok: true, ...(await pageInfo(cdp)) };
}

async function runScreenshot(cdp, args) {
  const metrics = await cdp.send("Page.getLayoutMetrics");
  const view = metrics.cssVisualViewport || metrics.visualViewport || { clientWidth: 1280, clientHeight: 720, pageX: 0, pageY: 0 };
  const maxWidth = Number(args.max_width) > 0 ? Math.min(Number(args.max_width), SCREENSHOT_MAX_WIDTH) : SCREENSHOT_MAX_WIDTH;
  let scale = Math.min(1, maxWidth / view.clientWidth);
  let quality = 80;
  let shot;
  for (let attempt = 0; attempt < 3; attempt += 1) {
    shot = await cdp.send("Page.captureScreenshot", {
      format: "jpeg", quality,
      clip: { x: view.pageX || 0, y: view.pageY || 0, width: view.clientWidth, height: view.clientHeight, scale },
    });
    if (shot.data && shot.data.length <= SCREENSHOT_MAX_BASE64) break;
    scale *= 0.75;
    quality = 60;
  }
  if (!shot || !shot.data) throw new DriverError("browser_screenshot_failed", "the browser returned no image");
  if (shot.data.length > SCREENSHOT_MAX_BASE64) throw new DriverError("browser_screenshot_too_large", "the screenshot is too large to return");
  const { mkdirSync, writeFileSync } = await import("node:fs");
  const path = "/workspace/.zakura/screenshots/browser-" + Date.now().toString(36) + ".jpg";
  let saved = "";
  try {
    mkdirSync("/workspace/.zakura/screenshots", { recursive: true });
    writeFileSync(path, Buffer.from(shot.data, "base64"));
    saved = path;
  } catch {}
  return {
    ok: true, ...(await pageInfo(cdp)),
    width: Math.round(view.clientWidth * scale), height: Math.round(view.clientHeight * scale),
    mimeType: "image/jpeg", path: saved, data: shot.data,
  };
}

async function main() {
  const op = process.argv[1] || "";
  const args = JSON.parse(Buffer.from(process.argv[2] || "", "base64").toString("utf8") || "{}");
  const cdp = await connectCDP();
  try {
    switch (op) {
      case "open": return await runOpen(cdp, args);
      case "snapshot": return await snapshot(cdp);
      case "click": return await runClick(cdp, args);
      case "type": return await runType(cdp, args);
      case "back": return await runBack(cdp);
      case "screenshot": return await runScreenshot(cdp, args);
    }
    throw new DriverError("browser_unknown_op", "unknown op: " + op);
  } finally {
    cdp.close();
  }
}

const fail = (error) => {
  output({ ok: false, code: (error && error.code) || "browser_driver_error", error: String(error && error.message ? error.message : error) });
  process.exit(1);
};
process.on("uncaughtException", fail);
process.on("unhandledRejection", fail);
main().then((result) => { output(result); process.exit(0); }, fail);
`
