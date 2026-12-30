import assert from "node:assert/strict";
import test from "node:test";
import { channelCountsByPlatform, defaultChannelName, duplicateBotMessage, sharedBotWarning } from "./remote-channels";

test("the first connection of a platform is named after the platform", () => {
  assert.equal(defaultChannelName("telegram", "Telegram", []), "Telegram");
  assert.equal(defaultChannelName("telegram", "Telegram", [{ platform: "slack", label: "Slack" }]), "Telegram");
  assert.equal(defaultChannelName("telegram", "", []), "telegram");
});

test("later connections are numbered and skip names in use", () => {
  assert.equal(defaultChannelName("telegram", "Telegram", [{ platform: "telegram", label: "Telegram" }]), "Telegram 2");
  assert.equal(defaultChannelName("telegram", "Telegram", [{ platform: "telegram", label: "客服机器人" }]), "Telegram 2");
  assert.equal(
    defaultChannelName("telegram", "Telegram", [
      { platform: "telegram", label: "Telegram" },
      { platform: "telegram", label: "Telegram 3" },
    ]),
    "Telegram 4",
  );
  assert.equal(
    defaultChannelName("telegram", "Telegram", [
      { platform: "telegram", label: "Telegram" },
      { platform: "slack", label: "Telegram 2" },
    ]),
    "Telegram 3",
  );
});

test("counts and duplicate messages", () => {
  const counts = channelCountsByPlatform([
    { platform: "telegram" },
    { platform: "Telegram" },
    { platform: "slack" },
  ]);
  assert.equal(counts.get("telegram"), 2);
  assert.equal(counts.get("slack"), 1);
  assert.equal(counts.get("discord"), undefined);
  assert.equal(duplicateBotMessage("Telegram"), "这个机器人已在「Telegram」中连接，同一个机器人只能连接一次。");
  assert.equal(duplicateBotMessage(""), "这个机器人已经连接过了，同一个机器人只能连接一次。");
});

test("shared-bot warning names the other connection", () => {
  assert.equal(sharedBotWarning("Telegram"), "和「Telegram」使用同一个机器人，只有一个能收到消息。");
  assert.equal(sharedBotWarning(" "), "和「另一个连接」使用同一个机器人，只有一个能收到消息。");
});
