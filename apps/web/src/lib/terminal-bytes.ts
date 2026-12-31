// Some external ACP agents (Grok Build) return a terminal result as JSON
// whose `output` / `output_for_prompt` is an array of byte values. These
// helpers recognize that shape and decode it for the tool card.

/** True for a non-empty array whose items are all integers 0–255. */
export function isByteArray(value: unknown): value is number[] {
  if (!Array.isArray(value) || value.length === 0) return false;
  for (const item of value) {
    if (typeof item !== "number" || !Number.isInteger(item) || item < 0 || item > 255) return false;
  }
  return true;
}

/** UTF-8 text of a byte array; invalid sequences become U+FFFD (lossy). */
export function decodeBytes(bytes: number[]): string {
  return new TextDecoder("utf-8", { fatal: false }).decode(Uint8Array.from(bytes));
}

export type ByteTerminalResult = { command?: string; exitCode?: number; output: string };

/**
 * A terminal result with byte-array output, decoded; null for anything else
 * (plain text, other JSON, number arrays that aren't bytes).
 */
export function parseByteTerminalResult(text: string | undefined): ByteTerminalResult | null {
  if (!text || text[0] !== "{") return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return null;
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
  const value = parsed as Record<string, unknown>;
  const bytes = isByteArray(value.output) ? value.output : isByteArray(value.output_for_prompt) ? value.output_for_prompt : null;
  if (!bytes) return null;
  const exit = value.exit_code ?? value.exitCode;
  return {
    ...(typeof value.command === "string" && value.command ? { command: value.command } : {}),
    ...(typeof exit === "number" && Number.isInteger(exit) ? { exitCode: exit } : {}),
    output: decodeBytes(bytes),
  };
}
