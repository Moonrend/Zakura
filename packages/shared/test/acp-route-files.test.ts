import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { acpGeneratedRuntimeFiles, acpRuntimeLayout } from "../src/acp-storage.js";
import { builtinAcpProfiles, parseAcpAgentSetup, resolveAcpLaunch } from "../src/acp.js";

const managed = { zakura_api_key: "gateway-key", zakura_base_url: "https://gw.invalid/v1/" };

test("Grok uses both TOML endpoint overrides; key launches replace empty configs", () => {
  const layout = acpRuntimeLayout("grok", "api_key", "test");
  assert.equal(layout.env.GROK_HOME, `${layout.env.HOME}/.grok`);
  const input = { layout, keyMode: "api_key" as const, routed: true, managed, gatewayModels: [{ id: "alias" }] };
  assert.deepEqual(acpGeneratedRuntimeFiles(input), [{
    dest: `${layout.env.HOME}/.grok/config.toml`,
    content: '[endpoints]\nxai_api_base_url = "https://gw.invalid/v1"\nmodels_base_url = "https://gw.invalid/v1"\n' +
      '\n[auth]\npreferred_method = "api_key"\n\n[models]\ndefault = "alias"\nsession_summary = "alias"\n',
  }]);
  const grok = builtinAcpProfiles().find((p) => p.id === "grok")!;
  assert.equal(resolveAcpLaunch(grok, parseAcpAgentSetup(grok.id, { enabled: true, setupMode: "api_key", modelProvider: "zakura", managed })).env.GROK_TITLE_REFRESH, "0");
  assert.throws(() => acpGeneratedRuntimeFiles({ ...input, gatewayModels: [] }), /model/);
  assert.throws(() => acpGeneratedRuntimeFiles({ ...input, managed: {} }), /base URL/);
  for (const id of ["grok", "codex"]) {
    const files = acpGeneratedRuntimeFiles({
      layout: acpRuntimeLayout(id, "api_key", "test"), keyMode: "api_key", routed: false, managed: { api_key: "native" },
    });
    assert.equal(files.find((f) => f.dest.endsWith("/config.toml"))?.content.trim(), "");
    if (id === "codex") assert.match(files.find((f) => f.dest.endsWith("/auth.json"))!.content, /native/);
  }
});

test("Kimi routes gateway aliases through an isolated share directory only", () => {
  const layout = acpRuntimeLayout("kimi-code", "api_key", "test");
  const input = {
    layout, keyMode: "api_key" as const, routed: true, managed, preferredModel: "zakura/b",
    gatewayModels: [{ id: "a" }, { id: "b", contextLimit: 32768 }],
  };
  const dir = `${layout.env.HOME}/.zakura/kimi`;
  assert.equal(layout.env.KIMI_SHARE_DIR, dir);
  // Compare both files byte for byte against the same fixtures as TestACPLaunchKimiRouteFiles.
  const samples = new URL("../../../apps/server/internal/runtime/testdata/", import.meta.url);
  const expected = [
    { dest: `${dir}/config.toml`, content: readFileSync(new URL("kimi-route.toml", samples), "utf8") },
    { dest: `${dir}/credentials/kimi-code.json`, content: readFileSync(new URL("kimi-route-marker.json", samples), "utf8") },
  ];
  for (const preferredModel of ["zakura/b", "openai-compatible/b"]) {
    assert.deepEqual(acpGeneratedRuntimeFiles({ ...input, preferredModel }), expected);
  }
  const [exact] = acpGeneratedRuntimeFiles({ ...input, gatewayModels: [{ id: "zakura/b" }] });
  assert.ok(exact?.content.startsWith('default_model = "zakura/zakura/b"'));
  const [escaped] = acpGeneratedRuntimeFiles({ ...input, managed: { ...managed, model: 'name"\n[unexpected]' } });
  assert.ok(escaped?.content.includes('name\\"\\n[unexpected]'));
  assert.throws(() => acpGeneratedRuntimeFiles({ ...input, gatewayModels: [], preferredModel: "" }), /model/);
  for (const keyMode of ["self", "oauth"] as const) {
    const native = acpRuntimeLayout("kimi-code", keyMode, "test");
    assert.equal(native.env.KIMI_SHARE_DIR, undefined);
    assert.deepEqual(acpGeneratedRuntimeFiles({ ...input, layout: native, keyMode, routed: false }), []);
  }
});

test("managed Claude launches select exactly one credential source", () => {
  const p = builtinAcpProfiles().find((profile) => profile.id === "claude-code")!;
  const env = (setupMode: string, base_url: string) => resolveAcpLaunch(p, parseAcpAgentSetup(p.id, {
    enabled: true, setupMode, modelProvider: "native",
    env: { CLAUDE_CODE_OAUTH_TOKEN: "stale", ANTHROPIC_API_KEY: "other", SSL_CERT_FILE: "/ca", HOME: "/other" },
    managed: { api_key: "key", oauth_token: "oauth", base_url },
  })).env;
  assert.deepEqual(env("api_key", ""), { ANTHROPIC_API_KEY: "key", SSL_CERT_FILE: "/ca" });
  assert.deepEqual(env("api_key", "https://proxy.invalid"), {
    ANTHROPIC_AUTH_TOKEN: "key", ANTHROPIC_BASE_URL: "https://proxy.invalid", SSL_CERT_FILE: "/ca",
  });
  assert.deepEqual(env("oauth", ""), { CLAUDE_CODE_OAUTH_TOKEN: "oauth", SSL_CERT_FILE: "/ca" });
});
