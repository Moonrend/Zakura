export class Character {
  constructor(svg: SVGSVGElement, options: Record<string, unknown>);
  setState(state: string, options?: {resetEyes: boolean}): void;
  _paint(time: number): void;
  destroy(): void;
}
