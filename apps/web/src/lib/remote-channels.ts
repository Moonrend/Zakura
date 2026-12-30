export const DUPLICATE_BOT_CODE = "channel_duplicate_bot";

type NamedBinding = { id?: string; platform: string; label?: string | null };

/**
 * The name a new connection starts with: the platform name for the first one,
 * then 「Telegram 2」, 「Telegram 3」… skipping names already in use.
 */
export function defaultChannelName(
  platform: string,
  platformLabel: string,
  bindings: readonly NamedBinding[],
): string {
  const base = platformLabel.trim() || platform;
  const same = bindings.filter((b) => b.platform === platform);
  if (same.length === 0) return base;
  const taken = new Set(bindings.map((b) => (b.label ?? "").trim()).filter(Boolean));
  let n = Math.max(2, same.length + 1);
  while (taken.has(`${base} ${n}`)) n += 1;
  return `${base} ${n}`;
}

/** How many connections each platform has, for 「已添加 N 个」. */
export function channelCountsByPlatform(bindings: readonly NamedBinding[]): Map<string, number> {
  const counts = new Map<string, number>();
  for (const b of bindings) {
    const key = b.platform.toLowerCase();
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return counts;
}

/** The sentence shown when the server refuses a bot that another connection already uses. */
export function duplicateBotMessage(existingName?: string | null): string {
  const name = existingName?.trim();
  return name
    ? `这个机器人已在「${name}」中连接，同一个机器人只能连接一次。`
    : "这个机器人已经连接过了，同一个机器人只能连接一次。";
}

/** The note on an older connection pair that already shares one bot. */
export function sharedBotWarning(otherName: string): string {
  return `和「${otherName.trim() || "另一个连接"}」使用同一个机器人，只有一个能收到消息。`;
}
