type Target = { id: string; spaceId?: string };

// The inbox and the session load independently. Neither an old permission nor
// the last selected DM behind a group is enough to enable the editor.
export function botEditTarget({
  agent,
  conversationId,
  spaceId,
  managedSpace,
  bots,
  group,
  gateway,
}: {
  agent: Target | null;
  conversationId: string | null;
  spaceId: string | null;
  managedSpace: string | null;
  bots: readonly Target[];
  group: boolean;
  gateway: boolean;
}): string | null {
  if (!agent || group || gateway || !spaceId || managedSpace !== spaceId) return null;
  if (agent.id !== conversationId || agent.spaceId !== spaceId) return null;
  return bots.some((bot) => bot.id === agent.id && bot.spaceId === spaceId) ? agent.id : null;
}
