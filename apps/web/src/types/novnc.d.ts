declare module "@novnc/novnc" {
  export interface RFBOptions {
    credentials?: {
      username?: string;
      password?: string;
      target?: string;
    };
  }
  export default class RFB {
    constructor(target: HTMLElement, url: string, options?: RFBOptions);
    scaleViewport: boolean;
    resizeSession: boolean;
    addEventListener(type: string, listener: (event: Event) => void): void;
    disconnect(): void;
  }
}

declare module "@novnc/novnc/core/rfb" {
  export interface RFBOptions {
    credentials?: {
      username?: string;
      password?: string;
      target?: string;
    };
  }
  export default class RFB {
    constructor(target: HTMLElement, url: string, options?: RFBOptions);
    scaleViewport: boolean;
    resizeSession: boolean;
    addEventListener(type: string, listener: (event: Event) => void): void;
    disconnect(): void;
  }
}
