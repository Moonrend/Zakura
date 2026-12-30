import assert from "node:assert/strict";
import test from "node:test";
import {
  elicitationAnswerError,
  elicitationFields,
  elicitationUrlView,
  initialElicitationValues,
  splitCodedError,
  validateElicitation,
} from "./mcp-elicitation";
import { ApiError } from "./api";

const schema = {
  type: "object",
  properties: {
    name: { type: "string", title: "名称", minLength: 2 },
    email: { type: "string", format: "email" },
    count: { type: "integer", minimum: 1, maximum: 5, default: 2 },
    plan: { type: "string", enum: ["a", "b"], enumNames: ["A 方案", "B 方案"] },
    agree: { type: "boolean", default: true },
    nested: { type: "object" },
  },
  required: ["name", "count"],
};

test("the flat schema becomes form fields; nested properties are skipped", () => {
  const fields = elicitationFields(schema);
  assert.deepEqual(fields.map((f) => f.id), ["name", "email", "count", "plan", "agree"]);
  assert.equal(fields[0]!.title, "名称");
  assert.equal(fields[0]!.required, true);
  assert.deepEqual(fields[3]!.options, [{ value: "a", label: "A 方案" }, { value: "b", label: "B 方案" }]);
  assert.deepEqual(initialElicitationValues(fields), { name: "", email: "", count: "2", plan: "", agree: true });
});

test("validation types the content and explains each problem", () => {
  const fields = elicitationFields(schema);
  const bad = validateElicitation(fields, { name: "x", email: "nope", count: "9", plan: "c", agree: false });
  assert.deepEqual(Object.keys(bad.errors).sort(), ["count", "email", "name", "plan"]);
  assert.equal(bad.errors.count, "不能大于 5");
  const good = validateElicitation(fields, { name: "小禾", email: "a@b.co", count: "3", plan: "b", agree: true });
  assert.deepEqual(good.errors, {});
  assert.deepEqual(good.content, { name: "小禾", email: "a@b.co", count: 3, plan: "b", agree: true });
  assert.equal(validateElicitation(fields, { count: "" }).errors.count, "请填写这一项");
});

test("URL mode splits around the host and warns on punycode", () => {
  const plain = elicitationUrlView("https://auth.example.com/login?x=1", "auth.example.com");
  assert.equal(plain.before, "https://");
  assert.equal(plain.host, "auth.example.com");
  assert.equal(plain.after, "/login?x=1");
  assert.equal(plain.punycode, false);
  assert.equal(plain.https, true);
  assert.equal(elicitationUrlView("https://xn--pple-43d.com/", "xn--pple-43d.com").punycode, true);
  assert.equal(elicitationUrlView("javascript:alert(1)").valid, false);
  assert.equal(elicitationUrlView("not a url").valid, false);
});

test("coded error text keeps the code for the tooltip", () => {
  assert.deepEqual(splitCodedError("mcp_timeout: 工具调用超时"), { code: "mcp_timeout", message: "工具调用超时" });
  assert.deepEqual(splitCodedError("普通的错误"), { code: "", message: "普通的错误" });
  assert.deepEqual(splitCodedError("Error: something"), { code: "", message: "Error: something" });
});

test("answer failures read as Chinese", () => {
  assert.equal(elicitationAnswerError(new ApiError("gone", 409, {})), "这个请求已过期或已有回答");
  assert.equal(elicitationAnswerError(new ApiError("invalid_content: 邮箱格式不正确", 400, {})), "邮箱格式不正确");
  assert.equal(elicitationAnswerError(new Error("boom")), "提交失败，请重试");
});
