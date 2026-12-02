"use client";
import { useEffect, useRef } from "react";
import type { Character } from "./engine";
import { labels, type Mood } from "./state";

export function AgentCharacter({mood}: {mood: Mood}) {
  const svg = useRef<SVGSVGElement>(null);
  const actor = useRef<Character | null>(null);
  const current = useRef(mood);
  useEffect(() => {
    current.current = mood;
    const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
    actor.current?.setState(mood, {resetEyes: reduced});
    if (reduced) actor.current?._paint(performance.now());
  }, [mood]);
  useEffect(() => {
    let mounted = true;
    const preference = matchMedia("(prefers-reduced-motion: reduce)");
    const mount = async () => {
      const {Character} = await import("./engine");
      if (!mounted || !svg.current) return;
      actor.current?.destroy();
      actor.current = new Character(svg.current, {mode:"agent", state:current.current, reduceMotion:preference.matches, inkFlat:"currentColor", eyeColor:"var(--background)"});
      if (preference.matches) actor.current.destroy();
    };
    void mount();
    preference.addEventListener("change", mount);
    return () => { mounted = false; preference.removeEventListener("change", mount); actor.current?.destroy(); actor.current = null; };
  }, []);
  return <span className="inline-flex size-8 shrink-0 items-center justify-center text-foreground" title={labels[mood]}><svg ref={svg} role="img" aria-label={labels[mood]} className="size-7" /></span>;
}
