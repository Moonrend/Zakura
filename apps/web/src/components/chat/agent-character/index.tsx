"use client";
import { useEffect, useRef } from "react";
import {
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
} from "@/lib/bot-appearance";
import { cn } from "@/lib/utils";
import type { Character } from "./engine";
import { labels, type Mood } from "./state";

const toEngineState = (m: Mood): string =>
  m === "discussing" ? "thinking" : m;

export function AgentCharacter({
  mood,
  name,
  color,
  shape,
  label,
  staticFrame = false,
  followPointer = false,
  characterMode = "agent",
  hopKey = 0,
  ariaHidden,
  className,
  svgClassName,
}: {
  mood: Mood;
  name?: string | null;
  color?: string | null;
  shape?: string | null;
  label?: string;
  staticFrame?: boolean;
  followPointer?: boolean;
  characterMode?: "agent" | "onboarding";
  hopKey?: number;
  ariaHidden?: boolean;
  className?: string;
  svgClassName?: string;
}) {
  const resolvedColor = resolveBotColor(name ?? "Bot", color);
  const resolvedEyeColor = resolveBotEyeColor(resolvedColor);
  const resolvedShape = normalizeBotShape(shape);

  const svg = useRef<SVGSVGElement>(null);
  const actor = useRef<Character | null>(null);
  const characterCtorRef = useRef<typeof Character | null>(null);
  const inViewRef = useRef(true);
  const current = useRef(mood);
  const colorRef = useRef(resolvedColor);
  const eyeColorRef = useRef(resolvedEyeColor);
  const shapeRef = useRef(resolvedShape);
  const followRef = useRef(followPointer);
  const modeRef = useRef(characterMode);

  colorRef.current = resolvedColor;
  eyeColorRef.current = resolvedEyeColor;
  shapeRef.current = resolvedShape;
  followRef.current = followPointer;
  modeRef.current = characterMode;

  useEffect(() => {
    current.current = mood;
    const reduced =
      staticFrame || matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (characterMode === "onboarding" && mood === "idle" && !reduced) {
      actor.current?.setMode("onboarding");
    } else {
      actor.current?.setMode("agent");
      actor.current?.setState(toEngineState(mood), { resetEyes: reduced });
    }
    if (reduced) actor.current?._paint(performance.now());
  }, [mood, characterMode, staticFrame]);

  useEffect(() => {
    actor.current?.setFollowPointer(followPointer);
  }, [followPointer]);

  useEffect(() => {
    if (hopKey > 0) {
      actor.current?.bounceOnce?.();
    }
  }, [hopKey]);

  useEffect(() => {
    actor.current?.setInk(resolvedColor);
    actor.current?.setEyeColor(resolvedEyeColor);
    if (
      staticFrame ||
      matchMedia("(prefers-reduced-motion: reduce)").matches
    ) {
      actor.current?._paint(performance.now());
    }
  }, [resolvedColor, resolvedEyeColor, staticFrame]);

  useEffect(() => {
    const reduced =
      staticFrame || matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!actor.current) return;
    if (reduced && characterCtorRef.current && svg.current) {
      const Ctor = characterCtorRef.current;
      actor.current.destroy();
      actor.current = new Ctor(svg.current, {
        mode: "agent",
        state: toEngineState(current.current),
        shape: resolvedShape,
        reduceMotion: true,
        inkFlat: colorRef.current,
        eyeColor: eyeColorRef.current,
      });
      actor.current.destroy();
      return;
    }
    actor.current.setShape(resolvedShape);
  }, [resolvedShape, staticFrame]);

  useEffect(() => {
    let mounted = true;
    const preference = matchMedia("(prefers-reduced-motion: reduce)");
    const syncPause = () => {
      actor.current?.setPaused(!inViewRef.current || document.hidden);
    };
    const mount = async () => {
      const { Character: Ctor } = await import("./engine");
      if (!mounted || !svg.current) return;
      characterCtorRef.current = Ctor;
      const reduced = staticFrame || preference.matches;
      actor.current?.destroy();
      actor.current = new Ctor(svg.current, {
        mode:
          modeRef.current === "onboarding" && current.current === "idle" && !reduced
            ? "onboarding"
            : "agent",
        state: toEngineState(current.current),
        shape: shapeRef.current,
        reduceMotion: reduced,
        followPointer: !reduced && followRef.current,
        inkFlat: colorRef.current,
        eyeColor: eyeColorRef.current,
      });
      if (reduced) {
        actor.current.destroy();
      } else {
        syncPause();
      }
    };
    void mount();

    let observer: IntersectionObserver | null = null;
    if (!staticFrame) {
      preference.addEventListener("change", mount);
      document.addEventListener("visibilitychange", syncPause);
      if (typeof IntersectionObserver !== "undefined" && svg.current) {
        observer = new IntersectionObserver(
          (entries) => {
            const entry = entries[0];
            if (!entry) return;
            inViewRef.current = entry.isIntersecting;
            syncPause();
          },
          { rootMargin: "48px" },
        );
        observer.observe(svg.current);
      }
    }
    return () => {
      mounted = false;
      observer?.disconnect();
      if (!staticFrame) {
        preference.removeEventListener("change", mount);
        document.removeEventListener("visibilitychange", syncPause);
      }
      actor.current?.destroy();
      actor.current = null;
    };
  }, [staticFrame]);

  const accessibleLabel = label || labels[mood];
  const titleText = ariaHidden
    ? undefined
    : label
      ? `${label} · ${labels[mood]}`
      : labels[mood];

  return (
    <span
      aria-hidden={ariaHidden || undefined}
      className={cn(
        "inline-flex size-8 shrink-0 items-center justify-center overflow-visible",
        className,
      )}
      style={{ color: resolvedColor }}
      title={titleText}
    >
      <svg
        ref={svg}
        role={ariaHidden ? undefined : "img"}
        aria-label={ariaHidden ? undefined : accessibleLabel}
        className={cn("size-[30px] overflow-visible", svgClassName)}
      />
    </span>
  );
}
