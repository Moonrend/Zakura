"use client";

import { Component } from "react";
import { animate } from "motion/react";
import { spring } from "@/lib/springs";

/**
 * Crossfade for a view that swaps its content in one commit (a conversation,
 * the sidebar after an Agent change, the main panel between Bot and Agent).
 *
 * Right before React mutates the DOM, the part of the old view that is on
 * screen is cloned (only elements that intersect the viewport, so a long
 * transcript costs as much as one screenful). After the commit, before paint,
 * the clone is laid over the new view and fades out while the new view fades
 * in: both are visible for the whole overlap and no second React tree is
 * mounted.
 */

export interface SwapTargets {
  /** Area the swap happens in; the snapshot is clipped to it. */
  viewport: HTMLElement;
  /** Element whose children change (may be the viewport itself). Its new version fades in. */
  content: HTMLElement;
  /** Positioned ancestor the snapshot layer is appended to. */
  host: HTMLElement;
}

export interface SwapMotion {
  /** Where the new view enters from (px). The old view leaves the opposite way. */
  x?: number;
  y?: number;
  /** Only these descendants move; the rest only fades (a composer that must stay put). */
  slideSelector?: string;
  /** Stacking of the snapshot layer inside the host. */
  zIndex?: number;
  reduced?: boolean;
}

interface Snapshot {
  clone: HTMLElement;
  aligns: Array<{ clone: HTMLElement; top: number }>;
  view: DOMRect;
  content: DOMRect;
  sameElement: boolean;
  rootStyle: Partial<CSSStyleDeclaration>;
}

/** Scroll containers in the chat; mark others with data-swap-scroll. */
const SCROLLERS = "[data-swap-scroll], [data-slot=scroll-area-viewport], [role=log]";

function intersects(rect: DOMRect, view: DOMRect) {
  return rect.bottom >= view.top && rect.top <= view.bottom && rect.right >= view.left && rect.left <= view.right;
}

/**
 * The copy is only looked at for ~120ms. Embedded documents and media would
 * load their source again, so they keep their box and lose their source.
 */
const MEDIA = "iframe, video, audio, object, embed, source";

function quietMedia(root: Element) {
  const nodes = Array.from(root.querySelectorAll(MEDIA));
  if (root.matches(MEDIA)) nodes.push(root);
  for (const node of nodes) {
    for (const attr of ["src", "srcdoc", "data", "srcset"]) node.removeAttribute(attr);
    if (node instanceof HTMLMediaElement) node.preload = "none";
  }
}

function copyFormValues(from: Element, to: Element) {
  const sources = from.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("textarea, input:not([type=file])");
  if (sources.length === 0) return;
  const targets = to.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("textarea, input:not([type=file])");
  sources.forEach((source, i) => {
    const target = targets[i];
    if (!target) return;
    if (source instanceof HTMLInputElement && (source.type === "checkbox" || source.type === "radio")) {
      (target as HTMLInputElement).checked = source.checked;
    } else {
      target.value = source.value;
    }
  });
}

function cloneVisible(el: Element, view: DOMRect, aligns: Snapshot["aligns"]): Node | null {
  const rect = el.getBoundingClientRect();
  if (!intersects(rect, view)) return null;
  const inside = rect.top >= view.top && rect.bottom <= view.bottom;
  // A scroll container (or anything holding one) is cloned level by level: a
  // deep clone would start at scrollTop 0 and copy every off-screen row.
  const scroller = el.scrollTop > 0 || el.matches(SCROLLERS);
  if (inside && !scroller && !el.querySelector(SCROLLERS)) {
    const deep = el.cloneNode(true) as Element;
    copyFormValues(el, deep);
    quietMedia(deep);
    return deep;
  }
  const shallow = el.cloneNode(false) as HTMLElement;
  if (shallow.matches(MEDIA)) quietMedia(shallow);
  let first: { clone: HTMLElement; top: number } | null = null;
  for (const child of Array.from(el.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE) {
      shallow.append(child.cloneNode(false));
      continue;
    }
    if (!(child instanceof Element)) continue;
    const kept = cloneVisible(child, view, aligns);
    if (!kept) continue;
    shallow.append(kept);
    if (!first && kept instanceof HTMLElement) {
      first = { clone: kept, top: child.getBoundingClientRect().top };
    }
  }
  if (first) aligns.push(first);
  return shallow;
}

/** Called before the DOM changes. */
export function takeSwapSnapshot(targets: SwapTargets): Snapshot | null {
  const view = targets.viewport.getBoundingClientRect();
  if (view.width === 0 || view.height === 0) return null;
  const aligns: Snapshot["aligns"] = [];
  const clone = cloneVisible(targets.content, view, aligns);
  if (!(clone instanceof HTMLElement)) return null;
  const sameElement = targets.viewport === targets.content;
  const computed = getComputedStyle(targets.viewport);
  return {
    clone,
    aligns,
    view,
    content: targets.content.getBoundingClientRect(),
    sameElement,
    rootStyle: {
      borderRadius: computed.borderRadius,
      backgroundColor: computed.backgroundColor,
      boxShadow: computed.boxShadow,
    },
  };
}

const running = new WeakMap<HTMLElement, () => void>();

/** Called after the commit, before paint. */
export function playSwap(snapshot: Snapshot | null, targets: SwapTargets, motion: SwapMotion) {
  const { host, content } = targets;
  running.get(host)?.();
  const x = motion.reduced ? 0 : motion.x ?? 0;
  const y = motion.reduced ? 0 : motion.y ?? 0;
  const controls: Array<{ stop: () => void }> = [];
  let layer: HTMLDivElement | null = null;

  if (snapshot) {
    const hostRect = host.getBoundingClientRect();
    layer = document.createElement("div");
    layer.setAttribute("aria-hidden", "true");
    layer.inert = true;
    Object.assign(layer.style, {
      position: "absolute",
      top: `${snapshot.view.top - hostRect.top}px`,
      left: `${snapshot.view.left - hostRect.left}px`,
      width: `${snapshot.view.width}px`,
      height: `${snapshot.view.height}px`,
      overflow: "hidden",
      pointerEvents: "none",
      zIndex: String(motion.zIndex ?? 4),
      borderRadius: snapshot.rootStyle.borderRadius ?? "",
      backgroundColor: snapshot.sameElement ? "" : snapshot.rootStyle.backgroundColor ?? "",
    } satisfies Partial<CSSStyleDeclaration>);
    const { clone } = snapshot;
    clone.removeAttribute("id");
    clone.querySelectorAll("[id]").forEach((node) => node.removeAttribute("id"));
    Object.assign(clone.style, {
      position: "absolute",
      top: `${snapshot.content.top - snapshot.view.top}px`,
      left: `${snapshot.content.left - snapshot.view.left}px`,
      width: `${snapshot.content.width}px`,
      margin: "0",
      transform: "none",
      opacity: "1",
      ...(snapshot.sameElement
        ? {
            height: `${snapshot.content.height}px`,
            borderRadius: snapshot.rootStyle.borderRadius,
            backgroundColor: snapshot.rootStyle.backgroundColor,
            boxShadow: snapshot.rootStyle.boxShadow,
          }
        : {}),
    } satisfies Partial<CSSStyleDeclaration>);
    layer.append(clone);
    host.append(layer);
    // Elements above the visible part were left out; move what was kept back
    // to where it was on screen, outermost first.
    for (const align of snapshot.aligns.reverse()) {
      const delta = align.top - align.clone.getBoundingClientRect().top;
      if (Math.abs(delta) < 0.5) continue;
      const margin = parseFloat(getComputedStyle(align.clone).marginTop) || 0;
      align.clone.style.marginTop = `${margin + delta}px`;
    }
    const exitTargets = motion.slideSelector
      ? Array.from(clone.querySelectorAll<HTMLElement>(motion.slideSelector))
      : [clone];
    controls.push(animate(layer, { opacity: [1, 0] }, spring.moderate.exit));
    if (x) {
      for (const el of exitTargets) {
        controls.push(animate(el, { x: [0, -x] }, spring.moderate.exit));
      }
    }
  }

  controls.push(animate(content, { opacity: [0, 1] }, spring.moderate));
  if (x || y) {
    const enterTargets = motion.slideSelector
      ? Array.from(content.querySelectorAll<HTMLElement>(motion.slideSelector))
      : [content];
    for (const el of enterTargets) {
      controls.push(animate(el, { x: [x, 0], y: [y, 0] }, spring.moderate));
    }
  }

  const finish = () => {
    for (const c of controls) c.stop();
    layer?.remove();
    content.style.opacity = "";
    content.style.transform = "";
    if (motion.slideSelector) {
      content.querySelectorAll<HTMLElement>(motion.slideSelector).forEach((el) => {
        el.style.transform = "";
      });
    }
    if (running.get(host) === finish) running.delete(host);
  };
  running.set(host, finish);
  window.setTimeout(finish, Math.round(spring.moderate.duration * 1000) + 120);
}

interface SwapCrossfadeProps {
  /** Changes exactly in the commit that swaps the view. */
  swapKey: string | number;
  /** Elements to use; read before and after the commit. */
  resolve: () => SwapTargets | null;
  motion: SwapMotion;
}

/**
 * Renders nothing. A class component because only getSnapshotBeforeUpdate runs
 * after React has decided on a commit but before it touches the DOM.
 */
export class SwapCrossfade extends Component<SwapCrossfadeProps> {
  // The crossfade is decoration: if the DOM can't be copied or animated, the
  // swap still happens, just without it. Nothing here may break the commit.
  getSnapshotBeforeUpdate(prev: SwapCrossfadeProps) {
    if (prev.swapKey === this.props.swapKey) return null;
    try {
      const targets = this.props.resolve();
      return { snapshot: targets ? takeSwapSnapshot(targets) : null };
    } catch {
      return { snapshot: null };
    }
  }

  componentDidUpdate(_prev: SwapCrossfadeProps, _state: unknown, taken: { snapshot: Snapshot | null } | null) {
    if (!taken) return;
    try {
      const targets = this.props.resolve();
      if (targets) playSwap(taken.snapshot, targets, this.props.motion);
    } catch {
      /* the new view is already in place */
    }
  }

  render() {
    return null;
  }
}
