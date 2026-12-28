import assert from "node:assert/strict";
import test from "node:test";
import { botEditTarget } from "../components/chat/bot-edit-target";

const agent = { id: "bot-a", spaceId: "space-a" };
const dm = {
  agent,
  conversationId: agent.id,
  spaceId: agent.spaceId,
  managedSpace: agent.spaceId,
  bots: [agent],
  group: false,
  gateway: false,
};

test("only an authorized DM with matching inbox and conversation can edit", () => {
  assert.equal(botEditTarget(dm), agent.id);
  for (const change of [
    { agent: null },
    { conversationId: null },
    { conversationId: "bot-b" },
    { group: true },
    { gateway: true },
    { managedSpace: null },
    { bots: [] },
    { bots: [{ ...agent, spaceId: "space-b" }] },
    { managedSpace: "space-b" },
    { spaceId: "space-b", managedSpace: "space-b", bots: [{ ...agent, spaceId: "space-b" }] },
  ]) {
    assert.equal(botEditTarget({ ...dm, ...change }), null, JSON.stringify(change));
  }
});
