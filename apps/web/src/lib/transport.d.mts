export function isLoopback(hostname: string): boolean;
export function stripForwardingHeaders(headers: Record<string, unknown>): void;
export function httpEndpoint(value: string, devHttp?: boolean): URL;
export function apiBase(value?: string | null, devHttp?: boolean): string;
