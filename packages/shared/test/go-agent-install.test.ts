import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { buildGoAgentInstall } from "../src/runner.js";

const opts = {
  publicBaseUrl: "https://preview.example/",
  nodeId: "n1",
  token: "rnr_abc",
  kind: "computer",
} as const;

describe("buildGoAgentInstall", () => {
  it("keeps credentials out of commands and URLs and rejects redirects", () => {
    const { installToken, ...got } = buildGoAgentInstall(opts);
    assert.equal(installToken, opts.token);
    assert.equal(got.nodeId, opts.nodeId);
    assert.equal(got.installShUrl, "https://preview.example/api/runtime-nodes/n1/install.sh?kind=computer");
    assert.equal(got.installPs1Url, "https://preview.example/api/runtime-nodes/n1/install.ps1?kind=computer");
    for (const value of Object.values(got)) {
      assert.ok(!value.includes(opts.token));
      assert.doesNotMatch(value, /[?&]token=|--location|--insecure|SkipCertificateCheck/i);
    }
    assert.match(got.installPs1, /-MaximumRedirection 0/);
    assert.match(got.installPs1, /Authorization="Bearer \$RunnerInstallToken"/);
    assert.match(got.installPs1, /StatusCode -ne 200/);
    assert.match(got.installCurl, /Authorization: Bearer %s/);
    assert.match(got.installCurl, /--proto '=https'.*--header @-/);
    assert.match(got.installCurl, /"\$status_code" = 200/);
  });

  it("embeds one short-lived grant in each one-line command, never in a URL", () => {
    const token = `ins_123_${"a".repeat(43)}`;
    const pkg = buildGoAgentInstall({ ...opts, token });
    for (const cmd of [pkg.installCurl, pkg.installPs1]) {
      assert.equal(cmd.split(token).length, 2);
      assert.doesNotMatch(cmd, /[\r\n]|Read-Host|\/dev\/tty|[?&]token=/);
    }
    assert.ok(!pkg.installShUrl.includes(token) && !pkg.installPs1Url.includes(token));
  });

  it("refuses HTTP even for localhost and rejects credentials or queries in the control URL", () => {
    for (const publicBaseUrl of ["http://localhost:8787", "https://user:pwd@example.test", "https://example.test?token=x", "https://example.test#fragment"]) {
      assert.throws(() => buildGoAgentInstall({ ...opts, publicBaseUrl }), /HTTPS/);
    }
    assert.throws(() => buildGoAgentInstall({ ...opts, token: "rnr_a\nX-Test: header" }), /token/);
  });
});
