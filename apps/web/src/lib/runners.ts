import { api, ApiError } from "@/lib/api";
import { DEFAULT_RUNNER_IMAGE, isRunnerUpdateActive } from "@zakura/shared";
import type {
  ImageUpdateEntry,
  ImageUpdateKind,
  NodeImageUpdateStatus,
  RunnerUpdateStatus,
} from "@zakura/shared";

export type RunnerNetworkInterface = {
  name: string;
  mac?: string;
  ipv4: string[];
  ipv6: string[];
  internal: boolean;
  operstate?: string;
};

export type RunnerHostInfo = {
  hostname?: string;
  platform?: string;
  arch?: string;
  primaryIp?: string;
  interfaces?: RunnerNetworkInterface[];
  publicUrl?: string;
  dockerVersion?: string;
  storageRoot?: string;
  disk?: { totalBytes: number; freeBytes: number };
  tailscale?: {
    connected: boolean;
    ip?: string;
    magicDnsName?: string;
    hostname?: string;
    tags?: string[];
  };
};

export type RuntimeNode = {
  id: string;
  tenantId: string;
  name: string;
  slug: string;
  kind: "computer" | "server" | "local" | "runner" | string;
  status: "online" | "offline" | "draining" | string;
  executable?: boolean;
  endpoint: string | null;
  capabilities: Record<string, unknown>;
  hostInfo: RunnerHostInfo | Record<string, unknown>;
  storageRoot: string;
  agentVersion: string | null;
  autoUpdate?: boolean;
  lastSeenAt: string | null;
  labels: Record<string, unknown>;
  isShared?: boolean;
  createdByUserId?: string | null;
  access?: "owned" | "shared";
  createdAt: string;
  updatedAt: string;
  needsReinstall?: boolean;
  canUse?: boolean;
  dockerError?: string;
};

export type RunnerInstallPackage = {
  compose: string;
  filename: string;
  script: string;
  dockerRun?: string;
  enableTailscale: boolean;
  tsHostname: string | null;
  slug: string;
  hasAuthKey?: boolean;
  meshConnected?: boolean;
  tags?: string[];
  bootstrapUrl?: string;
  kind?: "computer" | "server";
  controlUrl?: string;
  runnerUrl?: string;
  nodeId?: string;
  installToken?: string;
  installExpires?: number; // Unix seconds, for single-use installation grants.
  installCurl?: string;
  installShUrl?: string;
  installPs1?: string;
  installPs1Url?: string;
  needsReinstall?: boolean;
  /** "dev" when the local development server offers a loopback, from-source command. */
  mode?: "dev";
  devCommand?: string;
  devToken?: string;
};

export type RunnerInstallBundle = {
  node: RuntimeNode;
  /** Always the non-Tailscale package */
  install: RunnerInstallPackage;
  /** Present when mesh is connected and auth key is available */
  installTailscale: RunnerInstallPackage | null;
  meshConnected?: boolean;
  hostJoinsTailscale?: boolean;
  meshProvider?: string | null;
  tailscaleError?: string;
  tokenHint?: string;
};

export function isRunnerHostInfo(v: unknown): v is RunnerHostInfo {
  return Boolean(v && typeof v === "object");
}

export async function listRuntimeNodes(): Promise<RuntimeNode[]> {
  const res = await api<{ nodes: RuntimeNode[]; canUseLocalRunner?: boolean }>(
    "/api/runtime-nodes",
  );
  return (res.nodes ?? []).filter(node => node.kind !== "local").map(node => ({
    ...node,
    canUse: true,
  }));
}

export function workspaceNodeUnavailableReason(node: RuntimeNode): string | null {
  if (node.canUse === false) return "没有使用此节点的权限";
  if (node.status !== "online") return node.status === "draining" ? "节点正在维护" : "节点离线";
  if (node.kind === "computer") return "直连电脑可在对话中选择，无法运行容器工作区";
  if (!["server", "local"].includes(node.kind)) return "此节点不支持工作区";
  if (node.capabilities.docker !== true) return node.dockerError || "节点的 Docker 不可用";
  if (node.capabilities.dockerCreateReceipts !== true) return "请先更新节点程序，再创建工作区";
  return null;
}

export async function getRuntimeNode(id: string): Promise<RuntimeNode> {
  const res = await api<{ node: RuntimeNode }>(`/api/runtime-nodes/${id}`);
  return res.node;
}

/** Runner 详情页：node + containers + mesh 摘要（安装包见 /install） */
export type RunnerDetailPayload = {
  node: RuntimeNode;
  containers: ManagedContainerRow[];
  install: RunnerInstallPackage | null;
  installTailscale: RunnerInstallPackage | null;
  meshConnected?: boolean;
  hostJoinsTailscale?: boolean;
  meshProvider?: string | null;
  tailscaleError?: string | null;
  tokenHint?: string | null;
};

export async function fetchRunnerDetail(id: string): Promise<RunnerDetailPayload> {
  return api(`/api/runtime-nodes/${id}/detail`);
}

export async function createRuntimeNode(input: {
  name: string;
  kind?: "computer" | "server";
  labels?: Record<string, unknown>;
  enableTailscale?: boolean;
}): Promise<{
  node: RuntimeNode;
  token: string;
  install: RunnerInstallPackage | null;
  installTailscale?: RunnerInstallPackage | null;
  hostJoinsTailscale?: boolean;
}> {
  return api("/api/runtime-nodes", {
    method: "POST",
    json: input,
  });
}

/** Fetch both install variants once — toggle Tailscale locally, do not re-fetch. */
export async function fetchRunnerInstall(id: string): Promise<RunnerInstallBundle> {
  return api(`/api/runtime-nodes/${encodeURIComponent(id)}/install`, { cacheTtlMs: false, cache: "no-store", timeoutMs: 15000 });
}

/** Only this response represents an offline development node eligible for a reset. */
export function devRunnerReissueRevision(err: unknown): string | null {
  if (!(err instanceof ApiError) || err.status !== 409 || err.body.code !== "runner_install_dev_reconnect") return null;
  const revision = err.body.revision;
  return typeof revision === "string" && /^[a-f0-9]{64}$/.test(revision) ? revision : null;
}

/** Only an explicit user action may invalidate the previous device credential. */
export function reissueRunnerInstall(id: string, revision: string): Promise<RunnerInstallBundle> {
  return api(`/api/runtime-nodes/${encodeURIComponent(id)}/install/reissue`, {
    method: "POST",
    json: { revision, confirm: true },
    cache: "no-store",
    timeoutMs: 15000,
  });
}

export function pickInstallPackage(
  bundle: Pick<RunnerInstallBundle, "install" | "installTailscale">,
  enableTailscale: boolean,
): RunnerInstallPackage {
  if (enableTailscale && bundle.installTailscale) return bundle.installTailscale;
  return bundle.install;
}

export type ManagedContainerRow = {
  orchestration?: { kind: "compose" | "swarm" | "group"; name: string; service?: string } | null;
  id: string;
  name: string;
  image: string;
  purpose: string;
  status: string;
  dockerId?: string | null;
  allocatedTo?: string | null;
  runtimeNodeId?: string | null;
};

export async function listNodeContainers(nodeId: string): Promise<ManagedContainerRow[]> {
  const res = await api<{ containers: ManagedContainerRow[] }>(
    `/api/runtime-nodes/${nodeId}/containers`,
  );
  return res.containers ?? [];
}

export async function allocateNodeContainer(
  nodeId: string,
  input: {
    image: string;
    name?: string;
    purpose?: string;
    allocatedTo?: string;
    labels?: Record<string, string>;
  },
): Promise<ManagedContainerRow> {
  const res = await api<{ container: ManagedContainerRow }>(
    `/api/runtime-nodes/${nodeId}/containers/allocate`,
    { method: "POST", json: input },
  );
  return res.container;
}

export async function stopContainer(id: string, remove = true): Promise<void> {
  await api(`/api/containers/${id}/stop`, {
    method: "POST",
    json: { remove },
  });
}

export async function fetchRunnerMeshStatus(): Promise<{
  meshConnected: boolean;
  hasAuthKey: boolean;
  tags: string[];
  /** False in SaaS cloud mode: host never joins tenant tailnets */
  hostJoinsTailscale?: boolean;
  meshProvider?: string | null;
}> {
  return api("/api/runtime-nodes/mesh-status");
}

export async function patchRuntimeNode(
  id: string,
  input: { name?: string; labels?: Record<string, unknown>; autoUpdate?: boolean },
): Promise<RuntimeNode> {
  const res = await api<{ node: RuntimeNode }>(`/api/runtime-nodes/${id}`, {
    method: "PATCH",
    json: input,
  });
  return res.node;
}

/** Live Runner version + image + container id (probes the runner over its API). */
export type RunnerVersionInfo = {
  version: string | null;
  image: string | null;
  containerId: string | null;
  /** True when the value came from a live probe (false = DB fallback / offline). */
  live: boolean;
  /** Last version the runner reported via heartbeat. */
  reportedVersion: string | null;
};

export async function fetchRunnerVersion(
  id: string,
): Promise<RunnerVersionInfo> {
  return api(`/api/runtime-nodes/${id}/version`, { cacheTtlMs: false });
}

export type { RunnerUpdateStatus } from "@zakura/shared";

export function runnerUpdateProgressText(update: RunnerUpdateStatus): string {
  const labels = {
    queued: "等待代理响应", downloading: "正在下载代理", verifying: "正在校验下载文件",
    installing: "正在替换代理", restarting: "正在重启，等待代理重新上线",
    completed: update.note || "更新完成，代理已在线", failed: update.error || "代理更新失败",
  };
  let text = labels[update.phase];
  if (update.phase === "downloading" && update.downloadedBytes > 0) {
    text += ` ${formatBytes(update.downloadedBytes)}`;
    if (update.totalBytes > 0) text += ` / ${formatBytes(update.totalBytes)}（${Math.min(100, Math.floor(update.downloadedBytes / update.totalBytes * 100))}%）`;
  }
  if (isRunnerUpdateActive(update)) text += `，已用时 ${Math.max(0, Math.floor((Date.now() - update.startedAt) / 1000))} 秒`;
  return text;
}

/** Start a background update, then poll until the running target digest is verified. */
export async function updateRunner(
  id: string,
  body: {
    image?: string;
    url?: string;
    sha256?: string;
    version?: string;
    recreateDelayMs?: number;
  } = {},
  onProgress?: (update: RunnerUpdateStatus) => void,
): Promise<{ image: string; scheduled: boolean; version?: string; update: RunnerUpdateStatus }> {
  const started = await api<{ image: string; scheduled: boolean; version?: string; update: RunnerUpdateStatus }>(`/api/runtime-nodes/${id}/update-runner`, {
    method: "POST",
    json: body,
    signal: AbortSignal.timeout(30_000),
  });
  if (!started.update?.id) throw new Error("未收到更新任务，请重新检查代理版本");
  let update = started.update;
  const deadline = Date.now() + 13 * 60_000;
  onProgress?.(update);
  while (isRunnerUpdateActive(update)) {
    if (Date.now() >= deadline) throw new Error("等待更新结果超时，请重新检查代理版本");
    await new Promise((resolve) => setTimeout(resolve, 1000));
    try {
      const status = await api<{ update: RunnerUpdateStatus }>(`/api/runtime-nodes/${id}/update-runner?id=${encodeURIComponent(update.id)}`, {
        cacheTtlMs: false, signal: AbortSignal.timeout(15_000),
      });
      update = status.update;
    } catch (error) {
      // The server job survives transient network/proxy failures. Keep observing
      // it within the overall deadline instead of reporting an update failure.
      if (error instanceof ApiError && error.status < 500 && error.status !== 408 && error.status !== 429) throw error;
    }
    onProgress?.(update);
  }
  if (update.phase === "failed") throw new Error(update.error || "代理更新失败");
  return { ...started, scheduled: false, version: update.version, update };
}

/** Pull (refresh) a workspace image on the runner, optionally recreating runnings. */
export async function refreshWorkspaceImage(
  id: string,
  body: { image?: string; recreateRunning?: boolean } = {},
): Promise<{
  image: string;
  images?: string[];
  status: string;
  recreated: Array<{ agentId: string; dockerId: string; name: string }>;
  removed?: Array<{ spaceId: string; dockerId: string; name: string }>;
}> {
  return api(`/api/runtime-nodes/${id}/refresh-workspace-image`, {
    method: "POST",
    json: body,
  });
}

// 镜像更新的线上结构统一由 @zakura/shared 定义（此前 6 处各写一份，已经互相漂移）。
export type { ImageUpdateEntry, ImageUpdateKind } from "@zakura/shared";

export async function fetchImageUpdates(
  id: string,
  opts: { runnerOnly?: boolean; allowPullFallback?: boolean } = {},
): Promise<{ images: ImageUpdateEntry[]; checkedAt?: number }> {
  const query = new URLSearchParams();
  if (opts.runnerOnly) query.set("kind", "runner");
  if (opts.allowPullFallback) query.set("pull", "1");
  return api(`/api/runtime-nodes/${id}/image-updates?${query}`, { cacheTtlMs: false });
}

/** 单节点状态 + 后端附加的节点元数据。 */
export type ImageUpdateNode = NodeImageUpdateStatus & {
  nodeName: string | null;
  nodeStatus: string | null;
  nodeKind: string | null;
  access: "owned" | "shared" | null;
};

export type GlobalImageUpdateStatus = {
  hasUpdates: boolean;
  /** 至少一个节点有运行中的工作区落后于其 tag。 */
  hasRunningStale: boolean;
  /** 至少一次探测失败 —— 「未知」不能当成「已是最新」显示。 */
  hasErrors?: boolean;
  nodes: ImageUpdateNode[];
};

export async function fetchGlobalImageUpdates(): Promise<GlobalImageUpdateStatus> {
  return api("/api/system/image-updates", { cacheTtlMs: 60_000 });
}

export async function checkNodeImageUpdates(
  nodeId: string,
  opts: { allowPullFallback?: boolean } = {},
): Promise<ImageUpdateNode> {
  return api("/api/system/image-updates/check", {
    method: "POST",
    json: { nodeId, ...opts },
  });
}

/** 主动检查当前租户可见的全部在线 runner，返回与 GET 一致的结构。 */
export async function checkAllImageUpdates(): Promise<GlobalImageUpdateStatus> {
  return api("/api/system/image-updates/check-all", {
    method: "POST",
  });
}

/**
 * 条目该走哪条升级路径。
 *
 * 优先用后端给的 `kind` —— 只有服务端知道每个节点实际的 Runner 镜像。
 * 之前这里拿 image 和硬编码的 DEFAULT_RUNNER_IMAGE 做全等比较，于是任何
 * 用别的 tag / 别的 registry / 自建镜像部署的 Runner 都会被判成工作区镜像，
 * 走进 refreshWorkspaceImage：它匹配到 0 个工作区容器，返回成功，
 * 而 Runner 根本没升级。仅在后端没带 kind 时才按仓库名兜底（不比 tag）。
 */
export function resolveImageUpdateKind(entry: {
  image: string;
  kind?: ImageUpdateKind;
}): ImageUpdateKind {
  if (entry.kind) return entry.kind;
  if (entry.image.startsWith("zakura-agent:")) return "runner";
  const repo = (ref: string) => ref.split("@")[0]!.replace(/:[^/:]+$/, "");
  return repo(entry.image) === repo(DEFAULT_RUNNER_IMAGE) ? "runner" : "workspace";
}

/**
 * 统一升级入口：runner 走 Go 代理二进制 sys.update，
 * 工作区镜像走 pull + 重建运行中的 zakura 容器。
 */
export async function upgradeNodeImage(
  nodeId: string,
  entry: string | { image: string; kind?: ImageUpdateKind },
  onProgress?: (update: RunnerUpdateStatus) => void,
): Promise<{ kind: ImageUpdateKind; result: unknown }> {
  const target = typeof entry === "string" ? { image: entry } : entry;
  const kind = resolveImageUpdateKind(target);
  if (kind === "runner") {
    return { kind, result: await updateRunner(nodeId, {}, onProgress) };
  }
  return {
    kind,
    result: await refreshWorkspaceImage(nodeId, {
      image: target.image,
      recreateRunning: true,
    }),
  };
}

export async function deleteRuntimeNode(id: string): Promise<void> {
  await api(`/api/runtime-nodes/${id}`, { method: "DELETE" });
}

const RUNNER_ERROR_MESSAGES: Record<string, string> = {
  runtime_node_name_required: "请填写设备名称。",
  runtime_node_slug_invalid: "设备标识只能包含小写字母、数字和连字符。",
  runtime_node_slug_taken: "设备标识已被占用，请换一个。",
  runtime_node_create_failed: "创建设备失败，请稍后重试。",
  runtime_node_install_failed: "无法生成设备安装授权，请稍后重试。",
  runner_listener_unconfigured: "服务器未配置设备接入地址，请管理员设置 ZAKURA_RUNNER_URL 和 ZAKURA_RUNNER_CA_FILE 后重启服务器。",
  runner_install_unconfigured: "服务器未启用设备证书签发，请管理员配置 ZAKURA_RUNNER_ISSUER_FILE 和 HTTPS 的 PUBLIC_BASE_URL。",
  runner_install_dev_reconnect: "这台设备已连接过，请用原命令重新启动本地代理。",
  runtime_node_bound: "这台设备上还有工作区，请先删除或迁移这些工作区。",
  runtime_node_has_computers: "还有电脑绑定在这台设备上，请先在空间设置中移除这些电脑。",
};

/** One sentence for a device API failure. Unknown server errors never show raw details. */
export function runnerErrorMessage(err: unknown, fallback = "操作失败，请稍后重试。"): string {
  if (err instanceof ApiError) {
    const code = typeof err.body.code === "string" ? err.body.code : "";
    if (RUNNER_ERROR_MESSAGES[code]) return RUNNER_ERROR_MESSAGES[code];
    if (err.status >= 500) return fallback;
    return err.message || fallback;
  }
  return err instanceof Error && err.message ? err.message : fallback;
}

export function formatBytes(n?: number | null): string {
  if (n == null || !Number.isFinite(n)) return "—";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${v < 10 && i > 0 ? v.toFixed(1) : Math.round(v)} ${units[i]}`;
}

export function statusVariant(
  status: string,
): "success" | "secondary" | "warn" | "danger" | "outline" {
  switch (status) {
    case "online":
      return "success";
    case "draining":
      return "warn";
    case "offline":
      return "secondary";
    default:
      return "outline";
  }
}

export function statusLabel(status: string): string {
  switch (status) {
    case "online":
      return "在线";
    case "offline":
      return "离线";
    case "draining":
      return "排空中";
    default:
      return status;
  }
}

export function kindLabel(kind: string): string {
  switch (kind) {
    case "computer":
      return "直连电脑";
    case "server":
      return "Docker 服务器";
    case "runner":
      return "旧 Runner（需重装）";
    default:
      return kind;
  }
}
