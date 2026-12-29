import { Agent, Cursor } from "@cursor/sdk";
import { readFileSync } from "node:fs";

const write = (value) => process.stdout.write(JSON.stringify(value) + "\n");
try {
  if (process.argv[2] === "login") {
    const { apiKey, apiKeyExpiresAtMs } = await Cursor.auth.login({
      openBrowser: false, store: null, apiKeyName: "Zakura", onLoginUrl: url => write({ url }),
    });
    write({ apiKey, apiKeyExpiresAtMs });
  } else if (process.argv[2] === "models") {
    write(await Cursor.models.list({ apiKey: readFileSync(0, "utf8") }));
  } else if (process.argv[2] === "prompt") {
    const { apiKey, model, text } = JSON.parse(readFileSync(0, "utf8"));
    const result = await Agent.prompt(text, {
      apiKey, model: { id: model }, tools: [], local: { cwd: process.cwd() },
    });
    if (result.status !== "finished") throw new Error("Cursor request failed");
    write({ text: result.result, usage: result.usage });
  } else process.exitCode = 1;
} catch {
  process.exitCode = 1;
}
