export class Character {
  constructor(svg: SVGSVGElement, options: Record<string, unknown>);
  setState(state: string, options?: {resetEyes: boolean}): void;
  setInk(flat: string | null): void;
  setEyeColor(color: string | null): void;
  setShape(name: string): void;
  _paint(time: number): void;
  destroy(): void;
}
