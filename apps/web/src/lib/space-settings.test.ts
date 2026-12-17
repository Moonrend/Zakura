import assert from "node:assert/strict";
import test from "node:test";
import { invalidateApiCache } from "./api.ts";
import { SPACE_SUBNAV } from "./space-subnav.ts";
import {
  CATEGORY_ALLOWED_SCOPES,
  coerceScopeForCategory,
  isCuratedMcpInstalled,
  isMcpInstance,
  isStdioMcp,
  listAgentMcpInstances,
  listMcpInstances,
  listSpaceMcpInstances,
  listTenantMcpInstances,
  mcpStatusLabel,
  parsePluginScope,
  resolveMcpEndpoint,
  resolveMcpInstallScope,
  serializePluginScope,
  setAgentMcpEnabled,
  setSpaceMcpEnabled,
} from "./plugins.ts";
import {
  fetchSpaceApprovals,
  saveSpaceApprovals,
  saveSpaceProviders,
} from "./spaces.ts";
import {
  deleteAgentSkill,
  installSkill,
  listAgentSkills,
  listGlobalSkills,
  listSpaceSkills,
  parseSkillBody,
  readAgentSkillFile,
  readSpaceSkillFile,
  resolveSkillSource,
  searchSkills,
  setAgentSkillEnabled,
  setGlobalSkillEnabled,
  setSpaceSkillEnabled,
} from "./skills.ts";

test("SPACE_SUBNAV exposes the 4 consolidated Space settings sections with unified plugins", () => {
  assert.deepEqual(
    SPACE_SUBNAV.map((item) => item.href),
    ["plugins", "computer", "approvals", "connect"],
  );
  assert.deepEqual(
    SPACE_SUBNAV.map((item) => item.label),
    ["插件", "工作区", "审批", "接入"],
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

test("saveSpaceProviders sends memory enabled toggle", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  let sentUrl = "";
  let sentBody: unknown;
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    sentUrl = String(input);
    sentBody = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    return Response.json({
      memory: {
        enabled: false,
        configured: true,
        defaultProviderName: "Zakura Memory",
      },
      mcp: { mode: "all", exposeWorkspaceFs: true, instances: [] },
    });
  });

  const res = await saveSpaceProviders("sp-1", { memory: { enabled: false } });
  assert.equal(sentUrl, "/api/spaces/sp-1/providers");
  assert.deepEqual(sentBody, { memory: { enabled: false } });
  assert.equal(res.memory?.enabled, false);
});

test("installSkill posts Space-scoped skill install payload", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  let sentUrl = "";
  let sentBody: unknown;
  t.mock.method(globalThis, "fetch", async (input: string | URL | Request, init?: RequestInit) => {
    sentUrl = String(input);
    sentBody = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    return Response.json({
      skills: [{ id: "sk-1", name: "frontend-design", enabled: true }],
      warnings: [],
    });
  });

  const res = await installSkill({
    spaceId: "sp-1",
    source: "vercel-labs/agent-skills",
    names: ["frontend-design"],
  });
  assert.equal(sentUrl, "/api/spaces/sp-1/skills/install");
  assert.deepEqual(sentBody, {
    source: "vercel-labs/agent-skills",
    names: ["frontend-design"],
  });
  assert.equal(res.skills.length, 1);
  assert.deepEqual(res.installs ?? [], []);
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

test("Scoped plugin helpers parse scopes and support tenant-global skill installation", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  assert.deepEqual(parsePluginScope(null), { kind: "tenant" });
  assert.deepEqual(parsePluginScope("tenant"), { kind: "tenant" });
  assert.deepEqual(parsePluginScope("space:sp-42"), {
    kind: "space",
    spaceId: "sp-42",
  });
  assert.equal(serializePluginScope({ kind: "tenant" }), "tenant");
  assert.equal(
    serializePluginScope({ kind: "space", spaceId: "sp-42" }),
    "space:sp-42",
  );
  assert.equal(
    resolveMcpInstallScope({
      id: "m1",
      name: "GitHub",
      slug: "github",
      providerId: "generic-mcp",
      status: "running",
      installScope: "tenant",
    }),
    "tenant",
  );
  assert.equal(
    resolveMcpInstallScope({
      id: "m2",
      name: "Local",
      slug: "local",
      providerId: "stdio-mcp",
      status: "running",
      ownerSpaceId: "sp-1",
    }),
    "space",
  );

  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  t.mock.method(
    globalThis,
    "fetch",
    async (input: string | URL | Request, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ url, method, body });

      if (url === "/api/skills/install" && method === "POST") {
        return Response.json({
          skills: [
            {
              id: "sk-global",
              name: "react-best-practices",
              enabled: true,
              globalInstalled: true,
              installScope: "tenant",
            },
          ],
          warnings: [],
        });
      }
      if (url === "/api/skills?installed=1" && method === "GET") {
        return Response.json({
          skills: [
            {
              id: "sk-global",
              name: "react-best-practices",
              enabled: true,
              globalInstalled: true,
              installScope: "tenant",
            },
          ],
        });
      }
      return Response.json({
        skill: {
          id: "sk-global",
          name: "react-best-practices",
          enabled: false,
          globalInstalled: true,
          installScope: "tenant",
        },
      });
    },
  );

  const installed = await installSkill({
    scope: "tenant",
    source: "vercel-labs/agent-skills",
    names: ["react-best-practices"],
  });
  assert.equal(installed.skills[0]?.installScope, "tenant");
  assert.equal(calls[0]?.url, "/api/skills/install");
  assert.deepEqual(calls[0]?.body, {
    scope: "tenant",
    source: "vercel-labs/agent-skills",
    names: ["react-best-practices"],
  });

  const globals = await listGlobalSkills();
  assert.equal(globals.length, 1);
  assert.equal(globals[0]?.globalInstalled, true);

  const toggled = await setGlobalSkillEnabled("sk-global", false);
  assert.equal(toggled?.enabled, false);
  assert.equal(calls[2]?.url, "/api/skills/sk-global");
  assert.equal(calls[2]?.method, "PATCH");
});

test("CATEGORY_ALLOWED_SCOPES enforces strict per-category allowed scopes", () => {
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.acp, ["space"]);
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.connectors, ["space", "agent"]);
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.web, ["tenant", "space"]);
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.all, ["tenant", "space", "agent"]);
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.skills, ["tenant", "space", "agent"]);
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.mcp, ["tenant", "space", "agent"]);
  assert.deepEqual(CATEGORY_ALLOWED_SCOPES.memory, ["tenant", "space", "agent"]);
});

test("coerceScopeForCategory deterministically coerces disallowed scopes across category transitions", () => {
  const spaces = [
    { id: "sp-alpha", isDefault: false },
    { id: "sp-default", isDefault: true },
    { id: "sp-qa", isDefault: false },
  ];
  const agents = [
    { id: "ag-9", spaceId: "sp-qa" },
    { id: "ag-2", spaceId: "sp-alpha" },
  ];

  // tenant -> acp coerces to default/fallback space (never stays tenant!)
  assert.deepEqual(
    coerceScopeForCategory({ kind: "tenant" }, "acp", spaces, agents),
    { kind: "space", spaceId: "sp-default" },
  );
  assert.deepEqual(
    coerceScopeForCategory({ kind: "tenant" }, "acp", spaces, agents, "sp-alpha"),
    { kind: "space", spaceId: "sp-alpha" },
  );
  // Even before spaces finish loading, acp never stays tenant
  assert.equal(
    coerceScopeForCategory({ kind: "tenant" }, "acp", [], []).kind,
    "space",
  );

  // agent -> acp coerces to that Agent's parent space
  assert.deepEqual(
    coerceScopeForCategory(
      { kind: "agent", agentId: "ag-9" },
      "acp",
      spaces,
      agents,
    ),
    { kind: "space", spaceId: "sp-qa" },
  );

  // tenant -> connectors coerces to space
  assert.deepEqual(
    coerceScopeForCategory({ kind: "tenant" }, "connectors", spaces, agents),
    { kind: "space", spaceId: "sp-default" },
  );

  // agent -> web coerces to that Agent's parent space
  assert.deepEqual(
    coerceScopeForCategory(
      { kind: "agent", agentId: "ag-9" },
      "web",
      spaces,
      agents,
    ),
    { kind: "space", spaceId: "sp-qa" },
  );

  // agent -> skills / mcp / connectors / memory / all stays agent!
  for (const cat of ["all", "skills", "mcp", "connectors", "memory"] as const) {
    assert.deepEqual(
      coerceScopeForCategory(
        { kind: "agent", agentId: "ag-9" },
        cat,
        spaces,
        agents,
      ),
      { kind: "agent", agentId: "ag-9" },
    );
  }
});

test("Agent scope parsing, skill installation, and MCP instance filtering work end-to-end", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  assert.deepEqual(parsePluginScope("agent:ag-9"), {
    kind: "agent",
    agentId: "ag-9",
  });
  assert.equal(
    serializePluginScope({ kind: "agent", agentId: "ag-9" }),
    "agent:ag-9",
  );
  assert.equal(
    resolveMcpInstallScope({
      id: "m-agent",
      name: "Agent Private MCP",
      slug: "agent-private",
      providerId: "stdio-mcp",
      status: "running",
      installScope: "agent",
      ownerAgentId: "ag-9",
    }),
    "agent",
  );

  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  t.mock.method(
    globalThis,
    "fetch",
    async (input: string | URL | Request, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ url, method, body });

      if (url === "/api/agents/ag-9/skills/install" && method === "POST") {
        return Response.json({
          skills: [
            {
              id: "sk-ag-1",
              name: "qa-playwright",
              enabled: true,
              installScope: "agent",
              ownerAgentId: "ag-9",
            },
          ],
          warnings: [],
        });
      }
      if (url === "/api/agents/ag-9/skills" && method === "GET") {
        return Response.json({
          skills: [
            {
              id: "sk-space-leak",
              name: "space-shared",
              enabled: true,
              installScope: "space",
            },
            {
              id: "sk-ag-1",
              name: "qa-playwright",
              enabled: true,
              installScope: "agent",
              ownerAgentId: "ag-9",
            },
          ],
        });
      }
      if (url === "/api/agents/ag-9/skills/sk-ag-1" && method === "PATCH") {
        return Response.json({
          skill: {
            id: "sk-ag-1",
            name: "qa-playwright",
            enabled: false,
            installScope: "agent",
            ownerAgentId: "ag-9",
          },
        });
      }
      if (
        url === "/api/agents/ag-9/skills/sk-ag-1/file?path=SKILL.md" &&
        method === "GET"
      ) {
        return Response.json({
          path: "SKILL.md",
          content: "---\nname: qa-playwright\n---\n\n# QA Skill\n",
        });
      }
      if (url === "/api/agents/ag-9/skills/sk-ag-1" && method === "DELETE") {
        return Response.json({ ok: true });
      }
      if (url === "/api/instances" && method === "GET") {
        return Response.json([
          {
            id: "mcp-global",
            name: "Linear",
            slug: "linear",
            providerId: "generic-mcp",
            status: "running",
            installScope: "tenant",
          },
          {
            id: "mcp-agent-private",
            name: "Private QA Stdio",
            slug: "private-qa",
            providerId: "stdio-mcp",
            status: "running",
            installScope: "agent",
            ownerAgentId: "ag-9",
          },
        ]);
      }
      if (url === "/api/agents/ag-9/mcp" && method === "GET") {
        return Response.json({
          agentId: "ag-9",
          spaceId: "sp-qa",
          instances: [
            {
              id: "mcp-global",
              name: "Linear",
              slug: "linear",
              providerId: "generic-mcp",
              status: "running",
              installScope: "tenant",
              enabled: true,
            },
            {
              id: "mcp-agent-private",
              name: "Private QA Stdio",
              slug: "private-qa",
              providerId: "stdio-mcp",
              status: "running",
              installScope: "agent",
              ownerAgentId: "ag-9",
              enabled: true,
            },
          ],
        });
      }
      if (url === "/api/agents/ag-9/mcp/mcp-global" && method === "PATCH") {
        return Response.json({ ok: true });
      }
      return Response.json({});
    },
  );

  const installRes = await installSkill({
    scope: "agent",
    agentId: "ag-9",
    source: "vercel-labs/agent-skills",
    names: ["qa-playwright"],
  });
  assert.equal(installRes.skills[0]?.installScope, "agent");
  assert.equal(calls[0]?.url, "/api/agents/ag-9/skills/install");
  assert.deepEqual(calls[0]?.body, {
    source: "vercel-labs/agent-skills",
    names: ["qa-playwright"],
  });

  const agSkills = await listAgentSkills("ag-9");
  assert.equal(agSkills.length, 1);
  assert.equal(agSkills[0]?.ownerAgentId, "ag-9");

  const patchedSkill = await setAgentSkillEnabled("ag-9", "sk-ag-1", false);
  assert.equal(patchedSkill?.enabled, false);

  const md = await readAgentSkillFile("ag-9", "sk-ag-1");
  assert.equal(parseSkillBody(md.content), "# QA Skill\n");

  await deleteAgentSkill("ag-9", "sk-ag-1");

  // Tenant/Space listMcpInstances filters out agent-owned private MCPs
  const publicMcps = await listMcpInstances();
  assert.deepEqual(
    publicMcps.map((i) => i.id),
    ["mcp-global"],
  );

  // Agent MCP endpoint filters strictly to Agent-owned MCPs (never leaking Tenant or Space MCPs)
  const agentMcps = await listAgentMcpInstances("ag-9");
  assert.equal(agentMcps.spaceId, "sp-qa");
  assert.deepEqual(
    agentMcps.instances.map((i) => i.id),
    ["mcp-agent-private"],
  );

  await setAgentMcpEnabled("ag-9", "mcp-global", false);
  const lastCall = calls.at(-1);
  assert.equal(lastCall?.url, "/api/agents/ag-9/mcp/mcp-global");
  assert.equal(lastCall?.method, "PATCH");
  assert.deepEqual(lastCall?.body, { enabled: false });
});

test("isMcpInstance and isStdioMcp recognize real custom-slug HTTP and Stdio MCPs and reject non-MCP instances", () => {
  const customSlugHttpMcp = {
    id: "1",
    name: "DeepWiki",
    slug: "deepwiki",
    providerId: "deepwiki",
    provider: null,
    type: "mcp",
    status: "running",
    config: { url: "https://mcp.deepwiki.com/mcp" },
  };
  const customSlugStdioMcp = {
    id: "2",
    name: "Filesystem",
    slug: "filesystem",
    providerId: "filesystem",
    provider: null,
    status: "running",
    config: { command: "npx", args: ["-y", "@modelcontextprotocol/server-filesystem", "/workspace"] },
  };
  const kindTypedStdioMcp = {
    id: "3",
    name: "Context7 Local",
    slug: "context7-local",
    providerId: "context7",
    provider: null,
    kind: "stdio" as const,
    status: "stopped",
  };
  const nonMcpConnector = {
    id: "4",
    name: "Slack Connector",
    slug: "slack",
    providerId: "slack",
    provider: { name: "Slack", category: "connector" },
    type: "connector",
    status: "running",
    config: { url: "https://hooks.slack.com/services/demo" },
  };
  const bareNonMcp = {
    id: "5",
    name: "Legacy Bot",
    slug: "legacy-bot",
    providerId: "discord-bot",
    provider: null,
    status: "running",
    config: {},
  };

  assert.equal(isMcpInstance(customSlugHttpMcp), true);
  assert.equal(isMcpInstance(customSlugStdioMcp), true);
  assert.equal(isMcpInstance(kindTypedStdioMcp), true);
  assert.equal(isMcpInstance(nonMcpConnector), false);
  assert.equal(isMcpInstance(bareNonMcp), false);

  assert.equal(isStdioMcp(customSlugHttpMcp), false);
  assert.equal(isStdioMcp(customSlugStdioMcp), true);
  assert.equal(isStdioMcp(kindTypedStdioMcp), true);

  assert.equal(mcpStatusLabel(customSlugHttpMcp), "已启用");
  assert.equal(mcpStatusLabel(customSlugStdioMcp), "运行中");
  assert.equal(mcpStatusLabel(kindTypedStdioMcp), "已停止");

  assert.equal(resolveMcpEndpoint(customSlugHttpMcp), "https://mcp.deepwiki.com/mcp");
  assert.equal(
    resolveMcpEndpoint(customSlugStdioMcp),
    "npx -y @modelcontextprotocol/server-filesystem /workspace",
  );
  assert.equal(resolveMcpInstallScope(customSlugStdioMcp), "space");
});

test("listTenantMcpInstances, listSpaceMcpInstances, and setSpaceMcpEnabled use unified symmetric scoped MCP endpoints", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  t.mock.method(
    globalThis,
    "fetch",
    async (input: string | URL | Request, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ url, method, body });

      if (url === "/api/mcp/instances" && method === "GET") {
        return Response.json({
          instances: [
            {
              id: "mcp-deepwiki",
              name: "DeepWiki",
              slug: "deepwiki",
              providerId: "deepwiki",
              provider: null,
              type: "mcp",
              kind: "http",
              status: "running",
              installScope: "tenant",
              config: { url: "https://mcp.deepwiki.com/mcp" },
            },
          ],
        });
      }
      if (url === "/api/spaces/sp-alpha/mcp" && method === "GET") {
        return Response.json({
          spaceId: "sp-alpha",
          instances: [
            {
              id: "mcp-deepwiki",
              name: "DeepWiki",
              slug: "deepwiki",
              providerId: "deepwiki",
              provider: null,
              type: "mcp",
              kind: "http",
              status: "running",
              installScope: "tenant",
              bound: false,
              enabled: false,
              config: { url: "https://mcp.deepwiki.com/mcp" },
            },
            {
              id: "mcp-fs",
              name: "Filesystem",
              slug: "filesystem",
              providerId: "filesystem",
              provider: null,
              type: "mcp",
              kind: "stdio",
              status: "running",
              installScope: "space",
              ownerSpaceId: "sp-alpha",
              bound: false,
              enabled: false,
              config: { command: "npx" },
            },
          ],
        });
      }
      if (url === "/api/spaces/sp-alpha/mcp/mcp-fs" && method === "PATCH") {
        return Response.json({ ok: true, enabled: false });
      }
      return Response.json({});
    },
  );

  const tenantMcps = await listTenantMcpInstances();
  assert.equal(tenantMcps.length, 1);
  assert.equal(tenantMcps[0]?.id, "mcp-deepwiki");
  assert.equal(calls[0]?.url, "/api/mcp/instances");
  assert.equal(calls[0]?.method, "GET");

  const spaceMcps = await listSpaceMcpInstances("sp-alpha");
  assert.equal(spaceMcps.length, 1);
  assert.deepEqual(
    spaceMcps.map((i) => ({ id: i.id, bound: i.bound, enabled: i.enabled })),
    [{ id: "mcp-fs", bound: false, enabled: false }],
  );
  assert.equal(calls[1]?.url, "/api/spaces/sp-alpha/mcp");
  assert.equal(calls[1]?.method, "GET");

  const deepwikiCurated = {
    id: "deepwiki",
    name: "DeepWiki",
    kind: "http" as const,
    auth: "none" as const,
    mcpUrl: "https://mcp.deepwiki.com/mcp",
    source: "curated" as const,
  };
  const stripeSpaceOwned = {
    id: "mcp-stripe",
    name: "Stripe",
    slug: "stripe",
    providerId: "stripe",
    provider: null,
    type: "mcp",
    kind: "http" as const,
    status: "running",
    installScope: "space" as const,
    ownerSpaceId: "sp-alpha",
    bound: false,
    enabled: false,
    config: { url: "https://mcp.stripe.com" },
  };
  const stripeCurated = {
    id: "stripe",
    name: "Stripe",
    kind: "http" as const,
    auth: "oauth" as const,
    mcpUrl: "https://mcp.stripe.com",
    source: "curated" as const,
  };

  // Strict per-scope installed markers: Tenant MCP is NOT marked installed in Space or Agent,
  // and Space MCP is ONLY marked installed in its owning Space (not in Tenant or Agent)!
  assert.equal(
    isCuratedMcpInstalled(deepwikiCurated, tenantMcps, { kind: "tenant" }),
    true,
  );
  assert.equal(
    isCuratedMcpInstalled(
      deepwikiCurated,
      tenantMcps,
      { kind: "space", spaceId: "sp-alpha" },
      new Set(),
    ),
    false,
  );
  assert.equal(
    isCuratedMcpInstalled(deepwikiCurated, tenantMcps, {
      kind: "agent",
      agentId: "ag-1",
    }),
    false,
  );
  assert.equal(
    isCuratedMcpInstalled(
      stripeCurated,
      [stripeSpaceOwned],
      { kind: "space", spaceId: "sp-alpha" },
      new Set(),
    ),
    true,
  );
  assert.equal(
    isCuratedMcpInstalled(stripeCurated, [stripeSpaceOwned], {
      kind: "agent",
      agentId: "ag-1",
    }),
    false,
  );
  assert.equal(
    isCuratedMcpInstalled(stripeCurated, [stripeSpaceOwned], {
      kind: "tenant",
    }),
    false,
  );

  await setSpaceMcpEnabled("sp-alpha", "mcp-fs", false);
  assert.equal(calls[2]?.url, "/api/spaces/sp-alpha/mcp/mcp-fs");
  assert.equal(calls[2]?.method, "PATCH");
  assert.deepEqual(calls[2]?.body, { enabled: false });
});

test("searchSkills and resolveSkillSource pass strict agentId or spaceId without cross-scope leakage", async (t) => {
  invalidateApiCache();
  t.after(() => invalidateApiCache());

  const calls: Array<{ url: string; method: string; body?: unknown }> = [];
  t.mock.method(
    globalThis,
    "fetch",
    async (input: string | URL | Request, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ url, method, body });
      if (url.includes("/search?")) {
        return Response.json({
          store: "curated",
          items: [],
          total: 0,
          offset: 0,
          limit: 12,
          hasMore: false,
        });
      }
      return Response.json({ source: {}, skills: [], warnings: [] });
    },
  );

  await searchSkills("", "curated", { agentId: "ag-77", spaceId: "sp-ignored", limit: 12 });
  assert.equal(calls[0]?.url, "/api/skills/search?q=&store=curated&limit=12&agentId=ag-77");

  await resolveSkillSource("builtin:find-skills", "sp-ignored", "ag-77");
  assert.equal(calls[1]?.url, "/api/skills/resolve");
  assert.deepEqual(calls[1]?.body, {
    source: "builtin:find-skills",
    agentId: "ag-77",
  });
});
