// SPDX-License-Identifier: AGPL-3.0-or-later
// Invoked by TestSocketIOWebClient with a disposable session over a trusted TLS listener.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { io } from 'socket.io-client';

const [endpoint, origin] = process.argv.slice(2);
const token = readFileSync(0, 'utf8');
const options = {
  path: '/api/socket.io', addTrailingSlash: false, rememberUpgrade: true,
  withCredentials: false, extraHeaders: { Origin: origin },
  auth: cb => cb({ token }), autoConnect: false, forceNew: true,
  reconnectionAttempts: 2, reconnectionDelay: 100,
};
function next(emitter, event, ms = 5000) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`timeout waiting for ${event}`)), ms);
    emitter.once(event, value => { clearTimeout(timer); resolve(value); });
  });
}
async function exchange(socket, phase) {
  const update = next(socket, 'presence:update');
  socket.emit('presence:update', { pane: phase });
  assert.equal((await update).pane, phase);
  const ack = await socket.timeout(3000).emitWithAck('sync:unsub', { sessionId: phase });
  assert.equal(ack.ok, true);
  console.log(phase, socket.io.engine.transport.name, 'presence and ACK received');
}
async function exercise() {
  // Hold the optional probe until a polling heartbeat and authenticated round trip finish.
  // The previous test primed the module-wide rememberUpgrade cache.
  const socket = io(endpoint, { ...options, upgrade: false, rememberUpgrade: false });
  try {
    const connected = next(socket, 'connect');
    socket.connect();
    const engine = socket.io.engine;
    await connected;
    const sid = engine.id;
    assert.equal(engine.transport.name, 'polling');
    assert.equal(socket.id, sid);
    const pongs = [];
    engine.on('packetCreate', packet => {
      if (packet.type === 'pong') pongs.push(engine.transport.name);
    });
    await exchange(socket, 'before');
    await next(engine, 'ping', 30000);
    assert.deepEqual(pongs, ['polling']);
    console.log('polling heartbeat received and answered');
    const trace = [];
    const create = engine.createTransport.bind(engine);
    engine.createTransport = name => {
      const transport = create(name);
      assert.equal(transport.query.sid, sid);
      const send = transport.send.bind(transport);
      transport.send = packets => {
        for (const p of packets) {
          if (p.type === 'ping' && p.data === 'probe') trace.push('2probe');
          if (p.type === 'upgrade') trace.push('5');
        }
        return send(packets);
      };
      transport.on('packet', p => {
        if (p.type === 'pong' && p.data === 'probe') trace.push('3probe');
        if (p.type === 'open') trace.push('unexpected OPEN');
      });
      return transport;
    };
    const upgrade = next(engine, 'upgrade');
    engine._probe('websocket');
    await upgrade;
    assert.deepEqual(trace, ['2probe','3probe','5']);
    assert.equal(engine.id, sid);
    assert.equal(socket.id, sid);
    assert.equal(engine.transport.name, 'websocket');
    console.log('2probe -> 3probe -> 5, original SID retained');
    await exchange(socket,'after');
    await next(engine, 'ping', 30000);
    assert.deepEqual(pongs, ['polling', 'websocket']);
    console.log('WSS heartbeat received and answered');
    await exchange(socket,'after-heartbeat');
    const reconnected = next(socket,'connect');
    socket.io.opts.upgrade = true;
    socket.io.opts.rememberUpgrade = true;
    engine.transport.ws.terminate();
    await reconnected;
    assert.notEqual(socket.io.engine.id, sid);
    assert.equal(socket.id, socket.io.engine.id);
    await exchange(socket,'reconnected');
  } finally { socket.disconnect(); }
}
async function automatic(failProbe) {
  const socket = io(endpoint, { ...options, ...(failProbe ? {
    transportOptions: { websocket: { extraHeaders: { Origin: 'https://denied.invalid' } } },
  } : {}) });
  try {
    const connected = next(socket,'connect');
    socket.connect();
    const engine = socket.io.engine;
    const result = next(engine, failProbe ? 'upgradeError' : 'upgrade');
    const open = next(engine,'open');
    await open;
    const sid = engine.id;
    assert.equal(engine.transport.name,'polling');
    await Promise.all([connected,result]);
    assert.equal(engine.id,sid);
    assert.equal(engine.transport.name,failProbe ? 'polling' : 'websocket');
    await exchange(socket,failProbe ? 'fallback' : 'automatic');
  } finally { socket.disconnect(); }
}
await automatic(true);
await automatic(false);
await exercise();
