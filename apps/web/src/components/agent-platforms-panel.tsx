"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { AgentSelect } from "@/components/agent-select";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  AlertCircle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  ExternalLink,
  Loader2,
  Plus,
  RefreshCw,
  Save,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import type { ConnectorOauthField } from "@/components/connections/connector-oauth-form";
import { api } from "@/lib/api";
import { subscribePlatformEvents } from "@/lib/platform-events";
import {
  getCloudConfig,
  listChatModels,
  type ChatModelOption,
} from "@/lib/cloud-agent";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import type { ConnectorView } from "@/components/connections/connector-config-sheet";
import { cn } from "@/lib/utils";

// ---------------------------------------------------------------------------
// Types & constants
// ---------------------------------------------------------------------------

type Binding = {
  id: string;
  spaceId: string;
  agentId: string;
  platform: string;
  profileKey: string;
  label: string;
  enabled: boolean;
  credentialsEnabled: boolean;
  configuredFields: string[];
  autoWebhook?: boolean;
  webhookUrl?: string;
  webhookStatus?: "active" | "pending_https" | "disabled" | "error" | string;
  webhookError?: string;
  webhookSyncedAt?: string;
  botUsername?: string;
  botName?: string;
  settings: {
    allowAll?: boolean;
    allowedUsers?: string[];
    pendingUsers?: Array<{
      userKey: string;
      email?: string;
      displayName?: string;
      requestedAt: string;
    }>;
    model?: string;
    modelRouteId?: string | null;
  };
};

const FOLLOW_DEFAULT = "__follow_default__";

const AUTO_WEBHOOK_PLATFORMS = new Set(["telegram", "webex"]);

const PREFERRED_PLATFORM_ORDER = [
  "telegram",
  "slack",
  "discord",
  "weixin",
  "whatsapp",
  "teams",
  "github",
  "linear",
  "gchat",
  "messenger",
  "webex",
  "mattermost",
  "twilio",
  "resend",
];

const platformLabels: Record<string, string> = {
  zakurabot: "Zakura Bot",
  resend: "Resend Email",
  webex: "Webex",
  mattermost: "Mattermost",
  weixin: "微信 Weixin",
  slack: "Slack",
  teams: "Microsoft Teams",
  gchat: "Google Chat",
  discord: "Discord",
  telegram: "Telegram",
  github: "GitHub",
  linear: "Linear",
  whatsapp: "WhatsApp",
  twilio: "Twilio",
  messenger: "Messenger",
};

const generatedSecretLabels: Record<string, string> = {
  verifyToken: "Verify Token",
  webhookSecret: "Webhook Secret",
  secretToken: "Secret Token",
};

function platformFromRef(ref: string): string {
  return ref.replace(/^remote-/, "");
}

function isChatSdkConnector(c: ConnectorView): boolean {
  return (
    c.ref !== "remote-zakurabot" &&
    (c.ref.startsWith("remote-") || c.package.slug === "agent-remote")
  );
}

// ---------------------------------------------------------------------------
// Main component
// ---------------------------------------------------------------------------

export function AgentPlatformsPanel({
  agentId,
  spaceId,
  memberAgents,
  initialPlatform,
  initialBindingId,
  onInitialHandled,
  onChanged,
}: {
  agentId?: string;
  spaceId?: string;
  memberAgents?: Array<{ id: string; name: string }>;
  initialPlatform?: string | null;
  initialBindingId?: string | null;
  onInitialHandled?: () => void;
  onChanged?: () => void;
}) {
  const { confirm } = useConfirmDialog();
  const agents = useMemo(
    () => memberAgents ?? (agentId ? [{ id: agentId, name: "当前 Agent" }] : []),
    [memberAgents, agentId],
  );
  const defaultReplyAgentId = useMemo(
    () => agentId || agents[0]?.id || "",
    [agentId, agents],
  );

  const [replyAgentId, setReplyAgentId] = useState(defaultReplyAgentId);
  const [enabled, setEnabled] = useState(Boolean(defaultReplyAgentId));
  const [connectors, setConnectors] = useState<ConnectorView[]>([]);
  const [allBindings, setAllBindings] = useState<Binding[]>([]);
  const [webhookBaseUrl, setWebhookBaseUrl] = useState("");
  const [chatModels, setChatModels] = useState<ChatModelOption[]>([]);
  const [agentDefaultModel, setAgentDefaultModel] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [remoteError, setRemoteError] = useState("");

  // Sheet
  const [sheetOpen, setSheetOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [platform, setPlatform] = useState("");
  const [labelDraft, setLabelDraft] = useState("");
  const [profileDraft, setProfileDraft] = useState<Record<string, string>>({});
  const [allowAll, setAllowAll] = useState(false);
  const [allowedUsers, setAllowedUsers] = useState("");
  const [model, setModel] = useState("");
  const [modelRouteId, setModelRouteId] = useState<string | null>(null);
  const [showMoreOptions, setShowMoreOptions] = useState(false);
  const [generatedSecrets, setGeneratedSecrets] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);
  const [syncingWebhook, setSyncingWebhook] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const agentBindings = useMemo(
    () =>
      allBindings.filter(
        (b) =>
          (agentId
            ? b.agentId === agentId
            : spaceId
              ? b.spaceId === spaceId
              : true) &&
          b.platform !== "email" &&
          b.platform !== "zakurabot",
      ),
    [allBindings, agentId, spaceId],
  );

  const remotePlatforms = useMemo(() => {
    const filtered = connectors.filter(isChatSdkConnector);
    return [...filtered].sort((a, b) => {
      const ia = PREFERRED_PLATFORM_ORDER.indexOf(platformFromRef(a.ref));
      const ib = PREFERRED_PLATFORM_ORDER.indexOf(platformFromRef(b.ref));
      return (ia === -1 ? 999 : ia) - (ib === -1 ? 999 : ib);
    });
  }, [connectors]);

  const catalogConnector = useMemo(
    () =>
      connectors.find(
        (c) => platformFromRef(c.ref) === platform || c.ref === `remote-${platform}`,
      ) ?? null,
    [connectors, platform],
  );

  const editingBinding = useMemo(
    () => (editingId ? agentBindings.find((b) => b.id === editingId) ?? null : null),
    [agentBindings, editingId],
  );

  // Load
  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    setRemoteError("");
    try {
      const [connResult, models, cloud] = await Promise.all([
        api<{ connectors: ConnectorView[] }>(
          `/api/connectors?scope=tenant${spaceId ? `&spaceId=${encodeURIComponent(spaceId)}` : ""}`,
        ),
        listChatModels(),
        agentId ? getCloudConfig(agentId).catch(() => null) : Promise.resolve(null),
      ]);
      setChatModels(models);
      setAgentDefaultModel(cloud?.cloud.model?.trim() || cloud?.spaceDefaults?.model || null);
      setConnectors(connResult.connectors.filter(isChatSdkConnector));

      let remote: { bindings: Binding[]; webhookBaseUrl: string; initialized: boolean };
      try {
        remote = await api(
          `/api/remote-channels${spaceId ? `?spaceId=${encodeURIComponent(spaceId)}` : agentId ? `?agentId=${encodeURIComponent(agentId)}` : ""}`,
          { cacheTtlMs: false },
        );
        if (!remote.initialized) setRemoteError("远程通路尚未初始化");
      } catch (err) {
        remote = { bindings: [], webhookBaseUrl: "", initialized: false };
        setRemoteError(safeConnectionText(err));
      }
      setAllBindings(remote.bindings);
      setWebhookBaseUrl(remote.webhookBaseUrl);
    } catch (err) {
      const msg = safeConnectionText(err);
      setLoadError(msg);
      toast.error(msg);
    } finally {
      setLoading(false);
    }
  }, [agentId, spaceId]);

  useEffect(() => {
    void load();
  }, [load]);

  // Handle direct deep-link opening from Plugins Studio
  useEffect(() => {
    if (loading) return;
    if (initialBindingId) {
      const found = agentBindings.find((b) => b.id === initialBindingId);
      if (found) {
        setEditingId(found.id);
        setPlatform(found.platform);
        setGeneratedSecrets({});
        setSheetOpen(true);
      }
      onInitialHandled?.();
      return;
    }
    if (initialPlatform) {
      const existing = agentBindings.find((b) => b.platform === initialPlatform);
      if (existing) {
        setEditingId(existing.id);
        setPlatform(existing.platform);
      } else {
        setEditingId(null);
        setPlatform(initialPlatform);
      }
      setGeneratedSecrets({});
      setSheetOpen(true);
      onInitialHandled?.();
    }
  }, [loading, initialPlatform, initialBindingId, agentBindings, onInitialHandled]);

  useEffect(() => {
    return subscribePlatformEvents((ev) => {
      if (ev.type !== "connector_notice") return;
      if (
        ev.agentId &&
        (spaceId ? !agents.some((agent) => agent.id === ev.agentId) : ev.agentId !== agentId)
      ) {
        return;
      }
      if (ev.level === "error") toast.error(safeConnectionText(ev.message));
      else if (ev.level === "warn") toast.warning(safeConnectionText(ev.message));
      else toast.message(safeConnectionText(ev.message));
    });
  }, [agentId, spaceId, agents]);

  // Sync draft when opening/switching binding or platform
  useEffect(() => {
    if (editingBinding) {
      setReplyAgentId(editingBinding.agentId || defaultReplyAgentId);
      setEnabled(editingBinding.enabled);
      setPlatform(editingBinding.platform);
      setLabelDraft(
        editingBinding.label || platformLabels[editingBinding.platform] || editingBinding.platform,
      );
      setProfileDraft({});
      setAllowAll(editingBinding.settings.allowAll === true);
      const users = (editingBinding.settings.allowedUsers ?? []).join("\n");
      setAllowedUsers(users);
      const savedModel = editingBinding.settings.model ?? "";
      setModel(savedModel);
      setModelRouteId(editingBinding.settings.modelRouteId ?? null);
      const defaultLabel = platformLabels[editingBinding.platform] || editingBinding.platform;
      setShowMoreOptions(
        Boolean(savedModel) ||
          Boolean(users.trim()) ||
          Boolean(editingBinding.label && editingBinding.label !== defaultLabel),
      );
      return;
    }
    if (platform) {
      setReplyAgentId(defaultReplyAgentId);
      setEnabled(Boolean(defaultReplyAgentId));
      setLabelDraft(platformLabels[platform] ?? platform);
      setProfileDraft({});
      setAllowAll(false);
      setAllowedUsers("");
      setModel("");
      setModelRouteId(null);
      setShowMoreOptions(false);
    }
  }, [editingBinding, platform, defaultReplyAgentId]);

  function openAdd() {
    setEditingId(null);
    setPlatform("");
    setGeneratedSecrets({});
    setSheetOpen(true);
  }
  function openBinding(b: Binding) {
    setEditingId(b.id);
    setPlatform(b.platform);
    setGeneratedSecrets({});
    setSheetOpen(true);
  }
  function closeSheet() {
    setSheetOpen(false);
    setEditingId(null);
    setPlatform("");
    setGeneratedSecrets({});
  }

  async function copyText(key: string, text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      toast.success(`${label}已复制`);
      setTimeout(() => {
        setCopiedKey((cur) => (cur === key ? null : cur));
      }, 1800);
    } catch {
      toast.error("复制失败，请允许访问剪贴板后重试");
    }
  }

  async function save() {
    if (!platform) return;
    // Validate required fields on creation
    if (!editingId) {
      for (const f of credentialFields) {
        if (f.required && !profileDraft[f.key]?.trim()) {
          toast.error(`请填写 ${f.label}`);
          return;
        }
      }
    }
    setSaving(true);
    try {
      if (!model && !agentDefaultModel && !chatModels.length) {
        toast.warning("当前 Space 暂无可用的对话模型");
      }
      const payload = {
        ...(spaceId ? { spaceId } : {}),
        agentId: replyAgentId,
        platform,
        label: labelDraft.trim() || platformLabels[platform] || platform,
        enabled: enabled && Boolean(replyAgentId),
        credentials: profileDraft,
        credentialsEnabled: true,
        settings: {
          allowAll,
          allowedUsers: allowedUsers
            .split(/[\n,;]+/)
            .map((s) => s.trim())
            .filter(Boolean),
          pendingUsers: editingBinding?.settings.pendingUsers ?? [],
          ...(model ? { model, modelRouteId } : { model: "", modelRouteId: null }),
        },
      };
      const res = await api<{ binding: Binding; generatedSecrets?: Record<string, string> }>(
        editingId ? `/api/remote-channels/${editingId}` : "/api/remote-channels",
        { method: editingId ? "PATCH" : "POST", json: payload },
      );
      setAllBindings((cur) => [...cur.filter((b) => b.id !== res.binding.id), res.binding]);
      setEditingId(res.binding.id);
      setProfileDraft({});
      if (res.generatedSecrets && Object.keys(res.generatedSecrets).length > 0) {
        setGeneratedSecrets(res.generatedSecrets);
      }
      if (res.binding.webhookStatus === "active") {
        toast.success(
          res.binding.botUsername
            ? `已连接 @${res.binding.botUsername}，Webhook 已自动就绪`
            : "已保存并自动完成 Webhook 配置",
        );
      } else if (res.binding.webhookError) {
        toast.warning(res.binding.webhookError);
      } else {
        toast.success(editingId ? "已保存" : "已添加");
      }
      await load();
      onChanged?.();
    } catch (err) {
      toast.error(safeConnectionText(err, Object.values(profileDraft)));
    } finally {
      setSaving(false);
    }
  }

  async function syncWebhook() {
    if (!editingId) return;
    setSyncingWebhook(true);
    try {
      const res = await api<{ ok: boolean; binding: Binding }>(
        `/api/remote-channels/${editingId}/webhook/sync`,
        { method: "POST", json: {} },
      );
      setAllBindings((cur) => [...cur.filter((b) => b.id !== res.binding.id), res.binding]);
      if (res.binding.webhookStatus === "active") {
        toast.success("Webhook 已同步就绪");
      } else if (res.binding.webhookError) {
        toast.warning(res.binding.webhookError);
      } else {
        toast.success("Webhook 状态已更新");
      }
    } catch (err) {
      toast.error(safeConnectionText(err, Object.values(profileDraft)));
    } finally {
      setSyncingWebhook(false);
    }
  }

  async function remove() {
    if (!editingId) return;
    if (
      !(await confirm({
        title: "删除平台绑定？",
        description: "凭据与绑定将一并移除，自动注册的 Webhook 也会自动解绑。",
        confirmLabel: "删除",
        destructive: true,
      }))
    ) {
      return;
    }
    setSaving(true);
    try {
      await api(`/api/remote-channels/${editingId}`, { method: "DELETE" });
      closeSheet();
      toast.success("已删除");
      await load();
      onChanged?.();
    } catch (err) {
      toast.error(safeConnectionText(err, Object.values(profileDraft)));
    } finally {
      setSaving(false);
    }
  }

  async function approvePending(userKey: string) {
    if (!editingId) return;
    setSaving(true);
    try {
      const res = await api<{ binding: Binding }>(
        `/api/remote-channels/${editingId}/access/approve`,
        { method: "POST", json: { userKey } },
      );
      setAllBindings((cur) => [...cur.filter((b) => b.id !== res.binding.id), res.binding]);
      toast.success(`已批准 ${userKey}`);
    } catch (err) {
      toast.error(safeConnectionText(err, Object.values(profileDraft)));
    } finally {
      setSaving(false);
    }
  }

  async function denyPending(userKey: string) {
    if (!editingId) return;
    setSaving(true);
    try {
      const res = await api<{ binding: Binding }>(
        `/api/remote-channels/${editingId}/access/deny`,
        { method: "POST", json: { userKey } },
      );
      setAllBindings((cur) => [...cur.filter((b) => b.id !== res.binding.id), res.binding]);
      toast.success(`已拒绝 ${userKey}`);
    } catch (err) {
      toast.error(safeConnectionText(err, Object.values(profileDraft)));
    } finally {
      setSaving(false);
    }
  }

  const isAutoWebhook =
    editingBinding?.autoWebhook ?? AUTO_WEBHOOK_PLATFORMS.has(platform);
  const webhookUrl =
    editingBinding?.webhookUrl ||
    (platform !== "zakurabot" && editingId && webhookBaseUrl
      ? `${webhookBaseUrl}/${editingId}/webhook`
      : "");
  const defaultModelLabel =
    agentDefaultModel ||
    chatModels.find((m) => m.isDefault)?.name ||
    chatModels.find((m) => m.isDefault)?.alias ||
    "Space 自动路由";

  const credentialFields = useMemo(
    () => (catalogConnector?.auth.fields ?? []) as ConnectorOauthField[],
    [catalogConnector],
  );

  const modelItems = useMemo<ModelRouteSelectorItem[]>(() => {
    const items: ModelRouteSelectorItem[] = [
      { value: FOLLOW_DEFAULT, label: "跟随默认", hint: defaultModelLabel, keywords: ["default", "默认"] },
      ...chatModels.map((m) => ({
        value: m.alias,
        label: m.name,
        hint: m.upstream,
        keywords: [m.alias, m.upstream ?? ""].filter(Boolean),
        providers: m.providers,
      })),
    ];
    if (model && model !== FOLLOW_DEFAULT && !chatModels.some((m) => m.alias === model)) {
      items.push({ value: model, label: model, keywords: [], providers: [] });
    }
    return items;
  }, [chatModels, defaultModelLabel, model]);

  // =========================================================================
  // Render
  // =========================================================================

  if (loading) {
    return (
      <div className="flex min-h-32 items-center justify-center text-sm text-muted-foreground">
        <Loader2 className="mr-2 size-4 animate-spin" />
        加载中…
      </div>
    );
  }

  if (loadError) {
    return (
      <div className="py-4">
        <p className="mb-3 text-sm text-muted-foreground">{loadError}</p>
        <Button size="sm" variant="outline" onClick={() => void load()}>
          重试
        </Button>
      </div>
    );
  }

  return (
    <>
      {remoteError ? (
        <div className="mb-4 text-sm text-destructive">
          {remoteError}
        </div>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-2">
        {!agentBindings.length && <p className="text-sm text-muted-foreground">尚未接入消息平台</p>}
        <Button size="sm" className="ml-auto" onClick={openAdd}><Plus />添加平台</Button>
      </div>
      <div className="space-y-1">
        {agentBindings.map((b) => {
          const pendingCount = b.settings.pendingUsers?.length ?? 0;
          const hasWebhookIssue =
            b.enabled &&
            (b.webhookStatus === "error" || b.webhookStatus === "pending_https");
          const replyName = b.agentId
            ? agents.find((a) => a.id === b.agentId)?.name ?? "已绑定 Agent"
            : "未指定 Agent";
          return (
            <button
              key={b.id}
              type="button"
              onClick={() => openBinding(b)}
              className="group flex w-full items-center gap-3 rounded-lg px-2 py-3 text-left transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring active:bg-selected"
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  <span className="truncate text-sm font-medium group-hover:underline underline-offset-2">
                    {b.label || platformLabels[b.platform] || b.platform}
                  </span>
                  {b.botUsername ? (
                    <span className="truncate text-xs text-muted-foreground">
                      @{b.botUsername}
                    </span>
                  ) : null}
                  {pendingCount > 0 ? (
                    <span className="shrink-0 text-sm">待审批 {pendingCount}</span>
                  ) : null}
                </div>
                <p className="mt-1 flex text-[13px] text-muted-foreground">
                  <span className="truncate">
                    {replyName} ·{" "}
                    {!b.enabled
                      ? "未启用"
                      : hasWebhookIssue
                        ? "待同步公网 HTTPS"
                        : b.webhookStatus === "active"
                          ? "Webhook 已就绪"
                          : "已启用"}
                  </span>
                </p>
              </div>
              <ChevronRight className="size-3.5 shrink-0 text-muted-foreground transition-colors group-hover:text-foreground" />
            </button>
          );
        })}

      </div>

      {/* ---- Sheet ---- */}
      <Sheet open={sheetOpen} onOpenChange={(o) => !o && closeSheet()}>
        <SheetContent side="right" className="data-[side=right]:w-full overflow-y-auto [overflow-wrap:anywhere] sm:max-w-md sm:border-l">
          <SheetHeader className="flex-row flex-wrap items-center justify-between gap-2 pr-12">
            <SheetTitle>
              {editingBinding
                ? editingBinding.label || platformLabels[platform] || platform
                : platform
                  ? `连接 ${platformLabels[platform] ?? platform}`
                  : "选择消息平台"}
            </SheetTitle>
            {!editingId && platform && (
              <Button type="button" size="sm" variant="ghost" onClick={() => setPlatform("")}>
                更换平台
              </Button>
            )}
          </SheetHeader>

          <div className="flex flex-col gap-5 px-4 pb-6">
            {!editingId && !platform && (
                <div className="space-y-1">
                  {!remotePlatforms.length && <p className="text-sm text-muted-foreground">暂无可用平台，请检查连接器配置。</p>}
                  {remotePlatforms.map((c) => {
                    const p = platformFromRef(c.ref);
                    return (
                      <button
                        key={c.ref}
                        type="button"
                        onClick={() => setPlatform(p)}
                        className="flex w-full items-center gap-3 rounded-lg px-3 py-3 text-left transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring active:bg-selected"
                      >
                        <span className="text-sm font-medium">
                          {platformLabels[p] ?? c.name}
                        </span>
                      </button>
                    );
                  })}
                </div>
            )}

            {/* Pending user approvals — surfaced right at the top when present */}
            {platform &&
            editingBinding &&
            !allowAll &&
            (editingBinding.settings.pendingUsers?.length ?? 0) > 0 ? (
              <PendingUsers
                users={editingBinding.settings.pendingUsers!}
                saving={saving}
                onApprove={(k) => void approvePending(k)}
                onDeny={(k) => void denyPending(k)}
              />
            ) : null}

            {/* Form */}
            {platform && catalogConnector ? (
              <>
                {/* 1. Primary Credential fields — front and center */}
                {credentialFields.length > 0 ? (
                  <div className="space-y-3">
                    {credentialFields.map((field) => (
                      <CredentialField
                        key={field.key}
                        field={field}
                        value={profileDraft[field.key] ?? ""}
                        configured={editingBinding?.configuredFields.includes(field.key) ?? false}
                        onChange={(v) => setProfileDraft((d) => ({ ...d, [field.key]: v }))}
                      />
                    ))}
                    <div className="flex items-center justify-between gap-2 text-[13px] text-muted-foreground">
                      <span>
                        {platform === "telegram"
                          ? "从 @BotFather 获取 Token，仅支持 Webhook 推送。"
                          : isAutoWebhook
                            ? "保存后自动向平台注册 Webhook"
                            : ""}
                      </span>
                      {catalogConnector.auth.docsUrl ? (
                        <a
                          href={catalogConnector.auth.docsUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex shrink-0 items-center gap-1 hover:text-foreground"
                        >
                          文档
                          <ExternalLink className="size-3" />
                        </a>
                      ) : null}
                    </div>
                  </div>
                ) : null}

                {/* 2. Reply Agent & Enable Toggle */}
                <div className="space-y-2.5">
                  {!(agentId && agents.length === 1) ? (
                    <div className="space-y-2">
                      <Label htmlFor="channel-reply-agent">回复 Agent</Label>
                      <AgentSelect
                        id="channel-reply-agent"
                        label="回复 Agent"
                        agents={agents}
                        value={replyAgentId || "__none__"}
                        extraOption={{ value: "__none__", label: "暂不指定" }}
                        onChange={(selected) => {
                          const nextId = selected === "__none__" ? "" : selected;
                          const wasEmpty = !replyAgentId;
                          setReplyAgentId(nextId);
                          if (!nextId) setEnabled(false);
                          else if (wasEmpty && !editingId) setEnabled(true);
                        }}
                      />
                      {agents.length === 0 ? (
                        <p className="text-xs text-muted-foreground">
                          请先创建 Agent 再启用渠道。凭据可先保存。
                        </p>
                      ) : null}
                    </div>
                  ) : null}

                  {editingId ? (
                    <div className="flex items-center justify-between gap-3 pt-0.5">
                      <Label htmlFor="channel-enabled" className="cursor-pointer">
                        启用渠道
                      </Label>
                      <Switch
                        id="channel-enabled"
                        checked={enabled}
                        disabled={!replyAgentId}
                        onCheckedChange={setEnabled}
                      />
                    </div>
                  ) : null}
                </div>

                {/* 3. Access Policy */}
                {platform !== "zakurabot" ? (
                  <div className="space-y-2">
                    <div className="flex items-center justify-between gap-3">
                      <div>
                        <Label htmlFor="channel-allow-all" className="cursor-pointer">
                          开放访问
                        </Label>
                        <p className="text-xs text-muted-foreground">
                          {allowAll
                            ? "允许所有能向该机器人发消息的用户触发回复"
                            : "仅白名单用户可对话。新用户发消息后可在此批准。"}
                        </p>
                      </div>
                      <Switch
                        id="channel-allow-all"
                        checked={allowAll}
                        onCheckedChange={setAllowAll}
                      />
                    </div>
                  </div>
                ) : null}

                {/* 4. Webhook Status (Auto-Webhook vs Copyable Webhook) */}
                {editingId && platform !== "zakurabot" ? (
                  isAutoWebhook ? (
                    <div className="space-y-2 rounded-xl bg-surface-2 p-3 text-sm">
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex items-center gap-1.5 font-medium text-foreground">
                          {editingBinding?.webhookStatus === "active" ? (
                            <CheckCircle2 className="size-3.5 text-foreground shrink-0" />
                          ) : editingBinding?.webhookError ? (
                            <AlertCircle className="size-3.5 text-destructive shrink-0" />
                          ) : null}
                          <span>
                            {editingBinding?.webhookStatus === "active"
                              ? `Webhook 已自动配置${editingBinding.botUsername ? ` (@${editingBinding.botUsername})` : ""}`
                              : editingBinding?.webhookStatus === "disabled"
                                ? "渠道已停用（Webhook 已解绑）"
                                : "Webhook 待同步"}
                          </span>
                        </div>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          className="h-6 px-2 text-xs"
                          disabled={syncingWebhook || saving || !editingBinding?.enabled}
                          onClick={() => void syncWebhook()}
                        >
                          <RefreshCw
                            className={cn("size-3", syncingWebhook && "animate-spin")}
                          />
                          重新同步
                        </Button>
                      </div>
                      {editingBinding?.webhookError ? (
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          {safeConnectionText(editingBinding.webhookError)}
                        </p>
                      ) : null}
                    </div>
                  ) : webhookUrl ? (
                    <div className="space-y-3 rounded-xl bg-surface-2 p-3">
                      <div className="space-y-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-xs font-medium text-foreground">
                            Webhook 回调地址
                          </span>
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            className="h-6 px-2 text-xs"
                            onClick={() => void copyText("webhookUrl", webhookUrl, "Webhook 地址")}
                          >
                            {copiedKey === "webhookUrl" ? (
                              <Check className="size-3" />
                            ) : (
                              <Copy className="size-3" />
                            )}
                            {copiedKey === "webhookUrl" ? "已复制" : "复制"}
                          </Button>
                        </div>
                        <code className="block break-all rounded bg-background/80 px-2 py-1.5 font-mono text-xs text-muted-foreground">
                          {safeConnectionText(webhookUrl)}
                        </code>
                      </div>

                      {Object.entries(generatedSecrets).map(([k, secretVal]) => (
                        <div key={k} className="space-y-1 pt-2">
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-xs font-medium text-foreground">
                              {generatedSecretLabels[k] ?? k}（仅本次可复制）
                            </span>
                            <Button
                              type="button"
                              size="sm"
                              variant="ghost"
                              className="h-6 px-2 text-xs"
                              onClick={() =>
                                void copyText(k, secretVal, generatedSecretLabels[k] ?? k)
                              }
                            >
                              {copiedKey === k ? (
                                <Check className="size-3" />
                              ) : (
                                <Copy className="size-3" />
                              )}
                              {copiedKey === k ? "已复制" : "复制"}
                            </Button>
                          </div>
                        </div>
                      ))}
                    </div>
                  ) : null
                ) : null}

                {/* 5. Collapsible Advanced Options (Custom Label, Model Override, Pre-filled Allowlist) */}
                <div>
                  <button
                    type="button"
                    aria-expanded={showMoreOptions}
                    onClick={() => setShowMoreOptions((v) => !v)}
                    className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
                  >
                    <ChevronDown
                      className={cn(
                        "size-3.5 transition-transform duration-150",
                        showMoreOptions && "rotate-180",
                      )}
                    />
                    显示名称和模型{!allowAll ? "、白名单" : ""}
                  </button>

                  {showMoreOptions ? (
                    <div className="mt-3 space-y-4 rounded-xl bg-surface-2 p-3">
                      <div className="space-y-1">
                        <Label htmlFor="binding-label">显示名称</Label>
                        <Input
                          id="binding-label"
                          value={labelDraft}
                          onChange={(e) => setLabelDraft(e.target.value)}
                          placeholder={platformLabels[platform] ?? platform}
                        />
                      </div>

                      <div className="space-y-1">
                        <Label>回复模型</Label>
                        <ModelRouteSelector
                          items={modelItems}
                          value={model.trim() ? model : FOLLOW_DEFAULT}
                          routeId={model ? modelRouteId : null}
                          onSelectionChange={(a, r) => {
                            if (!a || a === FOLLOW_DEFAULT) {
                              setModel("");
                              setModelRouteId(null);
                              return;
                            }
                            setModel(a);
                            setModelRouteId(r);
                          }}
                          disabled={chatModels.length === 0}
                          placeholder="跟随默认"
                          className="h-9 max-w-none w-full justify-between rounded-md border border-input bg-transparent px-3 font-normal text-foreground"
                        />
                      </div>

                      {!allowAll && platform !== "zakurabot" ? (
                        <div className="space-y-1">
                          <Label htmlFor="sheet-allowed">白名单用户 ID</Label>
                          <Textarea
                            id="sheet-allowed"
                            value={allowedUsers}
                            onChange={(e) => setAllowedUsers(e.target.value)}
                            placeholder="每行一个平台用户 ID（可留空，发送首条消息后在待审批中一键批准）"
                            rows={2}
                          />
                        </div>
                      ) : null}
                    </div>
                  ) : null}
                </div>

                {/* Actions */}
                <div className="flex items-center gap-2 pt-1">
                  <Button className="flex-1" onClick={() => void save()} disabled={saving}>
                    {saving ? <Loader2 className="animate-spin" /> : <Save />}
                    {editingId ? "保存" : isAutoWebhook ? "保存并自动连接" : "保存并生成 Webhook"}
                  </Button>
                  {editingId ? (
                    <Button
                      variant="ghost"
                      size="icon"
                      className="text-destructive hover:text-destructive shrink-0"
                      onClick={() => void remove()}
                      disabled={saving}
                      title="删除"
                    >
                      <Trash2 />
                    </Button>
                  ) : null}
                </div>
              </>
            ) : platform && !catalogConnector ? (
              <p className="text-sm text-muted-foreground">找不到该平台的连接器定义。</p>
            ) : null}
          </div>
        </SheetContent>
      </Sheet>
    </>
  );
}

// ---------------------------------------------------------------------------
// Sub-components
// ---------------------------------------------------------------------------

function CredentialField({
  field,
  value,
  configured,
  onChange,
}: {
  field: ConnectorOauthField;
  value: string;
  configured: boolean;
  onChange: (v: string) => void;
}) {
  const placeholder = configured
    ? "已保存；留空保持原值"
    : field.placeholder ?? field.defaultValue ?? "";

  if (field.type === "boolean") {
    return (
      <div className="flex items-center justify-between gap-3">
        <Label>{field.label}</Label>
        <Switch aria-label={field.label} checked={value === "true"} onCheckedChange={(c) => onChange(String(c))} />
      </div>
    );
  }

  if (field.type === "select") {
    const options = (field.options ?? []).filter((o) => o.value !== "");
    const currentValue = value || field.defaultValue || "";
    return (
      <div className="space-y-1">
        <Label>{field.label}</Label>
        <Select
          value={currentValue || null}
          items={options.map((o) => ({ value: o.value, label: o.label }))}
          onValueChange={(next) => onChange(next ?? "")}
        >
          <SelectTrigger className="w-full" aria-label={field.label}>
            <SelectValue placeholder="请选择…" />
          </SelectTrigger>
          <SelectContent>
            {options.map((o) => (
              <SelectItem key={o.value} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {field.help ? <p className="text-xs text-muted-foreground">{field.help}</p> : null}
      </div>
    );
  }

  if (field.type === "textarea") {
    return (
      <div className="space-y-1">
        <Label>
          {field.label}
          {field.required && !configured ? " *" : ""}
        </Label>
        <Textarea
          aria-label={field.label}
          className={/key|secret|password|token/i.test(field.key) ? "[-webkit-text-security:disc]" : undefined}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={placeholder}
          rows={3}
        />
        {field.help ? <p className="text-xs text-muted-foreground">{field.help}</p> : null}
      </div>
    );
  }

  return (
    <div className="space-y-1">
      <Label>
        {field.label}
        {field.required && !configured ? " *" : ""}
      </Label>
      <Input
        aria-label={field.label}
        type={field.type === "secret" || /privatekey|apikey|secret|password|token/i.test(field.key) ? "password" : "text"}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        autoComplete="off"
      />
      {field.help ? <p className="text-xs text-muted-foreground">{field.help}</p> : null}
    </div>
  );
}

function PendingUsers({
  users,
  saving,
  onApprove,
  onDeny,
}: {
  users: Array<{ userKey: string; email?: string; displayName?: string; requestedAt: string }>;
  saving: boolean;
  onApprove: (k: string) => void;
  onDeny: (k: string) => void;
}) {
  return (
    <div className="space-y-2">
      <div className="text-xs font-medium text-foreground">待审批访问申请（{users.length}）</div>
      <ul className="space-y-1 rounded-xl bg-surface-2 py-1">
        {users.map((u) => (
          <li key={u.userKey} className="flex items-center justify-between gap-2 px-3 py-2">
            <div className="min-w-0 text-xs">
              <div className="truncate font-medium">{u.userKey}</div>
              <div className="truncate text-muted-foreground">
                {[u.displayName, u.email].filter(Boolean).join(" · ")}
              </div>
            </div>
            <div className="flex shrink-0 gap-1">
              <Button size="sm" variant="outline" disabled={saving} onClick={() => onApprove(u.userKey)}>
                批准
              </Button>
              <Button size="sm" variant="ghost" disabled={saving} onClick={() => onDeny(u.userKey)}>
                拒绝
              </Button>
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}
