/**
 * Boundary between an ACP process's runtime state and its durable credentials.
 *
 * The full HOME never lands in /workspace; only the files a profile declares
 * move in and out of /workspace/data/acp/<id>.
 *
 * Layouts are derived from the agent's registry declaration rather than a
 * per-agent branch here, so a new adapter needs no change in this file. The
 * only local table is LOCAL_STORAGE, for custom profiles that are absent from
 * the registry and already carry host-side install scripts in acp-sources.ts.
 */
import { AGENT_DATA_DIR, AGENT_WORKSPACE_ROOT } from "./projects.js";
import {
  acpAgentByProfile,
  acpAdapterId,
  type AcpAuthSpec,
  type AcpStorageSpec,
} from "./acp-registry-client.js";

type AcpSetupMode = "api_key" | "oauth" | "self";

export type AcpArtifactSync = "none" | "exit" | "codex_auth";

export type AcpRuntimeArtifact = {
  /** 相对 durable 根 */
  durableRel: string;
  /** 相对进程 state 目录（即 CODEX_HOME / CLAUDE_CONFIG_DIR） */
  runtimeRel: string;
  sync: AcpArtifactSync;
};

export type AcpRuntimeLayout = {
  profileId: string;
  durableDir: string;
  runtimeDir: string;
  stateDir: string;
  env: Record<string, string>;
  artifacts: AcpRuntimeArtifact[];
};

export function acpDurableDir(profileId: string): string {
  return `${AGENT_WORKSPACE_ROOT}/${AGENT_DATA_DIR}/acp/${profileId}`;
}

export function acpRuntimeDir(profileId: string, runtimeId: string): string {
  return `/tmp/zakura-acp/${profileId}/${runtimeId}`;
}

function file(
  durableRel: string,
  runtimeRel: string,
  sync: AcpArtifactSync,
): AcpRuntimeArtifact {
  return { durableRel, runtimeRel, sync };
}

/**
 * Storage for custom profiles that are absent from the registry. These already
 * carry host-side install scripts in acp-sources.ts, so their layout lives here
 * too rather than in a registry declaration.
 */
const LOCAL_STORAGE: Record<string, AcpStorageSpec> = {
  hermes: {
    mode: "home",
    env: { HOME: "${HOME_DIR}", HERMES_HOME: "${HOME_DIR}" },
    artifacts: [
      { durable: "home", runtime: "home", sync: "exit", when: ["self", "oauth"] },
      { durable: "home", runtime: "home", sync: "none", when: ["api_key"] },
    ],
  },
  fx: {
    mode: "files",
    // fx keeps login state, settings and sessions under ~/.fx.
    env: { HOME: "${HOME_DIR}" },
    artifacts: [
      { durable: ".fx", runtime: ".fx", sync: "exit", when: ["self", "oauth"] },
    ],
  },
  // kiro's device-code login spreads across ~/.kiro and ~/.aws and it only has
  // a self mode, so the whole home must round-trip or every session re-auths.
  kiro: {
    mode: "state-home",
    xdg: true,
    artifacts: [{ durable: "home", runtime: "home", sync: "exit" }],
  },
};

/** Fallback for profiles with no declaration: one credentials file, self only. */
const DEFAULT_STORAGE: AcpStorageSpec = {
  mode: "files",
  env: { HOME: "${RUNTIME_DIR}" },
  artifacts: [
    { durable: ".credentials.json", runtime: ".credentials.json", sync: "exit", when: ["self"] },
  ],
};

const storageSpecFor = (profileId: string): AcpStorageSpec =>
  acpAgentByProfile(profileId)?.storage ?? LOCAL_STORAGE[profileId] ?? DEFAULT_STORAGE;

/** Auth spec drives env that depends on the setup mode, e.g. device-code flows. */
const authSpecFor = (profileId: string): AcpAuthSpec | undefined =>
  acpAgentByProfile(profileId)?.auth;

export function acpRuntimeLayout(
  profileId: string,
  setupMode: AcpSetupMode,
  runtimeId: string,
  /**
   * When the adapter runs in its own container, pass the path of the persistent
   * credential volume mounted inside it (ACP_ADAPTER_HOME). The runtime tree
   * then lives on that volume instead of the container-local `/tmp`, so logins
   * survive adapter teardown. Omit for workspace-hosted adapters.
   */
  containerHome?: string,
): AcpRuntimeLayout {
  const durableDir = acpDurableDir(profileId);
  const runtimeDir = containerHome
    ? `${containerHome}/runtime/${profileId}`
    : acpRuntimeDir(profileId, runtimeId);
  const stateDir = `${runtimeDir}/state`;
  const spec = storageSpecFor(profileId);
  const authSpec = authSpecFor(profileId);

  const homeDir = `${stateDir}/home`;
  const expand = (value: string): string =>
    value
      .replaceAll("${STATE_DIR}", stateDir)
      .replaceAll("${RUNTIME_DIR}", runtimeDir)
      .replaceAll("${HOME_DIR}", homeDir);

  const env: Record<string, string> = {};
  if (spec.mode === "home" || spec.mode === "state-home") {
    env.HOME = homeDir;
    if (spec.xdg) {
      env.XDG_CONFIG_HOME = `${homeDir}/.config`;
      env.XDG_DATA_HOME = `${homeDir}/.local/share`;
    }
  } else if (spec.mode === "files") {
    env.HOME = runtimeDir;
  }
  for (const [key, value] of Object.entries(spec.env ?? {})) {
    env[key] = expand(value);
  }
  const adapter = acpAdapterId(profileId);
  if (adapter === "grok") {
    env.GROK_HOME = `${env.HOME}/.grok`;
    env.GROK_DISABLE_AUTOUPDATER = "1";
  }
  if (adapter === "kimi-code" && setupMode === "api_key") {
    // Kimi reads this path before ~/.kimi. Never stage a routing credential
    // over the user's own account, even with a persistent container HOME.
    env.KIMI_SHARE_DIR = `${env.HOME}/.zakura/kimi`;
  }
  // Device-code flows must not try to open a browser inside the container.
  if (setupMode === "oauth") {
    for (const [key, value] of Object.entries(authSpec?.noBrowserEnv ?? {})) {
      env[key] = expand(value);
    }
  }

  // `when` decides whether an artifact exists at all in this mode; `sync`
  // decides whether it is copied back. Both come from the declaration, so no
  // per-agent branching is needed here.
  const artifacts: AcpRuntimeArtifact[] = (spec.artifacts ?? [])
    .filter((a) => !a.when || a.when.includes(setupMode))
    .map((a) => file(a.durable, a.runtime, a.sync ?? "exit"));

  return { profileId, durableDir, runtimeDir, stateDir, env, artifacts };
}

/**
 * Interactive login must use the same durable home as subsequent ACP runs.
 * Previously the setup terminal used `/workspace` while the ACP child used a
 * fresh `/tmp` HOME, so successful Grok/Pi logins were never visible to the
 * agent process.
 */
export function acpManualSetupEnvironment(profileId: string): Record<string, string> {
  const durable = acpDurableDir(profileId);
  profileId = acpAdapterId(profileId);
  const home = `${durable}/home`;
  if (profileId === "hermes") {
    return { HOME: home, HERMES_HOME: home, XDG_CONFIG_HOME: `${home}/.config`, XDG_DATA_HOME: `${home}/.local/share` };
  }
  if (
    profileId === "opencode" ||
    profileId === "grok" ||
    profileId === "copilot" ||
    profileId === "kimi-code" ||
    profileId === "pi" ||
    profileId === "kiro"
  ) {
    return { HOME: home, XDG_CONFIG_HOME: `${home}/.config`, XDG_DATA_HOME: `${home}/.local/share` };
  }
  if (profileId === "fx") {
    return { HOME: home };
  }
  // Codex/Claude 的 durable 凭证在 `<durable>/.codex`、`<durable>/.claude`
  // （与 acpRuntimeLayout 的 staging 路径一致）；指向 home/ 会导致
  // 登录成功但 ACP 进程 stage 不到。
  if (profileId === "codex") {
    return { HOME: home, CODEX_HOME: `${durable}/.codex`, CODEX_SQLITE_HOME: `${durable}/.codex` };
  }
  if (profileId === "claude-code") {
    return { HOME: home, CLAUDE_CONFIG_DIR: `${durable}/.claude` };
  }
  return { HOME: home };
}

export function preferNewerCodexAuth(durableRaw: string, runtimeRaw: string): string {
  const durableAt = codexLastRefresh(durableRaw);
  const runtimeAt = codexLastRefresh(runtimeRaw);
  if (!runtimeAt) return durableRaw || runtimeRaw;
  if (!durableAt) return runtimeRaw;
  return runtimeAt >= durableAt ? runtimeRaw : durableRaw;
}

function codexLastRefresh(raw: string): number {
  try {
    const o = JSON.parse(raw) as { last_refresh?: unknown };
    if (typeof o.last_refresh !== "string" || !o.last_refresh.trim()) return 0;
    const t = Date.parse(o.last_refresh);
    return Number.isFinite(t) ? t : 0;
  } catch {
    return 0;
  }
}

/** 容器内 stage：把 durable 文件或目录拷进本次进程 state。路径已由 layout 钉死。 */
export function acpStageScript(layout: AcpRuntimeLayout): string {
  const lines = [
    `mkdir -p -m 0700 ${sh(layout.runtimeDir)} ${sh(layout.stateDir)} ${sh(layout.durableDir)}`,
  ];
  for (const a of layout.artifacts) {
    const src = `${layout.durableDir}/${a.durableRel}`;
    const dest = `${layout.stateDir}/${a.runtimeRel}`;
    lines.push(`mkdir -p ${sh(dirnamePosix(dest))} ${sh(dirnamePosix(src))}`);
    // Profiles such as Grok and Pi persist a small directory rather than a
    // single credential file.  The artifact list is allowlisted, so copying a
    // directory here never exposes the rest of HOME to the workspace volume.
    lines.push(`if [ -e ${sh(src)} ]; then rm -rf ${sh(dest)}; cp -a ${sh(src)} ${sh(dest)}; fi`);
  }
  return lines.join("\n");
}

export function acpSyncBackScript(layout: AcpRuntimeLayout): string {
  const lines: string[] = [];
  for (const a of layout.artifacts) {
    if (a.sync === "none") continue;
    const src = `${layout.stateDir}/${a.runtimeRel}`;
    const dest = `${layout.durableDir}/${a.durableRel}`;
    lines.push(`mkdir -p ${sh(dirnamePosix(dest))}`);
    if (a.sync === "codex_auth") {
      lines.push(
        `if [ -f ${sh(src)} ]; then`,
        `  if [ ! -f ${sh(dest)} ]; then cp -a ${sh(src)} ${sh(dest)};`,
        `  else python3 - ${sh(src)} ${sh(dest)} <<'PY'`,
        `import json,sys,datetime`,
        `src,dst=sys.argv[1],sys.argv[2]`,
        `def ts(p):`,
        `  try:`,
        `    t=json.load(open(p)).get("last_refresh") or ""`,
        `    return datetime.datetime.fromisoformat(t.replace("Z","+00:00")) if t else datetime.datetime.min.replace(tzinfo=datetime.timezone.utc)`,
        `  except Exception:`,
        `    return datetime.datetime.min.replace(tzinfo=datetime.timezone.utc)`,
        `if ts(src)>=ts(dst):`,
        `  open(dst,"wb").write(open(src,"rb").read())`,
        `PY`,
        `  fi`,
        `fi`,
      );
    } else {
      lines.push(`if [ -e ${sh(src)} ]; then rm -rf ${sh(dest)}; cp -a ${sh(src)} ${sh(dest)}; fi`);
    }
  }
  lines.push(`rm -rf ${sh(layout.runtimeDir)}`);
  return lines.join("\n");
}

function dirnamePosix(path: string): string {
  const i = path.lastIndexOf("/");
  return i <= 0 ? "/" : path.slice(0, i);
}

function sh(value: string): string {
  return `'${value.replace(/'/g, `'\\''`)}'`;
}

/**
 * Some agents read a durable dotenv before inherited process variables. Which
 * agents, which files, and which keys are declared by the registry
 * (integration.dotenv); this only substitutes the credential values.
 *
 * Lines whose placeholders resolve to empty are dropped, so a template may
 * list every alias an agent might accept without emitting blank assignments.
 */
export function acpApiKeyDotenv(
  profileId: string,
  managed: Record<string, string>,
): string | null {
  const template = acpAgentByProfile(profileId)?.integration?.dotenv?.[".env"];
  if (!template) return null;
  const routed = Boolean(managed.zakura_api_key?.trim());
  const apiKey = (routed ? managed.zakura_api_key : managed.api_key)?.trim() ?? "";
  const baseUrl = (routed ? managed.zakura_base_url : managed.base_url)?.trim() ?? "";
  const model = managed.model?.trim() ?? "";
  const provider = routed ? "openai" : (managed.provider?.trim() ?? "");
  const vars: Record<string, string> = { api_key: apiKey, base_url: baseUrl, model, provider };
  const lines = template
    .split("\n")
    .map((line) => {
      if (!line.trim()) return "";
      // Drop the whole assignment when any placeholder it uses is empty.
      let empty = false;
      const out = line.replace(/\$\{([a-z_]+)\}/gi, (_m, k: string) => {
        const v = vars[k] ?? "";
        if (!v) empty = true;
        return v;
      });
      return empty ? "" : out;
    })
    .filter(Boolean);
  // A file carrying only a provider hint has no credential in it; the previous
  // implementation emitted nothing in that case, so keep that behaviour.
  const meaningful = lines.some((l) => !l.startsWith("LLM_PROVIDER="));
  return lines.length && meaningful ? `${lines.join("\n")}\n` : null;
}

export type AcpIntegrationRuntimeFile = {
  /** Path relative to the adapter home. */
  path: string;
  content: string;
};

/**
 * Render every runtime file declared by the registry for an API-key/routed
 * launch. Zakura owns only the generic substitution mechanism; agent-specific
 * filenames and contents live in Moonrend/acp-registry.
 */
export function acpIntegrationRuntimeFiles(
  profileId: string,
  managed: Record<string, string>,
): AcpIntegrationRuntimeFile[] {
  const integration = acpAgentByProfile(profileId)?.integration;
  const templates = {
    ...(integration?.dotenv ?? {}),
    ...(integration?.runtimeFiles ?? {}),
  };
  const routed = Boolean(managed.zakura_api_key?.trim());
  const apiKey = (routed ? managed.zakura_api_key : managed.api_key)?.trim() ?? "";
  const baseUrl = (routed ? managed.zakura_base_url : managed.base_url)?.trim() ?? "";
  const model = managed.model?.trim() ?? "";
  const provider = routed ? "openai" : (managed.provider?.trim() ?? "");
  const runtimeProvider = routed ? "custom" : provider;
  const vars: Record<string, string> = {
    api_key: apiKey,
    base_url: baseUrl,
    model,
    provider,
    runtime_provider: runtimeProvider,
  };

  return Object.entries(templates).flatMap(([path, template]) => {
    const lines = template
      .split("\n")
      .map((line) => {
        if (!line.trim()) return "";
        let empty = false;
        const out = line.replace(/\$\{([a-z_]+)\}/gi, (_m, key: string) => {
          const value = vars[key] ?? "";
          if (!value) empty = true;
          return value;
        });
        return empty ? "" : out;
      })
      .filter(Boolean);
    const content = lines.length ? `${lines.join("\n")}\n` : "";
    return content && (apiKey || baseUrl || model) ? [{ path, content }] : [];
  });
}

export function buildCodexAuthJson(tokens: {
  id_token: string;
  access_token: string;
  refresh_token: string;
  account_id?: string;
}): string {
  return JSON.stringify({
    tokens: {
      id_token: tokens.id_token,
      access_token: tokens.access_token,
      refresh_token: tokens.refresh_token,
      ...(tokens.account_id ? { account_id: tokens.account_id } : {}),
    },
    last_refresh: new Date().toISOString(),
  });
}

export type AcpRuntimeConfigFile = {
  /** 容器内绝对路径 */
  dest: string;
  content: string;
};

/**
 * 网关模型 + 可选元数据。元数据来自模型目录（models.dev / llm-metadata），
 * 经网关 /v1/models 透出，最终写入 OpenCode 的 opencode.json，避免适配器
 * 因找不到模型 context window / 能力而回退到默认值（"Model metadata not found"）。
 * 无元数据时只保留 id，保持与裸字符串等价的回退行为。
 */
export type AcpGatewayModel = {
  id: string;
  name?: string;
  contextLimit?: number;
  outputLimit?: number;
  reasoning?: boolean;
  toolCall?: boolean;
  attachment?: boolean;
};

function tomlStr(value: string): string {
  return JSON.stringify(value).replace(/\x7f/g, "\\u007f");
}

// Match acpNormalizeGatewayPreferredModel: an exact gateway alias wins over
// stripping an ACP provider qualifier, including aliases containing slashes.
function gatewayAlias(preferred: string, models: AcpGatewayModel[] = []): string {
  if (!preferred || models.some((m) => m.id === preferred)) return preferred;
  const alias = preferred.replace(/^(?:zakura|custom|(?:openai|anthropic)(?:-compatible)?)\//, "");
  return alias && (preferred.startsWith("zakura/") || !models.length || models.some((m) => m.id === alias))
    ? alias
    : preferred;
}

/**
 * 为 key 型启动生成各 CLI 真正读取的配置文件。
 *
 * 仅靠环境变量并不可靠：
 * - OpenCode 的自定义 provider 必须写在 opencode.json（`provider.<id>` 节点），
 *   env key 只对内置 Anthropic/OpenAI 供应商有效，且无法携带 base URL；
 * - Codex 的 base URL / model 只认 CODEX_HOME/config.toml，OPENAI_BASE_URL /
 *   OPENAI_MODEL 环境变量会被忽略（与 cc-switch 的写入方式一致）。
 *
 * self/oauth 模式返回空：用户登录态所在的 home 由 stage 脚本原样带入，不能覆盖。
 * 文件落在一次性 runtime state 目录（退出即删），不进入 durable 卷。
 */
export function acpGeneratedRuntimeFiles(input: {
  layout: AcpRuntimeLayout;
  /** 生效的 setupMode（Zakura 路由已按 api_key 布局） */
  keyMode: "api_key" | "oauth" | "self";
  routed: boolean;
  managed: Record<string, string>;
  /** Zakura 路由下从网关 /v1/models 拉到的模型别名（可带元数据） */
  gatewayModels?: AcpGatewayModel[];
  /** 未显式选模型时优先使用的别名（如 Agent 的 Zakura 默认 chat 模型） */
  preferredModel?: string;
}): AcpRuntimeConfigFile[] {
  if (input.keyMode !== "api_key") return [];
  const { layout, managed, routed } = input;
  const key = (routed ? managed.zakura_api_key : managed.api_key)?.trim() ?? "";
  const baseUrl = (routed ? managed.zakura_base_url : managed.base_url)?.trim() ?? "";
  const model = managed.model?.trim() ?? "";
  const preferred = input.preferredModel?.trim() ?? "";
  const alias = routed ? gatewayAlias(preferred, input.gatewayModels) : preferred;
  const selected = model || alias || input.gatewayModels?.[0]?.id;

  const adapter = acpAdapterId(layout.profileId);
  if (adapter === "grok") {
    // Grok Build ignores the base URL env aliases. Always replace both
    // endpoints, including an empty reset when returning to a native key.
    if (routed && (!key || !baseUrl)) throw new Error("Grok Zakura route requires a key and base URL");
    const endpoint = tomlStr(baseUrl.replace(/\/+$/, ""));
    let content = baseUrl
      ? `[endpoints]\nxai_api_base_url = ${endpoint}\nmodels_base_url = ${endpoint}\n`
      : "\n";
    if (routed) {
      if (!selected) throw new Error("Grok Zakura route requires a gateway model");
      const id = tomlStr(selected);
      content += `\n[auth]\npreferred_method = "api_key"\n\n[models]\ndefault = ${id}\nsession_summary = ${id}\n`;
    }
    return [{ dest: `${layout.env.GROK_HOME}/config.toml`, content }];
  }
  if (adapter === "kimi-code" && routed) {
    const dir = layout.env.KIMI_SHARE_DIR;
    if (!dir || !key || !baseUrl) throw new Error("Kimi Zakura route requires a managed share directory, key and base URL");
    const models = new Map(input.gatewayModels?.map((m) => [m.id, m] as const));
    if (!selected) throw new Error("Kimi Zakura route requires a gateway model");
    for (const id of [model, alias]) {
      if (id && !models.has(id)) models.set(id, { id });
    }
    const lines = [`default_model = ${tomlStr(`zakura/${selected}`)}`, "telemetry = false", ""];
    for (const m of models.values()) {
      lines.push(
        `[models.${tomlStr(`zakura/${m.id}`)}]`,
        'provider = "zakura"',
        `model = ${tomlStr(m.id)}`,
        `max_context_size = ${m.contextLimit || 128_000}`,
        "",
      );
    }
    lines.push(
      "[providers.zakura]",
      'type = "openai_legacy"',
      `base_url = ${tomlStr(baseUrl.replace(/\/+$/, ""))}`,
      `api_key = ${tomlStr(key)}`,
    );
    // Kimi's local presence check is independent of the provider credentials.
    // Only the isolated custom provider receives the gateway key.
    const marker = { access_token: "zakura-gateway-route", refresh_token: "", expires_at: 0, scope: "", token_type: "Bearer", expires_in: 0 };
    return [
      { dest: `${dir}/config.toml`, content: `${lines.join("\n")}\n` },
      { dest: `${dir}/credentials/kimi-code.json`, content: `${JSON.stringify(marker)}\n` },
    ];
  }
  if (adapter === "opencode") {
    const file = opencodeConfigFile(
      layout,
      key,
      baseUrl,
      model,
      routed,
      input.gatewayModels,
      input.preferredModel,
    );
    return file ? [file] : [];
  }
  if (adapter === "pi") {
    const file = piConfigFile(
      layout,
      key,
      baseUrl,
      model,
      routed,
      input.gatewayModels,
    );
    return file ? [file] : [];
  }
  if (adapter === "codex") {
    const fallback =
      input.gatewayModels?.find((m) => m.id === input.preferredModel?.trim())?.id ??
      input.gatewayModels?.[0]?.id;
    return codexConfigFiles(layout, key, baseUrl, model, routed, fallback);
  }
  return [];
}

function opencodeConfigFile(
  layout: AcpRuntimeLayout,
  key: string,
  baseUrl: string,
  model: string,
  routed: boolean,
  gatewayModels?: AcpGatewayModel[],
  preferredModel?: string,
): AcpRuntimeConfigFile | null {
  const configHome = layout.env.XDG_CONFIG_HOME;
  if (!configHome) return null;
  const config: Record<string, unknown> = {
    $schema: "https://opencode.ai/config.json",
  };
  if (baseUrl && key) {
    // Zakura 路由固定走网关的 OpenAI 兼容端点；原生 key 按前缀选协议。
    const anthropic = !routed && key.startsWith("sk-ant-");
    const providerId = routed ? "zakura" : anthropic ? "anthropic-compatible" : "openai-compatible";
    // 网关模型全量注册（聊天框可切换）；默认取显式选择 > Agent 默认 > 首个。
    // 无网关列表时用 managed.model 造一个裸条目，保持旧行为。
    const models: AcpGatewayModel[] = gatewayModels?.length
      ? gatewayModels
      : model
        ? [{ id: model }]
        : [];
    config.provider = {
      [providerId]: {
        npm: routed || !anthropic ? "@ai-sdk/openai-compatible" : "@ai-sdk/anthropic",
        name: routed
          ? "Zakura Gateway"
          : anthropic
            ? "Anthropic Compatible"
            : "OpenAI Compatible",
        options: { apiKey: key, baseURL: baseUrl },
        ...(models.length
          ? {
              models: Object.fromEntries(
                models.map((m) => [
                  m.id,
                  {
                    name: m.name || m.id,
                    ...((m.contextLimit || m.outputLimit)
                      ? {
                          limit: {
                            ...(m.contextLimit ? { context: m.contextLimit } : {}),
                            ...(m.outputLimit ? { output: m.outputLimit } : {}),
                          },
                        }
                      : {}),
                    ...(m.reasoning ? { reasoning: true } : {}),
                  },
                ]),
              ),
            }
          : {}),
      },
    };
    const ids = models.map((m) => m.id);
    const preferred =
      model ||
      (preferredModel && ids.includes(preferredModel) ? preferredModel : undefined) ||
      ids[0];
    if (preferred) config.model = `${providerId}/${preferred}`;
  } else if (model && key) {
    // 没有 base URL：挂到内置供应商，key 走 env（ANTHROPIC_API_KEY / OPENAI_API_KEY）。
    const prefix = key.startsWith("sk-ant-") ? "anthropic" : "openai";
    config.model = `${prefix}/${model}`;
  } else {
    return null;
  }
  return {
    dest: `${configHome}/opencode/opencode.json`,
    content: `${JSON.stringify(config, null, 2)}\n`,
  };
}

function piConfigFile(
  layout: AcpRuntimeLayout,
  key: string,
  baseUrl: string,
  model: string,
  routed: boolean,
  gatewayModels?: AcpGatewayModel[],
): AcpRuntimeConfigFile | null {
  if (!key || !baseUrl) return null;
  const models: AcpGatewayModel[] = gatewayModels?.length
    ? gatewayModels
    : model
      ? [{ id: model }]
      : [];
  if (!models.length) return null;

  const providerId = routed ? "zakura" : "custom";
  return {
    dest: `${layout.env.HOME}/.pi/agent/models.json`,
    content: `${JSON.stringify(
      {
        providers: {
          [providerId]: {
            baseUrl: baseUrl.replace(/\/+$/, ""),
            api: "openai-completions",
            apiKey: key,
            authHeader: true,
            models: models.map((candidate) => ({
              id: candidate.id,
              name: candidate.name || candidate.id,
              reasoning: candidate.reasoning ?? false,
              input: candidate.attachment ? ["text", "image"] : ["text"],
              contextWindow: candidate.contextLimit ?? 128_000,
              maxTokens: candidate.outputLimit ?? 32_000,
            })),
          },
        },
      },
      null,
      2,
    )}\n`,
  };
}

function codexConfigFiles(
  layout: AcpRuntimeLayout,
  key: string,
  baseUrl: string,
  model: string,
  routed: boolean,
  fallbackModel?: string,
): AcpRuntimeConfigFile[] {
  const codexHome = layout.env.CODEX_HOME;
  if (!codexHome) return [];
  const preferred = model || fallbackModel || "";
  // An empty projection clears a previous custom provider as well.
  const lines: string[] = [];
  if (preferred) lines.push(`model = ${tomlStr(preferred)}`);
  if (baseUrl) {
    const providerId = routed ? "zakura" : "custom";
    lines.push(`model_provider = ${tomlStr(providerId)}`);
    lines.push("");
    lines.push(`[model_providers.${providerId}]`);
    lines.push(`name = ${tomlStr(routed ? "Zakura Gateway" : "Custom Provider")}`);
    lines.push(`base_url = ${tomlStr(baseUrl)}`);
    // Codex ≥1.2 移除了 chat wire API；网关侧用 /v1/responses 桥接 Responses 协议。
    lines.push(`wire_api = "responses"`);
    lines.push(`requires_openai_auth = true`);
  }
  const files: AcpRuntimeConfigFile[] = [
    { dest: `${codexHome}/config.toml`, content: `${lines.join("\n")}\n` },
  ];
  if (key) {
    files.push({
      dest: `${codexHome}/auth.json`,
      content: `${JSON.stringify({ OPENAI_API_KEY: key }, null, 2)}\n`,
    });
  }
  return files;
}
