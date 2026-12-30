import assert from "node:assert/strict";
import { register } from "node:module";
import test from "node:test";

register("data:text/javascript," + encodeURIComponent(`
  export function load(url, context, nextLoad) {
    return url.endsWith('.css') ? { shortCircuit: true, format: 'module', source: '' } : nextLoad(url, context);
  }
`));
const { parseMcpToolResult } = await import("@/components/chat/mcp-tool-result");

test("an MCP CallToolResult splits into text, structured output and resource links", () => {
  const raw = JSON.stringify({
    content: [
      { type: "text", text: "找到 2 个文件" },
      { type: "resource_link", uri: "zakura-mcp://inst/abc", name: "report.md", mimeType: "text/markdown" },
      { type: "resource", resource: { uri: "https://example.com/a", text: "inline" } },
    ],
    structuredContent: { count: 2 },
  });
  const result = parseMcpToolResult(raw);
  assert.ok(result);
  assert.deepEqual(result.texts, ["找到 2 个文件"]);
  assert.equal(result.structured, JSON.stringify({ count: 2 }, null, 2));
  assert.deepEqual(result.links.map((l) => l.uri), ["zakura-mcp://inst/abc", "https://example.com/a"]);
  assert.equal(result.links[1]?.text, "inline");
  assert.equal(result.isError, false);
});

test("structured output mirrored in the text block is shown once", () => {
  const result = parseMcpToolResult(JSON.stringify({ content: [{ type: "text", text: "{\"ok\":true}" }], structuredContent: { ok: true } }));
  assert.deepEqual(result?.texts, []);
});

test("plain text and non-MCP JSON keep the generic rendering", () => {
  assert.equal(parseMcpToolResult("done"), null);
  assert.equal(parseMcpToolResult(JSON.stringify({ ok: true })), null);
});
