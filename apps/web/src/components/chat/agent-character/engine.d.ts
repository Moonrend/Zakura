export class Character {
  constructor(svg: SVGSVGElement, options: Record<string, unknown>);
  setState(state: string, options?: { resetEyes: boolean }): void;
  setMode(mode: "agent" | "onboarding"): void;
  setFollowPointer(follow: boolean): void;
  setInk(flat: string | null): void;
  setEyeColor(color: string | null): void;
  setShape(name: string): void;
  setPaused(paused: boolean): void;
  setCatOptions(options: Record<string, unknown>): void;
  twitchEar(which?: "left" | "right" | "both" | "random"): void;
  pet(): void;
  bounceOnce(): void;
  _paint(time: number): void;
  destroy(): void;
}

export class GrokCharacter extends Character {}
