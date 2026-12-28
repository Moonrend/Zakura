// ==UserScript==
// @name         赤魔芋 · 切割判定面板
// @namespace    local.konnyaku
// @version      1.1.0
// @description  显示起刀窗口、接触时机、下切距离、速度和停顿时间
// @match        https://ten-webworkus.github.io/kirenu-aka-konnyaku/*
// @run-at       document-end
// @grant        none
// @noframes
// ==/UserScript==

(() => {
  'use strict';
  if (!/^\/kirenu-aka-konnyaku\/(index\.html)?$/.test(location.pathname)) return;

  // 直接在原游戏闭包内采样。每帧速度和最后结算速度使用不同的时间区间。
  function createPanel() {
    const host = document.createElement('div');
    host.id = 'konnyaku-hud';
    host.style.cssText = 'position:fixed;top:max(10px,env(safe-area-inset-top));left:10px;z-index:2147483647;pointer-events:none';
    const root = host.attachShadow({ mode: 'open' });
    root.innerHTML = `<style>
      section{background:#191613ed;color:#fff4df;padding:10px 12px;border-radius:12px;
        font:13px/1.6 system-ui,sans-serif;font-variant-numeric:tabular-nums;width:205px;
        box-shadow:0 3px 16px #0004;border:1px solid #fff2;text-shadow:none;letter-spacing:0}
      button{pointer-events:auto;cursor:pointer;float:right;background:#fff2;border:0;
        color:inherit;border-radius:6px;width:26px;height:24px;font:16px system-ui}
      strong{font-size:15px}div{white-space:pre;margin-top:5px}small{color:#d1c4b0}
      @media(max-height:500px){section{font-size:11px;line-height:1.35}}
    </style><section><button aria-label="展开或收起">−</button><strong></strong><div></div><small></small></section>`;
    const [button, title, rows, foot] = root.querySelectorAll('button,strong,div,small');
    button.onclick = () => {
      rows.hidden = foot.hidden = !rows.hidden;
      button.textContent = rows.hidden ? '+' : '−';
    };
    document.body.append(host);
    let last = 0, snapshot = '', previous, result = '';
    const sec = x => x.toFixed(2) + 's';
    const pct = x => (100 * x).toFixed(1) + '%';
    return (now, state, hand, width, period, index, origin, allowed, start, depth, sample) => {
      if (now - last < 0.04 && previous === state) return;
      last = now;
      const active = state === 'ready';
      const open = allowed(now);
      let next = index + 1;
      while (next <= index + 24 && !allowed(origin + (next + 0.5) * period)) next++;
      const wait = open ? origin + (index + 1) * period - now : origin + next * period - now;
      title.textContent = state === 'title' ? '等待开局' : state === 'cut' || state === 'end' ? '切开成功' :
        state === 'bounce' ? '被弹开' : open ? '可以起刀  ' + sec(wait) : next <= index + 24 ? '下次窗口  ' + sec(wait) : '窗口不可用';
      title.style.color = (active && open) || state === 'cut' || state === 'end' ? '#81efb2' : '#ffbd81';
      if (active || state !== previous) {
        const a = hand?.a, b = hand?.b;
        const hit = a && allowed(a.t);
        const speed = sample?.hand === hand ? sample.speed : null;
        const stop = hand?.still ? now - hand.still : 0;
        const elapsed = a ? (active ? now : b.t) - a.t : 0;
        if (active) result = '';
        if (state === 'bounce' && a) result = stop > 1.1 ? '停顿过久' : speed > 0.34 ? '下切过快' : !hit ? '错过窗口' : elapsed < 1 ? '用时不足' : '提前松手';
        if (active || a) snapshot = [
          '接触时机　' + (a ? hit ? '✓ 已命中' : '× 未命中' : '等待接触'),
          '起刀距离　' + pct(Math.min(hand?.go || 0, start)) + ' / ' + pct(start),
          '下切距离　' + pct(a ? (b.y - a.y) / width : 0) + ' / ' + pct(depth),
          '下切用时　' + sec(elapsed) + ' / ≥ 1s',
          '下切速度　' + (speed == null || speed === 9 ? '—' : pct(speed)) + ' / ≤ 34%/s',
          '连续停顿　' + sec(stop) + ' / 1.10s'
        ].join('\n');
      }
      previous = state;
      rows.textContent = snapshot;
      foot.textContent = result || `基准 ${Math.round(width)}px · 每组 12 × ${period}s`;
    };
  }

  function mount() {
    if (document.getElementById('konnyaku-hud') || document.getElementById('kon-status')) return;
    const status = document.createElement('div');
    status.id = 'kon-status';
    status.style.cssText = 'position:fixed;top:12px;left:10px;z-index:2147483647;padding:10px;background:#241b18;color:#ffcf90;font:14px system-ui;pointer-events:none';
    status.textContent = '判定面板加载中…';
    document.body.append(status);
    const frame = 'NR(C4),Nc(),requestAnimationFrame(C2)';
    const tick = "C9=C5-C4['a']['t'];";
    const finish = "C9=C4['b']['t']-C4['a']['t'];";
    const init = 'const C2=()=>{T=Ng();';
    const original = [...document.scripts].find(s => s.textContent.includes(frame) && s.textContent.startsWith('function C('))?.textContent;
    if (!original || !document.querySelector('#c') || ![frame, tick, finish, init].every(key => original.split(key).length === 2)) {
      status.textContent = '判定面板 · 游戏版本不匹配';
      return;
    }
    const capture = '__konSample={hand:C4,speed:C8};';
    const render = `try{__konDraw?.(T,Y,p,w,S.T,R(T),O,c,NK,Nn,__konSample)}catch(err){console.warn(err);__konDraw=null;document.querySelector('#konnyaku-hud').shadowRoot.querySelector('strong').textContent='判定数据读取失败'}`;
    const patched = original.replace(init, () => `let __konSample,__konDraw=(${createPanel.toString()})();${init}`)
      .replace(tick, tick + capture).replace(finish, finish + capture)
      .replace(frame, () => `NR(C4),Nc();${render};requestAnimationFrame(C2)`);

    // 复用原页图片和 DOM。新画布隔离旧指针监听器，仅停止旧游戏的下一次重绘。
    const live = document.createElement('script');
    live.textContent = `(() => {
      const old = document.querySelector('#c'), canvas = old.cloneNode(false);
      old.replaceWith(canvas);
      try {
        ${patched}
      } catch (error) {
        canvas.replaceWith(old);
        throw error;
      }
      const raf = window.requestAnimationFrame;
      function intercept(callback) {
        if (Function.prototype.toString.call(callback).includes('${frame}')) {
          if (window.requestAnimationFrame === intercept) window.requestAnimationFrame = raf;
          return 0;
        }
        return raf.call(window, callback);
      }
      window.requestAnimationFrame = intercept;
      raf.call(window, () => raf.call(window, () => {
        if (window.requestAnimationFrame === intercept) window.requestAnimationFrame = raf;
      }));
    })();`;
    document.body.append(live);
    live.remove();
    if (document.getElementById('konnyaku-hud')) status.remove();
    else status.textContent = '判定面板 · 页面脚本未能启动';
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', mount, {once:true});
  else mount();
})();
