import assert from "node:assert/strict";
import test from "node:test";
import { invalidateApiCache } from "./api.ts";
import { SPACE_SUBNAV } from "./space-subnav.ts";
import {
  fetchSpaceApprovals,
  saveSpaceApprovals,
  saveSpaceProviders,
} from "./spaces.ts";
import {
  listSpaceSkills,
  parseSkillBody,
  readSpaceSkillFile,
  setSpaceSkillEnabled,
} from "./skills.ts";

test("SPACE_SUBNAV exposes the 5 consolidated Space settings sections", () => {
  assert.deepEqual(
    SPACE_SUBNAV.map((item) => item.href),
    ["computer", "mcp", "skills", "approvals", "connect"],
  );
  assert.deepEqual(
    SPACE_SUBNAV.map((item) => item.label),
    ["工作区", "工具", "技能", "审批", "接入"],
  );
});

test("fetchSpaceApprovals and saveSpaceApprovals normalize unified SpaceToolApprovalConfig", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });
    return Response.json({
      policy: "ai",
      scope: "risky",
      autoAllowReadOnly: true,
      safeTools: ["mcp__docs__search"],
      dangerousTools: ["Bash(git push*)"],
      aiGate: { provider: "jev", routeId: "route-1", routeAlias: "jev-latest" },
    });
  });

  const loaded = await fetchSpaceApprovals("sp-1");
  assert.equal(loaded.policy, "ai");
  assert.equal(loaded.scope, "risky");
  assert.deepEqual(loaded.safeTools, ["mcp__docs__search"]);
  assert.deepEqual(loaded.dangerousTools, ["Bash(git push*)"]);
  assert.equal(loaded.aiGate?.routeId, "route-1");

  const saved = await saveSpaceApprovals("sp-1", { policy: "ai" });
  assert.equal(saved.policy, "ai");
  assert.equal(calls.length, 2);
  assert.equal(calls[0]?.url, "/api/spaces/sp-1/approvals");
  assert.equal(calls[0]?.method, "GET");
  assert.equal(calls[1]?.method, "PUT");
  assert.deepEqual(calls[1]?.body, { policy: "ai" });
});

test("saveSpaceProviders accepts web enabled toggle without mcp payload", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  let sentBody: unknown;
  t.mock.method(globalThis, "fetch", async (_input: string | URL | Request, init?: RequestInit) => {
    sentBody = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    return Response.json({
      web: {
        enabled: false,
        searchConfigured: true,
        fetchConfigured: true,
        defaultEngine: "auto",
        defaultBackend: "auto",
      },
      mcp: { mode: "all", exposeWorkspaceFs: true, instances: [] },
    });
  });

  const res = await saveSpaceProviders("sp-1", { web: { enabled: false } });
  assert.deepEqual(sentBody, { web: { enabled: false } });
  assert.equal(res.web?.enabled, false);
});

test("Space skills helpers list, toggle enabled, and read SKILL.md", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/file?path=SKILL.md")) {
      return Response.json({
        path: "SKILL.md",
        content: "---\nname: demo\ndescription: Demo skill\n---\n\n# Demo Body\n",
      });
    }
    if (method === "PATCH") {
      return Response.json({ skill: { id: "sk-1", name: "demo", enabled: false } });
    }
    return Response.json({
      skills: [{ id: "sk-1", name: "demo", enabled: true }],
      unregistered: ["local-skill"],
    });
  });

  const list = await listSpaceSkills("sp-1");
  assert.equal(list.skills.length, 1);
  assert.equal(list.skills[0]?.enabled, true);
  assert.deepEqual(list.unregistered, ["local-skill"]);

  const toggled = await setSpaceSkillEnabled("sp-1", "sk-1", false);
  assert.equal(toggled?.enabled, false);
  assert.equal(calls[1]?.url, "/api/spaces/sp-1/skills/sk-1");
  assert.equal(calls[1]?.method, "PATCH");
  assert.deepEqual(calls[1]?.body, { enabled: false });

  const file = await readSpaceSkillFile("sp-1", "sk-1");
  assert.equal(parseSkillBody(file.content), "# Demo Body\n");
});
