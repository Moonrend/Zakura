import assert from "node:assert/strict";
import test from "node:test";
import { safeConnectionText, safeToolPayload } from "./connection-text.ts";

test("connection errors keep the action and host but not credentials", () => {
  const detail = safeConnectionText(new Error([
    "401 https://user:private@service.example/api?key=private#private",
    "Authorization: Bearer private",
    "Cookie: a=private; b=private",
    "--token private --password private",
    "tskey-auth-private",
    "-----BEGIN OPENSSH PRIVATE KEY-----\nprivate\n-----END OPENSSH PRIVATE KEY-----",
    "Please retry: known-value",
  ].join("\n")), ["known-value"]);
  assert.doesNotMatch(detail, /private|known-value/i);
  assert.match(detail, /401 https:\/\/service.example\/api/);
  assert.match(detail, /Please retry/);
});

test("tool arguments keep their structure and ordinary values after masking", () => {
  const detail = safeToolPayload(JSON.stringify({
    query: "报告", limit: 10, tokenCount: 18,
    nested: [{ apiKey: "private", access_token: "private", Authorization: "Bearer private" }],
    private_key: "private", error: "请求失败，password=private",
  }));
  assert.doesNotMatch(detail, /"private"|=private/);
  const parsed = JSON.parse(detail);
  assert.equal(parsed.query, "报告");
  assert.equal(parsed.limit, 10);
  assert.equal(parsed.tokenCount, 18);
  assert.equal(parsed.nested[0].apiKey, "••••");
  assert.equal(safeToolPayload("找不到文件"), "找不到文件");
});
