import assert from "node:assert/strict";
import test from "node:test";
import {
  isLocalOrPrivateHost,
  isLocalOrPrivateUrl,
  isSaaSEdition,
  validateSaaSEndpointUrl,
  validateSaaSSSHHost,
} from "./saas-policy";

test("isSaaSEdition detects saas edition and multiTenant flag", () => {
  assert.equal(isSaaSEdition(null), false);
  assert.equal(isSaaSEdition({ edition: "oss", multiTenant: false }), false);
  assert.equal(isSaaSEdition({ edition: "saas", multiTenant: false }), true);
  assert.equal(isSaaSEdition({ edition: "SAAS" }), true);
  assert.equal(isSaaSEdition({ edition: "oss", multiTenant: true }), true);
});

test("isLocalOrPrivateHost blocks loopback, docker internal, mDNS, and RFC1918/link-local IPs", () => {
  for (const blocked of [
    "localhost",
    "api.localhost",
    "127.0.0.1",
    "127.0.1.1",
    "0.0.0.0",
    "::1",
    "[::1]",
    "fe80::1",
    "fd00::1234",
    "host.docker.internal",
    "gateway.docker.internal",
    "my-mac.local",
    "redis.internal",
    "10.0.0.5",
    "172.16.0.1",
    "172.31.255.9",
    "192.168.1.100",
    "100.64.1.2",
    "169.254.169.254",
  ]) {
    assert.equal(
      isLocalOrPrivateHost(blocked),
      true,
      `expected ${blocked} to be blocked`,
    );
  }

  for (const allowed of [
    "api.openai.com",
    "api.deepseek.com",
    "openrouter.ai",
    "8.8.8.8",
    "172.15.0.1",
    "172.32.0.1",
  ]) {
    assert.equal(
      isLocalOrPrivateHost(allowed),
      false,
      `expected ${allowed} to be allowed`,
    );
  }
});

test("validateSaaSEndpointUrl and validateSaaSSSHHost enforce only in SaaS mode", () => {
  assert.equal(
    validateSaaSEndpointUrl("http://127.0.0.1:11434/v1", false),
    null,
  );
  assert.equal(
    validateSaaSEndpointUrl("http://127.0.0.1:11434/v1", true),
    "SaaS 模式禁止连接本地或内网地址",
  );
  assert.equal(
    validateSaaSEndpointUrl("file:///etc/passwd", true),
    "SaaS 模式仅支持 HTTP(S) 远程服务地址",
  );
  assert.equal(
    validateSaaSEndpointUrl("https://api.openai.com/v1", true),
    null,
  );
  assert.equal(isLocalOrPrivateUrl("http://host.docker.internal:11434/v1"), true);

  assert.equal(validateSaaSSSHHost("10.0.0.5", false), null);
  assert.equal(
    validateSaaSSSHHost("10.0.0.5", true),
    "SaaS 模式禁止连接本地或内网 SSH 主机",
  );
  assert.equal(validateSaaSSSHHost("vm.example.com", true), null);
});
