// The host supplies a JPEG in the same coordinate space as computer_click.
// Keep a single frame in flight and stop requesting images on hidden tabs.
export function connectHostDesktop(host: HTMLElement, url: string, connected: () => void, disconnected: () => void) {
  const socket = new WebSocket(url);
  const canvas = document.createElement("canvas");
  canvas.tabIndex = 0;
  canvas.setAttribute("aria-label", "直连电脑主屏幕，点击后可发送键盘输入");
  canvas.className = "max-h-full max-w-full focus-visible:outline-2 focus-visible:outline-ring";
  const wrap = document.createElement("div");
  wrap.className = "flex h-full w-full items-center justify-center";
  wrap.append(canvas);
  host.replaceChildren(wrap);
  const ctx = canvas.getContext("2d");
  let closed = false, ready = false, waiting = false;
  const send = (event: object) => {
    if (!closed && socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify(event));
  };
  const next = () => {
    if (closed || waiting || document.hidden || socket.readyState !== WebSocket.OPEN) return;
    waiting = true;
    send({ action: "frame" });
  };
  const disconnect = () => {
    if (closed) return;
    closed = true;
    document.removeEventListener("visibilitychange", next);
    wrap.remove();
    socket.close();
    disconnected();
  };
  document.addEventListener("visibilitychange", next);
  socket.onopen = next;
  socket.onclose = disconnect;
  socket.onerror = disconnect;
  socket.onmessage = async ({ data }) => {
    if (closed || !ctx || !(data instanceof Blob)) return disconnect();
    try {
      const frame = await createImageBitmap(data);
      try {
        if (closed) return;
        if (canvas.width !== frame.width || canvas.height !== frame.height) {
          canvas.width = frame.width;
          canvas.height = frame.height;
        }
        ctx.drawImage(frame, 0, 0);
      } finally { frame.close(); }
      if (!ready) { ready = true; connected(); }
      waiting = false;
      next();
    } catch { disconnect(); }
  };
  const canControl = () => ready && !closed && !document.hidden;
  canvas.oncontextmenu = event => event.preventDefault();
  canvas.onpointerdown = event => {
    if (!canControl() || event.button < 0 || event.button > 2) return;
    event.preventDefault();
    canvas.focus();
    const rect = canvas.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    const x = Math.floor((event.clientX - rect.left) * canvas.width / rect.width);
    const y = Math.floor((event.clientY - rect.top) * canvas.height / rect.height);
    if (x < 0 || y < 0 || x >= canvas.width || y >= canvas.height) return;
    send({ action: "computer_click", button: ["left", "middle", "right"][event.button], x, y });
  };
  canvas.onwheel = event => {
    if (!canControl() || !event.deltaY) return;
    event.preventDefault();
    send({ action: "scroll", scroll: -Math.sign(event.deltaY) * 3 });
  };
  canvas.onkeydown = event => {
    if (!canControl() || event.isComposing || event.key === "Unidentified") return;
    if (Array.from(event.key).length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey) {
      event.preventDefault();
      send({ action: "computer_type", text: event.key });
      return;
    }
    if (!/^(?:[a-z0-9]|Enter|Escape|Backspace|Delete|Tab|Home|End|PageUp|PageDown|Arrow(?:Up|Down|Left|Right)|F(?:[1-9]|1[0-2]))$/i.test(event.key)) return;
    event.preventDefault();
    const key = [event.ctrlKey && "ctrl", event.metaKey && "cmd", event.altKey && "alt", event.shiftKey && "shift", event.key.replace(/^Arrow/, "")].filter(Boolean).join("+");
    send({ action: "computer_key", key });
  };
  return { disconnect };
}
