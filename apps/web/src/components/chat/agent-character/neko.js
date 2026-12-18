/* Zakura Neko-Bot Character Extension — Crown-Top (34°), Wide-Angled (57° Outward / 80° Apex), Head-Intersecting 3D Q-Tetrahedron Cat Ears */

const NS = "http://www.w3.org/2000/svg";

// Per-shape crown-top anchor azimuth (~34°), tangent base splay, outward apex flare, scale, and inner-skull penetration sink
const TETRA_PROFILES = {
  blob:     { az: 34, splay: 35, flare: 14, scale: 1.00, sink: 7 },
  squircle: { az: 35, splay: 33, flare: 13, scale: 0.95, sink: 15 },
  pebble:   { az: 35, splay: 36, flare: 14, scale: 0.98, sink: 8 },
  hex:      { az: 31, splay: 32, flare: 12, scale: 0.94, sink: 10 },
  gem:      { az: 32, splay: 33, flare: 12, scale: 0.95, sink: 9 },
  crystal:  { az: 26, splay: 28, flare: 11, scale: 0.86, sink: 10 },
  shield:   { az: 33, splay: 31, flare: 12, scale: 0.92, sink: 16 },
  cloud:    { az: 33, splay: 34, flare: 13, scale: 0.93, sink: 15 },
  teardrop: { az: 26, splay: 30, flare: 11, scale: 0.88, sink: 11 },
  leaf:     { az: 27, splay: 30, flare: 11, scale: 0.87, sink: 11 },
  capsule:  { az: 25, splay: 27, flare: 10, scale: 0.82, sink: 16 },
  dome:     { az: 34, splay: 35, flare: 13, scale: 0.95, sink: 11 },
  bean:     { az: 28, splay: 30, flare: 11, scale: 0.86, sink: 12 },
  egg:      { az: 30, splay: 32, flare: 12, scale: 0.90, sink: 10 },
  tablet:   { az: 33, splay: 31, flare: 12, scale: 0.90, sink: 15 },
  cylinder: { az: 32, splay: 30, flare: 11, scale: 0.90, sink: 15 },
  wedge:    { az: 29, splay: 31, flare: 11, scale: 0.88, sink: 12 },
  arch:     { az: 32, splay: 31, flare: 12, scale: 0.90, sink: 14 },
};

function svgEl(tag, attrs) {
  const n = document.createElementNS(NS, tag);
  if (attrs) for (const k in attrs) n.setAttribute(k, attrs[k]);
  return n;
}

function sampleRingAtRad(ring, rad) {
  const n = ring.length;
  const norm = (((rad / (Math.PI * 2)) % 1) + 1) % 1;
  const exact = norm * n;
  const i0 = Math.floor(exact) % n;
  const i1 = (i0 + 1) % n;
  const f = exact - Math.floor(exact);
  return [
    ring[i0][0] + (ring[i1][0] - ring[i0][0]) * f,
    ring[i0][1] + (ring[i1][1] - ring[i0][1]) * f,
  ];
}

// 2D Monotone Chain Convex Hull (clockwise in screen Y-down coordinates)
function convexHull2D(pts) {
  const sorted = [...pts].sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  const dedup = [];
  for (const p of sorted) {
    if (
      !dedup.length ||
      Math.hypot(p[0] - dedup[dedup.length - 1][0], p[1] - dedup[dedup.length - 1][1]) > 0.25
    ) {
      dedup.push(p);
    }
  }
  if (dedup.length <= 2) return dedup;
  const cross = (o, a, b) => (a[0] - o[0]) * (b[1] - o[1]) - (a[1] - o[1]) * (b[0] - o[0]);
  const lower = [];
  for (const p of dedup) {
    while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], p) <= 0) {
      lower.pop();
    }
    lower.push(p);
  }
  const upper = [];
  for (let i = dedup.length - 1; i >= 0; i--) {
    const p = dedup[i];
    while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], p) <= 0) {
      upper.pop();
    }
    upper.push(p);
  }
  upper.pop();
  lower.pop();
  return lower.concat(upper);
}

// Minkowski sum of 2D convex hull + Q-sphere of radius r, with plump Q-inflated edges
function roundedTetraHullPath(pts2d, r, plump) {
  const hull = convexHull2D(pts2d);
  const m = hull.length;
  const f = (v) => v.toFixed(2);
  if (m === 0) return "";
  if (m === 1) {
    const [cx, cy] = hull[0];
    return `M${f(cx - r)} ${f(cy)}A${f(r)} ${f(r)} 0 1 1 ${f(cx + r)} ${f(cy)}A${f(r)} ${f(r)} 0 1 1 ${f(cx - r)} ${f(cy)}Z`;
  }
  const edges = [];
  for (let i = 0; i < m; i++) {
    const a = hull[i], b = hull[(i + 1) % m];
    const dx = b[0] - a[0], dy = b[1] - a[1];
    const len = Math.hypot(dx, dy) || 1;
    edges.push({ a, b, nx: dy / len, ny: -dx / len, len });
  }
  let d = "";
  for (let i = 0; i < m; i++) {
    const prev = edges[(i - 1 + m) % m];
    const cur = edges[i];
    const p0x = cur.a[0] + prev.nx * r, p0y = cur.a[1] + prev.ny * r;
    const p1x = cur.a[0] + cur.nx * r, p1y = cur.a[1] + cur.ny * r;
    if (i === 0) d += `M${f(p0x)} ${f(p0y)}`;
    let mnx = prev.nx + cur.nx, mny = prev.ny + cur.ny;
    let mlen = Math.hypot(mnx, mny);
    if (mlen < 1e-4) {
      mnx = -prev.ny; mny = prev.nx; mlen = 1;
    }
    const pmx = cur.a[0] + (mnx / mlen) * r, pmy = cur.a[1] + (mny / mlen) * r;
    d += `A${f(r)} ${f(r)} 0 0 1 ${f(pmx)} ${f(pmy)}A${f(r)} ${f(r)} 0 0 1 ${f(p1x)} ${f(p1y)}`;
    const e1x = cur.b[0] + cur.nx * r, e1y = cur.b[1] + cur.ny * r;
    const bow = plump * Math.min(cur.len / 46, 1.18);
    const cx = (p1x + e1x) / 2 + cur.nx * bow;
    const cy = (p1y + e1y) / 2 + cur.ny * bow;
    d += `Q${f(cx)} ${f(cy)} ${f(e1x)} ${f(e1y)}`;
  }
  return d + "Z";
}

function rotXYZ(pt, pitchRad, yawRad, rollRad) {
  let [x, y, z] = pt;
  if (pitchRad) {
    const cp = Math.cos(pitchRad), sp = Math.sin(pitchRad);
    const y1 = y * cp - z * sp, z1 = y * sp + z * cp;
    y = y1; z = z1;
  }
  if (yawRad) {
    const cy = Math.cos(yawRad), sy = Math.sin(yawRad);
    const x2 = x * cy + z * sy, z2 = -x * sy + z * cy;
    x = x2; z = z2;
  }
  if (rollRad) {
    const cr = Math.cos(rollRad), sr = Math.sin(rollRad);
    const x3 = x * cr - y * sr, y3 = x * sr + y * cr;
    x = x3; y = y3;
  }
  return [x, y, z];
}

function build3DTetraEar(clamp, opts) {
  const {
    cx, cy,
    scale, roundR, plump,
    flareX,
    squash, bend,
    yawRad, pitchRad, rollRad,
    isDarkBody,
  } = opts;

  const stretchY = clamp(1 / Math.sqrt(Math.max(squash, 0.55)), 0.76, 1.30);
  const stretchXZ = clamp(Math.sqrt(Math.max(squash, 0.55)), 0.80, 1.24);

  const rawV = [
    [(flareX + bend * 0.55) * stretchXZ, -35.0 * stretchY, -2.0 * stretchXZ],
    [-39.0 * stretchXZ, 16.5 * stretchY, -13.5 * stretchXZ],
    [39.0 * stretchXZ, 16.5 * stretchY, -13.5 * stretchXZ],
    [0, 19.5 * stretchY, 19.5 * stretchXZ],
  ];

  const V3d = rawV.map((v) => {
    const scaled = [v[0] * scale, v[1] * scale, v[2] * scale];
    const r = rotXYZ(scaled, pitchRad, yawRad, rollRad);
    return [cx + r[0], cy + r[1], r[2]];
  });

  const rCorner = clamp(roundR * scale * (0.9 + 0.1 * stretchXZ), 3.0, 20 * scale);
  const outerD = roundedTetraHullPath(V3d, rCorner, plump * scale);

  const tetCenter = [0, 1, 2].map(
    (axis) => (V3d[0][axis] + V3d[1][axis] + V3d[2][axis] + V3d[3][axis]) / 4,
  );
  const faceDefs = [
    { ids: [0, 1, 3], role: "frontL" },
    { ids: [0, 3, 2], role: "frontR" },
    { ids: [1, 2, 3], role: "bottom" },
    { ids: [0, 2, 1], role: "back" },
  ];
  const Lx = -0.7204, Ly = -0.3202, Lz = 0.6153;
  const visibleFaces = [];

  for (const fd of faceDefs) {
    const A = V3d[fd.ids[0]], B = V3d[fd.ids[1]], C = V3d[fd.ids[2]];
    const abx = B[0] - A[0], aby = B[1] - A[1], abz = B[2] - A[2];
    const acx = C[0] - A[0], acy = C[1] - A[1], acz = C[2] - A[2];
    let nx = aby * acz - abz * acy;
    let ny = abz * acx - abx * acz;
    let nz = abx * acy - aby * acx;
    const nLen = Math.hypot(nx, ny, nz) || 1;
    nx /= nLen; ny /= nLen; nz /= nLen;

    const fcx = (A[0] + B[0] + C[0]) / 3 - tetCenter[0];
    const fcy = (A[1] + B[1] + C[1]) / 3 - tetCenter[1];
    const fcz = (A[2] + B[2] + C[2]) / 3 - tetCenter[2];
    if (nx * fcx + ny * fcy + nz * fcz < 0) {
      nx = -nx; ny = -ny; nz = -nz;
    }

    if (nz > 0.02) {
      const ndotl = nx * Lx + ny * Ly + nz * Lz;
      visibleFaces.push({ A, B, C, nz, ndotl, role: fd.role });
    }
  }

  const shadePolys = [];
  for (const vf of visibleFaces) {
    const { A, B, C, nz, ndotl, role } = vf;
    const visWeight = clamp(nz * 2.0, 0, 1);
    let fill = null;
    let alpha = 0;

    if (ndotl > 0.54) {
      fill = "#ffffff";
      alpha = (isDarkBody ? 0.17 : 0.145) * clamp((ndotl - 0.44) * 2.1, 0, 1) * visWeight;
    } else if (ndotl < 0.38 || role === "bottom") {
      fill = "#000000";
      alpha = (isDarkBody ? 0.22 : 0.125) * clamp((0.44 - ndotl) * 2.0, 0, 1) * visWeight;
    }

    if (fill && alpha > 0.015) {
      const mcX = (A[0] + B[0] + C[0]) / 3;
      const mcY = (A[1] + B[1] + C[1]) / 3;
      const dx = B[0] - mcX, dy = B[1] - mcY, dl = Math.hypot(dx, dy) || 1;
      const E1 = [B[0] + (dx / dl) * (rCorner * 1.45), B[1] + (dy / dl) * (rCorner * 1.45)];
      const rdx = C[0] - A[0], rdy = C[1] - A[1], rdl = Math.hypot(rdx, rdy) || 1;
      const P_top = [A[0] - (rdx / rdl) * (rCorner * 1.35), A[1] - (rdy / rdl) * (rCorner * 1.35)];
      const P_bot = [C[0] + (rdx / rdl) * (rCorner * 1.35), C[1] + (rdy / rdl) * (rCorner * 1.35)];

      shadePolys.push({
        d: `M${P_top[0].toFixed(1)} ${P_top[1].toFixed(1)}L${E1[0].toFixed(1)} ${E1[1].toFixed(1)}L${P_bot[0].toFixed(1)} ${P_bot[1].toFixed(1)}Z`,
        fill,
        opacity: alpha.toFixed(3),
      });
    }
  }

  return { outerD, shadePolys };
}

function moodTetraPose(state, mt, dtState, now, stateAt, petting) {
  if (petting) {
    const w = Math.sin(now * 0.032) * 8;
    return { lift: 3, sL: 4 + Math.abs(w), sR: 4 + Math.abs(w), yawL: 0.24, yawR: -0.24, pitch: 0.16, sq: 0.94 + Math.sin(now * 0.04) * 0.08 };
  }
  switch (state) {
    case "listening":
    case "dictating":
      return { lift: 4, sL: -6, sR: -6, yawL: 0.28, yawR: -0.28, pitch: 0.14, sq: 0.95 };
    case "thinking": {
      const w = Math.sin(mt * 1.6);
      return { lift: 2, sL: -4 + w * 4, sR: 7 + w * 4, yawL: 0.2 + w * 0.15, yawR: -0.34 + w * 0.15, pitch: 0.08, sq: 1 };
    }
    case "searching":
    case "radar": {
      const swL = Math.sin(mt * 3.0);
      const swR = Math.cos(mt * 2.5);
      return { lift: 3, sL: swL * 8, sR: swR * 8, yawL: 0.18 + swL * 0.52, yawR: -0.18 + swR * 0.52, pitch: 0.10, sq: 0.97 };
    }
    case "working":
    case "progress": {
      const beat = Math.sin(mt * Math.PI * 2 * 1.6);
      return { lift: -1 + beat * 2, sL: 7, sR: 7, yawL: -0.14, yawR: 0.14, pitch: -0.12, sq: 1 + Math.max(0, beat) * 0.08 };
    }
    case "excited":
    case "celebrate":
    case "bouncing": {
      const b = Math.sin(mt * 4.4);
      return { lift: 5, sL: -4, sR: -4, yawL: 0.22, yawR: -0.22, pitch: 0.10, sq: 1 - b * 0.10 };
    }
    case "happy":
    case "playful":
    case "laughing":
    case "proud":
      return { lift: 3, sL: -3, sR: -3, yawL: 0.22, yawR: -0.22, pitch: 0.08, sq: 0.97 };
    case "curious":
    case "confused":
      return { lift: 2, sL: -6, sR: 12, yawL: 0.32, yawR: -0.42, pitch: 0.12, sq: 1 };
    case "surprised":
    case "scared":
    case "alerting":
    case "notifying":
      return { lift: 6, sL: -5, sR: -5, yawL: 0.16, yawR: -0.16, pitch: 0.05, sq: 0.89 };
    case "sad":
    case "shy":
      return { lift: -4, sL: 24, sR: 24, yawL: -0.32, yawR: 0.32, pitch: 0.24, sq: 1.07 };
    case "angry":
    case "suspicious":
      return { lift: -2, sL: 18, sR: 18, yawL: -0.38, yawR: 0.38, pitch: -0.18, sq: 1.05 };
    case "sleeping":
    case "drowsy":
    case "bored":
    case "powering-down":
      return { lift: -2, sL: 14, sR: 14, yawL: 0.12, yawR: -0.12, pitch: 0.20, sq: 1.04 + Math.sin(mt * 0.55) * 0.03 };
    case "waking":
      return dtState < 0.5
        ? { lift: -3, sL: 16, sR: 16, yawL: 0.12, yawR: -0.12, pitch: 0.22, sq: 1.08 }
        : { lift: 5, sL: -5, sR: -5, yawL: 0.25, yawR: -0.25, pitch: 0.08, sq: 0.91 };
    case "sending": {
      const cyc = ((((now - stateAt) / 1500) % 1) + 1) % 1;
      return cyc < 0.18
        ? { lift: -3, sL: 15, sR: 15, yawL: -0.28, yawR: 0.28, pitch: -0.18, sq: 1.11 }
        : { lift: 5, sL: -4, sR: -4, yawL: 0.22, yawR: -0.22, pitch: 0.10, sq: 0.92 };
    }
    case "receiving": {
      const cyc = ((((now - stateAt) / 1700) % 1) + 1) % 1;
      const pop = cyc > 0.56 && cyc < 0.88 ? Math.sin(((cyc - 0.56) / 0.32) * Math.PI) : 0;
      return { lift: 2 + pop * 6, sL: -3, sR: -3, yawL: 0.22, yawR: -0.22, pitch: 0.10, sq: 1 - pop * 0.13 };
    }
    default:
      return { lift: 0, sL: 0, sR: 0, yawL: 0.22, yawR: -0.22, pitch: 0.10, sq: 1 };
  }
}

export function attachNekoCharacter(g) {
  if (g.NekoCharacter) return g.NekoCharacter;

  const M = g.GROK_MATH;
  const T = g.GROK_TABLES;
  const FX = g.GROK_FX;
  const { spring, stepSpring, springSteps, clamp, lerp, rand, K2, Dke, centroid } = M;

  let _pendingOpts = null;

  class NekoCharacter extends g.GrokCharacter {
    constructor(svg, opts = {}) {
      _pendingOpts = opts;
      try {
        super(svg, opts);
      } finally {
        _pendingOpts = null;
      }
    }

    _initCatState() {
      if (this._catReady) return;
      this._catReady = true;
      const opts = _pendingOpts || {};
      this._catOpts = {
        enabled: opts.catMode !== false,
        sizeScale: opts.earSizeScale ?? 1.0,
        roundR: opts.earRoundR ?? 9.0,
        crownOffset: opts.earCrownOffset ?? 0,
        flareOffset: opts.earFlareOffset ?? 0,
        jellyScale: opts.earJellyScale ?? 1.0,
        shading3d: opts.earShading3d ?? true,
      };

      const initPose = moodTetraPose(opts.state || "idle", 0, 1, performance.now(), performance.now(), false);
      this.earLiftL = spring(initPose.lift);
      this.earLiftR = spring(initPose.lift);
      this.earSplayL = spring(initPose.sL + (this._catOpts.crownOffset || 0));
      this.earSplayR = spring(initPose.sR + (this._catOpts.crownOffset || 0));
      this.earYawL = spring(initPose.yawL);
      this.earYawR = spring(initPose.yawR);
      this.earPitch = spring(initPose.pitch);
      this.earSquashL = spring(initPose.sq);
      this.earSquashR = spring(initPose.sq);
      this.earBendL = spring(0);
      this.earBendR = spring(0);
      this.earFlickL = spring(0);
      this.earFlickR = spring(0);
      this.suspLagY = spring(0);
      this.petBlend = spring(0);
      this.petUntil = 0;
      this.nextFlickAt = performance.now() + rand(1800, 4200);
      this._prevTyV = 0;
      this._pxMeasured = false;
      this._hoverTwitchAt = 0;
    }

    _snapEarPose(now) {
      const pose = moodTetraPose(this.state, 0, 1, now, this.stateAt || now, false);
      const crOff = this._catOpts?.crownOffset || 0;
      const snap = (sp, val) => {
        if (!sp) return;
        sp.x = val;
        sp.t = val;
        sp.v = 0;
      };
      snap(this.earLiftL, pose.lift);
      snap(this.earLiftR, pose.lift);
      snap(this.earSplayL, pose.sL + crOff);
      snap(this.earSplayR, pose.sR + crOff);
      snap(this.earYawL, pose.yawL);
      snap(this.earYawR, pose.yawR);
      snap(this.earPitch, pose.pitch);
      snap(this.earSquashL, pose.sq);
      snap(this.earSquashR, pose.sq);
      snap(this.earBendL, 0);
      snap(this.earBendR, 0);
      snap(this.earFlickL, 0);
      snap(this.earFlickR, 0);
      snap(this.suspLagY, 0);
    }

    setCatOptions(patch = {}) {
      this._initCatState();
      Object.assign(this._catOpts, patch);
      if (this.reduceMotion) this._snapEarPose(performance.now());
      this._paint(performance.now());
    }

    setState(name, opts) {
      this._initCatState();
      super.setState(name, opts);
      if (this.reduceMotion) {
        this._snapEarPose(performance.now());
      } else if (this.earSquashL) {
        const j = this._catOpts?.jellyScale ?? 1;
        this.earSquashL.v -= 1.7 * j;
        this.earSquashR.v -= 1.7 * j;
        this.suspLagY.v -= 38 * j;
      }
    }

    setShape(name) {
      this._initCatState();
      super.setShape(name);
      if (!this.reduceMotion && this.earSquashL) {
        const j = this._catOpts?.jellyScale ?? 1;
        this.earSquashL.v += 2.2 * j;
        this.earSquashR.v += 2.2 * j;
      }
    }

    twitchEar(which = "random") {
      this._initCatState();
      if (this.reduceMotion) return;
      const j = this._catOpts.jellyScale ?? 1;
      const pick =
        which === "random"
          ? Math.random() < 0.44
            ? "left"
            : Math.random() < 0.88
              ? "right"
              : "both"
          : which;
      if (pick === "left" || pick === "both") {
        this.earFlickL.v += rand(190, 280) * j;
        this.earYawL.v += rand(3.0, 4.8) * (Math.random() < 0.5 ? 1 : -1) * j;
        this.earSquashL.v += 1.8 * j;
      }
      if (pick === "right" || pick === "both") {
        this.earFlickR.v += rand(190, 280) * j;
        this.earYawR.v += rand(3.0, 4.8) * (Math.random() < 0.5 ? 1 : -1) * j;
        this.earSquashR.v += 1.8 * j;
      }
    }

    pet() {
      this._initCatState();
      const now = performance.now();
      this.petUntil = now + 1650;
      this.petBlend.t = 1;
      if (!this.reduceMotion) {
        const j = this._catOpts.jellyScale ?? 1;
        this.earFlickL.v += 230 * j;
        this.earFlickR.v += 210 * j;
        this.earYawL.v += 4.2 * j;
        this.earYawR.v -= 4.2 * j;
        this.earSquashL.v += 3.0 * j;
        this.earSquashR.v += 2.8 * j;
        this.ty.v -= 36;
        if (this.overlay.x < 0.2) this._morphEyes(2, 11);
        this.particles?.burst(16, 0.9, 0.25);
      }
    }

    bounceOnce() {
      super.bounceOnce();
      if (!this.reduceMotion && this.earSquashL) {
        const j = this._catOpts?.jellyScale ?? 1;
        this.earSquashL.v -= 3.2 * j;
        this.earSquashR.v -= 3.2 * j;
        this.suspLagY.v += 90 * j;
      }
    }

    _bindPointer() {
      super._bindPointer();
      this._onHoverEar = () => {
        if (this.reduceMotion || this.paused || !this._catOpts?.enabled) return;
        if (this.state === "sleeping" || this.state === "powering-down") return;
        const now = performance.now();
        if (now - this._hoverTwitchAt < 950) return;
        this._hoverTwitchAt = now;
        this.twitchEar("random");
      };
      this.svg.addEventListener("pointerenter", this._onHoverEar, { passive: true });
    }

    _unbindPointer() {
      super._unbindPointer();
      if (this._onHoverEar) {
        this.svg.removeEventListener("pointerenter", this._onHoverEar);
      }
    }

    _build() {
      this._initCatState();
      super._build();

      const defs =
        this.svg.querySelector("defs") ||
        this.svg.insertBefore(svgEl("defs"), this.svg.firstChild);
      this.earBackG = svgEl("g", { "data-tetra-ears-back": "" });
      this.earFrontG = svgEl("g", { "data-tetra-ears-front": "" });

      const uid = Math.random().toString(36).slice(2, 8);
      this.earNodes = [0, 1].map((idx) => {
        const clipId = `tet-clip-${uid}-${idx}`;
        const cp = svgEl("clipPath", { id: clipId });
        const clipPathEl = svgEl("path");
        cp.appendChild(clipPathEl);
        defs.appendChild(cp);

        const makeHalf = () => {
          const gWrap = svgEl("g", { style: "display:none" });
          const outer = svgEl("path", { fill: "var(--fg, #000)" });
          const shadeG = svgEl("g", { "clip-path": `url(#${clipId})` });
          const facets = [0, 1, 2].map(() => svgEl("path", { style: "display:none" }));
          facets.forEach((fc) => shadeG.appendChild(fc));
          gWrap.appendChild(outer);
          gWrap.appendChild(shadeG);
          return { gWrap, outer, facets };
        };

        const back = makeHalf();
        const front = makeHalf();
        this.earBackG.appendChild(back.gWrap);
        this.earFrontG.appendChild(front.gWrap);
        return { clipPathEl, back, front };
      });

      // Place both ear groups right before this.body for true 3D Z-buffer head intersection
      this.group.insertBefore(this.earBackG, this.body);
      this.group.insertBefore(this.earFrontG, this.body);
    }

    _tick(now) {
      this._initCatState();
      const prevLast = this.last;
      const dt = Math.min(Math.max((now - prevLast) / 1000, 0.001), 0.1);

      if (!this.paused && this._catOpts.enabled) {
        const mt = (now - this.t0) / 1000;
        const dtState = (now - this.stateAt) / 1000;
        const petting = now < this.petUntil;
        this.petBlend.t = petting ? 1 : 0;

        if (!this.reduceMotion && now >= this.nextFlickAt) {
          if (this.state === "sleeping" || this.state === "powering-down") {
            if (Math.random() < 0.35) this.earFlickL.v += rand(60, 100);
            this.nextFlickAt = now + rand(6500, 11000);
          } else {
            this.twitchEar("random");
            const fast =
              this.state === "searching" ||
              this.state === "listening" ||
              this.state === "curious";
            this.nextFlickAt = now + (fast ? rand(1400, 2900) : rand(2800, 6200));
          }
        }

        const pose = moodTetraPose(this.state, mt, dtState, now, this.stateAt, petting);
        let ptrX = 0, ptrY = 0;
        if (this.followPointer && this.pointerRaw) {
          ptrX = clamp(this.pointer.x / 18, -1, 1);
          ptrY = clamp(this.pointer.y / 12, -1, 1);
        }

        const crOff = this._catOpts.crownOffset || 0;
        this.earLiftL.t = pose.lift - ptrY * 2.5;
        this.earLiftR.t = pose.lift - ptrY * 2.5;
        this.earSplayL.t = pose.sL + ptrX * 4.5 + crOff;
        this.earSplayR.t = pose.sR - ptrX * 4.5 + crOff;
        this.earYawL.t = pose.yawL + ptrX * 0.28;
        this.earYawR.t = pose.yawR + ptrX * 0.28;
        this.earPitch.t = pose.pitch + ptrY * 0.22;

        const j = this._catOpts.jellyScale ?? 1;
        const accelY = (this.ty.v - this._prevTyV) / Math.max(dt, 0.004);
        this._prevTyV = this.ty.v;
        const hopVel = this.hopAt > 0 ? Math.cos(((now - this.hopAt) / 500) * Math.PI) * 55 : 0;

        this.suspLagY.t = this.reduceMotion ? 0 : clamp(-(this.ty.v + hopVel) * 0.06 * j, -8, 8);

        this.earSquashL.t = pose.sq + clamp((this.ty.v + hopVel) * 0.0022 * j, -0.16, 0.22);
        this.earSquashR.t = pose.sq + clamp((this.ty.v + hopVel) * 0.0022 * j, -0.16, 0.22);
        if (!this.reduceMotion && Math.abs(accelY) > 120) {
          const imp = clamp(accelY * 0.0007 * j, -1.8, 1.8);
          this.earSquashL.v += imp;
          this.earSquashR.v += imp;
        }

        const whip = this.reduceMotion
          ? 0
          : clamp((-this.tx.v * 0.16 - this.spin.v * 0.24) * j, -16, 16);
        this.earBendL.t = -whip;
        this.earBendR.t = whip;

        const nSteps = springSteps(dt);
        const step = dt / nSteps;
        for (let i = 0; i < nSteps; i++) {
          stepSpring(this.earLiftL, 13, 0.55, step);
          stepSpring(this.earLiftR, 13, 0.55, step);
          stepSpring(this.earSplayL, 13, 0.58, step);
          stepSpring(this.earSplayR, 13, 0.58, step);
          stepSpring(this.earYawL, 14, 0.48, step);
          stepSpring(this.earYawR, 14, 0.48, step);
          stepSpring(this.earPitch, 13, 0.60, step);
          stepSpring(this.earSquashL, 18, 0.34, step);
          stepSpring(this.earSquashR, 18, 0.34, step);
          stepSpring(this.earBendL, 16, 0.36, step);
          stepSpring(this.earBendR, 16, 0.36, step);
          stepSpring(this.earFlickL, 24, 0.30, step);
          stepSpring(this.earFlickR, 24, 0.30, step);
          stepSpring(this.suspLagY, 17, 0.44, step);
          stepSpring(this.petBlend, 10, 0.8, step);
        }
      }

      super._tick(now);
    }

    _paint(now) {
      this._initCatState();
      if (!this._pxMeasured) {
        this._pxMeasured = true;
        const w = this.svg.getBoundingClientRect?.().width;
        if (w > 0) this.pxW = w;
      }
      super._paint(now);

      if (!this.earNodes) return;
      if (!this._catOpts?.enabled) {
        for (const n of this.earNodes) {
          n.back.gWrap.style.display = "none";
          n.front.gWrap.style.display = "none";
        }
        return;
      }

      const geo = g.GROK_GEO;
      const R = geo.Re;
      const shape = geo.shapes[this.shapeName];
      const yl = clamp(this.overlay.x, 0, 1);
      const mix = clamp(this.overlayMix.x, 0, 1);

      const shrink = 1 - Dke(clamp((this.pxW - 44) / 90, 0, 1));
      const pScale = this.pose.scale || 1;
      const zCur = T.overlayViewZoom(this.ovKind, pScale);
      const zPrev = T.overlayViewZoom(this.ovPrev, pScale);
      const zoom = 1 + (zCur * mix + zPrev * (1 - mix) - 1) * yl * shrink;
      const sb = clamp(this._catOpts.sizeScale ?? 1, 0.6, 1.45);
      const crExtra = Math.max(0, this._catOpts.crownOffset ?? 0) * 0.45;
      const flExtra = Math.max(0, this._catOpts.flareOffset ?? 0) * 0.55;
      const baseHalf = lerp(142 + (sb - 1) * 26 + crExtra + flExtra, T.VIEW_HALF, yl * 0.86);
      const half = baseHalf / zoom;
      const midX = T.VIEW_MID;
      const midY = lerp(104 - (sb - 1) * 10, T.VIEW_MID, yl);
      this.svg.setAttribute(
        "viewBox",
        `${(midX - half).toFixed(2)} ${(midY - half).toFixed(2)} ${(half * 2).toFixed(2)} ${(half * 2).toFixed(2)}`,
      );

      const petAmt = clamp(this.petBlend.x, 0, 1);
      if (petAmt > 0.01 && !this.reduceMotion) {
        const px = Math.sin(now * 0.055) * 1.4 * petAmt;
        const py = Math.cos(now * 0.048) * 1.1 * petAmt;
        const curTr = this.group.getAttribute("transform") || "";
        this.group.setAttribute("transform", `translate(${px.toFixed(2)} ${py.toFixed(2)}) ${curTr}`);
      }

      const pencilAmt = this.fx ? this.fx.amount("pencil", this.ovKind, this.ovPrev, yl, mix) : 0;
      const pencilVis = 1 - clamp(pencilAmt * 1.25, 0, 1);
      if (pencilVis <= 0.02) {
        for (const n of this.earNodes) {
          n.back.gWrap.style.display = "none";
          n.front.gWrap.style.display = "none";
        }
        return;
      }

      const morphK = K2(clamp(this.shapeSpring.x, 0, 1));
      const morphing = morphK < 0.999 && this.prevRing;
      const restRing = morphing
        ? FX.lerpRing(this.prevRing, FX.shapeRing(shape.path, R), morphK)
        : FX.shapeRing(shape.path, R);
      let liveRing = restRing;
      const spinAmt = this.extras?.turn;
      if (!morphing && spinAmt != null) {
        const turnAt = FX.turnAtOf(this.shapeName, shape.path, R);
        if (turnAt) liveRing = turnAt(spinAmt);
      }
      const Jc = clamp(yl / FX.P_BLEND, 0, 1);
      if (Jc > 0.001) {
        const to = FX.overlayRing(this.ovKind || this.ovPrev, R, geo.shapes.teardrop?.path);
        liveRing = Jc >= 1 ? to : FX.lerpRing(liveRing, to, K2(Jc));
      }

      const morphT = clamp(this.eyeMorph.x, 0, 1);
      const polys = this._currentPolys(morphT);
      const rawC0 = centroid(polys[0]);
      const rawC1 = centroid(polys[1]);
      const cr = this.eyeTopology ? M.relRot(this.pose, this.poseHome) : null;
      const mapEyeX = (c) => {
        if (!cr) return c[0] + this.gazeX.x * 0.5;
        const xr = (c[0] - R) / R;
        const Fr = (R - c[1]) / R;
        const Ia = Math.sqrt(Math.max(0, 1 - xr * xr - Fr * Fr)) || 0.02;
        const li = cr[0] * xr + cr[1] * Fr + cr[2] * Ia;
        return (
          R +
          li * R * (shape.face.sx || 1) * 1.1 +
          this.gazeX.x * 0.45 +
          (this.pointer?.x || 0) * 0.4
        );
      };
      const eyeMidX = (mapEyeX(rawC0) + mapEyeX(rawC1)) / 2;
      const gazeYaw = clamp((eyeMidX - R) / R, -0.8, 0.8) * 0.22 * (1 - yl);
      const cyl = this.extras?.turn != null ? this.extras.turn : 0;
      const totalYaw = gazeYaw + cyl;

      const curP = TETRA_PROFILES[this.shapeName] || TETRA_PROFILES.blob;
      const prevP = TETRA_PROFILES[this.prevShape] || curP;
      const lerpP = (a, b, t) => ({
        az: lerp(a.az, b.az, t),
        splay: lerp(a.splay, b.splay, t),
        flare: lerp(a.flare, b.flare, t),
        scale: lerp(a.scale, b.scale, t),
        sink: lerp(a.sink, b.sink, t),
      });
      let prof = morphing ? lerpP(prevP, curP, morphK) : { ...curP };
      if (Jc > 0.001) prof = lerpP(prof, TETRA_PROFILES.blob, K2(Jc));

      const smallFactor = 1 - clamp((this.pxW - 26) / 42, 0, 1);
      const overlayEarBoost = 1 + 0.34 * yl;
      const scaleMul = prof.scale * sb * (1 + 0.12 * smallFactor) * overlayEarBoost * pencilVis;

      let dotPopSq = 0;
      let dotExtraLift = 0;
      if ((this.ovKind === "dots" || this.ovPrev === "dots") && yl > 0.2 && this.fx) {
        const pulse = this.fx.dotsPulse(now, 1, yl, this.reduceMotion);
        dotPopSq = -(pulse.pop - 1) * 0.9;
        dotExtraLift = (pulse.pop - 0.84) * 15;
      }

      const baseLon = 62 * (Math.PI / 180);
      const sinBase = Math.sin(baseLon);
      const roundR = this._catOpts.roundR ?? 9.0;
      const flareOffset = this._catOpts.flareOffset ?? 0;
      const show3d = !!this._catOpts.shading3d;

      for (let i = 0; i < 2; i++) {
        const node = this.earNodes[i];
        const phi0 = i === 0 ? -baseLon : baseLon;
        const phi = phi0 + totalYaw;
        const u = clamp(Math.sin(phi) / sinBase, -1.12, 1.12);
        const z = Math.cos(phi);

        const splay = i === 0 ? this.earSplayL.x : this.earSplayR.x;
        const flick = i === 0 ? this.earFlickL.x : this.earFlickR.x;
        const lift = (i === 0 ? this.earLiftL.x : this.earLiftR.x) + dotExtraLift;
        const sq = (i === 0 ? this.earSquashL.x : this.earSquashR.x) + dotPopSq;
        const bd = (i === 0 ? this.earBendL.x : this.earBendR.x) + flick * 0.18;
        const localYaw = (i === 0 ? this.earYawL.x : this.earYawR.x) + totalYaw * 0.85;
        const localPitch = this.earPitch.x;

        const effAz = clamp(prof.az + splay * 0.88, 12, 78);
        const alphaMid = -Math.PI / 2 + u * ((effAz * Math.PI) / 180);
        const S_mid = sampleRingAtRad(liveRing, alphaMid);

        const rollDeg = (prof.splay + splay * 0.92 + flick * 0.42) * u;
        const rollRad = (rollDeg * Math.PI) / 180;
        const axisRad = -Math.PI / 2 + rollRad;

        const flareX = (prof.flare + flareOffset * 0.9) * u;
        const centerDist = -prof.sink * scaleMul + lift;
        const earCX = S_mid[0] + Math.cos(axisRad) * centerDist;
        const earCY = S_mid[1] + Math.sin(axisRad) * centerDist + this.suspLagY.x;

        const tet = build3DTetraEar(clamp, {
          cx: earCX,
          cy: earCY,
          scale: scaleMul,
          roundR,
          plump: 3.2,
          flareX,
          squash: sq,
          bend: bd,
          yawRad: localYaw,
          pitchRad: localPitch,
          rollRad,
          isDarkBody: this.eyeColor === "#f5f5f5",
        });

        node.clipPathEl.setAttribute("d", tet.outerD);

        const activeHalf = z >= 0 ? node.front : node.back;
        const hiddenHalf = z >= 0 ? node.back : node.front;
        hiddenHalf.gWrap.style.display = "none";
        activeHalf.gWrap.style.display = "";
        activeHalf.outer.setAttribute("d", tet.outerD);

        for (let k = 0; k < 3; k++) {
          const fc = activeHalf.facets[k];
          const sp = show3d ? tet.shadePolys[k] : null;
          if (sp) {
            fc.style.display = "";
            fc.setAttribute("d", sp.d);
            fc.setAttribute("fill", sp.fill);
            fc.setAttribute("opacity", sp.opacity);
          } else {
            fc.style.display = "none";
          }
        }
      }
    }
  }

  g.NekoCharacter = NekoCharacter;
  return NekoCharacter;
}
