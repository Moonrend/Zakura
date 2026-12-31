import assert from "node:assert/strict";
import test from "node:test";
import { decodeBytes, isByteArray, parseByteTerminalResult } from "./terminal-bytes";

const bytes = (text: string) => Array.from(new TextEncoder().encode(text));

test("valid UTF-8 byte output decodes with its command and exit code", () => {
  const result = parseByteTerminalResult(JSON.stringify({ command: "oci --version", exit_code: 127, output: bytes("OCI not found\n") }));
  assert.deepEqual(result, { command: "oci --version", exitCode: 127, output: "OCI not found\n" });
});

test("multi-byte CJK sequences decode", () => {
  assert.equal(decodeBytes(bytes("构建完成：成功")), "构建完成：成功");
  const result = parseByteTerminalResult(JSON.stringify({ output_for_prompt: bytes("你好") }));
  assert.equal(result?.output, "你好");
});

test("invalid bytes decode lossily", () => {
  assert.equal(decodeBytes([0x61, 0xff, 0x62]), "a\uFFFDb");
  assert.equal(decodeBytes([0xe4, 0xbd]), "\uFFFD");
});

test("number arrays that aren't bytes, and other results, stay untouched", () => {
  assert.equal(isByteArray([1, 2, 300]), false);
  assert.equal(isByteArray([1.5, 2]), false);
  assert.equal(isByteArray([-1]), false);
  assert.equal(isByteArray([]), false);
  assert.equal(parseByteTerminalResult(JSON.stringify({ output: [72, 256] })), null);
  assert.equal(parseByteTerminalResult(JSON.stringify({ output: "plain text" })), null);
  assert.equal(parseByteTerminalResult("not json"), null);
});
