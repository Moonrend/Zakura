"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Check, Copy, ExternalLink } from "lucide-react";
import { toast } from "sonner";
import { safeConnectionText } from "@/lib/connection-text";
import { AgentSelect } from "@/components/agent-select";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import {
  ListGroup,
  ListRow,
  SettingsLoadError,
  SettingsRow,
  switchLabelHidden,
} from "@/components/settings-shell";
import { ListSkeleton, modelSelectTriggerClass } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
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

  // Connection dialog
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
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [notice, setNotice] = useState<{ text: string; error?: boolean } | null>(null);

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

  function openPlatform(p: string) {
    setEditingId(null);
    setPlatform(p);
    setGeneratedSecrets({});
    setConfirmingDelete(false);
    setNotice(null);
    setSheetOpen(true);
  }
  function openBinding(b: Binding) {
    setEditingId(b.id);
    setPlatform(b.platform);
    setGeneratedSecrets({});
    setConfirmingDelete(false);
    setNotice(null);
    setSheetOpen(true);
  }
  function closeSheet() {
    setSheetOpen(false);
    setEditingId(null);
    setPlatform("");
    setGeneratedSecrets({});
    setConfirmingDelete(false);
    setNotice(null);
  }

  async function copyText(key: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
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
          setNotice({ text: `请填写 ${f.label}`, error: true });
          return;
        }
      }
    }
    setSaving(true);
    setNotice(null);
    try {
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
      const secrets = Boolean(res.generatedSecrets && Object.keys(res.generatedSecrets).length);
      const webhookPending = !res.binding.autoWebhook && !AUTO_WEBHOOK_PLATFORMS.has(res.binding.platform);
      await load();
      onChanged?.();
      // An edit is done once saved. A new connection stays open: the webhook
      // address and one-time secrets below are the next thing to copy.
      if (editingId && !secrets && !res.binding.webhookError) {
        closeSheet();
        return;
      }
      if (res.binding.webhookError) {
        setNotice({ text: safeConnectionText(res.binding.webhookError), error: true });
      } else if (res.binding.webhookStatus === "active") {
        setNotice({
          text: res.binding.botUsername
            ? `已连接 @${res.binding.botUsername}，Webhook 已自动就绪。`
            : "已连接，Webhook 已自动就绪。",
        });
      } else if (webhookPending) {
        setNotice({ text: "已连接。把下面的回调地址填到平台后台即可开始收消息。" });
      } else {
        setNotice({ text: "已连接。" });
      }
      if (!model && !agentDefaultModel && !chatModels.length) {
        setNotice({ text: "当前 Space 暂无可用的对话模型，Bot 暂时无法回复。", error: true });
      }
    } catch (err) {
      setNotice({ text: safeConnectionText(err, Object.values(profileDraft)), error: true });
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
      setNotice(null);
    } catch (err) {
      setNotice({ text: safeConnectionText(err, Object.values(profileDraft)), error: true });
    } finally {
      setSyncingWebhook(false);
    }
  }

  async function remove() {
    if (!editingId) return;
    setSaving(true);
    try {
      await api(`/api/remote-channels/${editingId}`, { method: "DELETE" });
      closeSheet();
      await load();
      onChanged?.();
    } catch (err) {
      setConfirmingDelete(false);
      setNotice({ text: safeConnectionText(err, Object.values(profileDraft)), error: true });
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
    } catch (err) {
      setNotice({ text: safeConnectionText(err, Object.values(profileDraft)), error: true });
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
    } catch (err) {
      setNotice({ text: safeConnectionText(err, Object.values(profileDraft)), error: true });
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

  if (loading) return <ListSkeleton rows={3} />;

  if (loadError) {
    return <SettingsLoadError label="消息平台" error={loadError} onRetry={() => void load()} />;
  }

  const bindingTitle = (b: Binding) => b.label || platformLabels[b.platform] || b.platform;
  const bindingState = (b: Binding) => {
    const hasWebhookIssue =
      b.enabled && (b.webhookStatus === "error" || b.webhookStatus === "pending_https");
    return !b.enabled
      ? "未启用"
      : hasWebhookIssue
        ? "待同步公网 HTTPS"
        : b.webhookStatus === "active"
          ? "Webhook 已就绪"
          : "已启用";
  };
  const pendingUsers = editingBinding?.settings.pendingUsers ?? [];
  const title = editingBinding
    ? bindingTitle(editingBinding)
    : `连接 ${platformLabels[platform] ?? platform}`;
  const hint =
    platform === "telegram"
      ? "从 @BotFather 获取 Token，仅支持 Webhook 推送。"
      : isAutoWebhook
        ? "保存后自动向平台注册 Webhook。"
        : "保存后生成回调地址，填到平台后台。";

  return (
    <div className="flex min-w-0 flex-col gap-6">
      {remoteError ? (
        <p role="alert" className="text-caption text-destructive">{remoteError}</p>
      ) : null}

      {agentBindings.length > 0 ? (
        <ListGroup aria-label="已连接的平台">
          {agentBindings.map((b) => {
            const pendingCount = b.settings.pendingUsers?.length ?? 0;
            const replyName = b.agentId
              ? agents.find((a) => a.id === b.agentId)?.name ?? "已绑定 Agent"
              : "未指定 Agent";
            return (
              <ListRow
                key={b.id}
                aria-haspopup="dialog"
                onClick={() => openBinding(b)}
                title={b.botUsername ? <>{bindingTitle(b)}<span className="ml-2 font-normal text-caption text-muted-foreground">@{b.botUsername}</span></> : bindingTitle(b)}
                description={`由 ${replyName} 回复`}
                meta={pendingCount > 0 ? <span className="text-foreground">{pendingCount} 人待批准</span> : bindingState(b)}
              />
            );
          })}
        </ListGroup>
      ) : null}

      <div className="flex flex-col gap-2">
        <h3 className="text-body font-medium">{agentBindings.length ? "连接其他平台" : "选择平台"}</h3>
        {remotePlatforms.length ? (
          <ListGroup aria-label="可连接的平台">
            {remotePlatforms.map((c) => {
              const p = platformFromRef(c.ref);
              return (
                <ListRow
                  key={c.ref}
                  title={platformLabels[p] ?? c.name}
                  actions={
                    <Button variant="secondary" size="compact" onClick={() => openPlatform(p)}>
                      连接
                    </Button>
                  }
                />
              );
            })}
          </ListGroup>
        ) : (
          <p className="text-caption text-muted-foreground">暂无可用平台，请检查连接器配置。</p>
        )}
      </div>

      <Dialog open={sheetOpen} onOpenChange={(o) => { if (!o && !saving) closeSheet(); }}>
        <DialogContent size="lg" className="max-h-[calc(100dvh-2rem)] overflow-y-auto wrap-anywhere">
          <DialogHeader>
            <DialogTitle className="pr-8">{title}</DialogTitle>
            <DialogDescription>
              {hint}
              {catalogConnector?.auth.docsUrl ? (
                <a
                  href={catalogConnector.auth.docsUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="ml-1 inline-flex items-center gap-1 rounded-[2px] text-foreground underline underline-offset-2"
                >
                  文档
                  <ExternalLink aria-hidden="true" className="size-3" />
                </a>
              ) : null}
            </DialogDescription>
          </DialogHeader>

          {platform && catalogConnector ? (
            <form
              className="flex flex-col gap-4"
              onSubmit={(event) => {
                event.preventDefault();
                void save();
              }}
            >
              {editingBinding && !allowAll && pendingUsers.length > 0 ? (
                <PendingUsers
                  users={pendingUsers}
                  saving={saving}
                  onApprove={(k) => void approvePending(k)}
                  onDeny={(k) => void denyPending(k)}
                />
              ) : null}

              {credentialFields.map((field) => (
                <CredentialField
                  key={field.key}
                  field={field}
                  value={profileDraft[field.key] ?? ""}
                  configured={editingBinding?.configuredFields.includes(field.key) ?? false}
                  onChange={(v) => setProfileDraft((d) => ({ ...d, [field.key]: v }))}
                />
              ))}

              {!(agentId && agents.length === 1) ? (
                <Field>
                  <FieldLabel htmlFor="channel-reply-agent">回复 Agent</FieldLabel>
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
                    <FieldDescription>请先创建 Agent 再启用渠道。凭据可先保存。</FieldDescription>
                  ) : null}
                </Field>
              ) : null}

              <div className="flex flex-col [&>*:not(:first-child)]:border-t [&>*:not(:first-child)]:border-border">
                {editingId ? (
                  <SettingsRow label="启用渠道" description={replyAgentId ? "关闭后不再接收和回复这个平台的消息。" : "指定回复 Agent 后才能启用。"}>
                    <Switch
                      label="启用渠道"
                      className={switchLabelHidden}
                      checked={enabled}
                      disabled={!replyAgentId}
                      onToggle={() => setEnabled(!enabled)}
                    />
                  </SettingsRow>
                ) : null}
                {platform !== "zakurabot" ? (
                  <SettingsRow
                    label="开放访问"
                    description={allowAll ? "所有能向这个机器人发消息的用户都会得到回复。" : "只回复白名单用户。新用户发消息后可以在这里批准。"}
                  >
                    <Switch
                      label="开放访问"
                      className={switchLabelHidden}
                      checked={allowAll}
                      onToggle={() => setAllowAll(!allowAll)}
                    />
                  </SettingsRow>
                ) : null}
                {editingId && platform !== "zakurabot" && isAutoWebhook ? (
                  <SettingsRow
                    label={
                      editingBinding?.webhookStatus === "active"
                        ? `Webhook 已自动配置${editingBinding.botUsername ? `（@${editingBinding.botUsername}）` : ""}`
                        : editingBinding?.webhookStatus === "disabled"
                          ? "渠道已停用，Webhook 已解绑"
                          : "Webhook 待同步"
                    }
                    description={
                      editingBinding?.webhookError ? (
                        <span className="text-destructive">{safeConnectionText(editingBinding.webhookError)}</span>
                      ) : undefined
                    }
                  >
                    <Button
                      type="button"
                      size="compact"
                      variant="secondary"
                      loading={syncingWebhook}
                      disabled={saving || !editingBinding?.enabled}
                      onClick={() => void syncWebhook()}
                    >
                      重新同步
                    </Button>
                  </SettingsRow>
                ) : null}
              </div>

              {editingId && platform !== "zakurabot" && !isAutoWebhook && webhookUrl ? (
                <div className="flex flex-col gap-3">
                  <InputCopy label="Webhook 回调地址" value={safeConnectionText(webhookUrl)} className="font-mono" />
                  {Object.entries(generatedSecrets).map(([k, secretVal]) => (
                    <div key={k} className="flex items-center justify-between gap-3">
                      <span className="min-w-0 text-body">
                        {generatedSecretLabels[k] ?? k}
                        <span className="block text-caption text-muted-foreground">只在这次显示，关闭后无法再复制。</span>
                      </span>
                      <Button
                        type="button"
                        size="compact"
                        variant="secondary"
                        leadingIcon={copiedKey === k ? Check : Copy}
                        onClick={() => void copyText(k, secretVal)}
                      >
                        {copiedKey === k ? "已复制" : "复制"}
                      </Button>
                    </div>
                  ))}
                </div>
              ) : null}

              <AdvancedFields key={`${editingId ?? platform}-${showMoreOptions}`} defaultOpen={showMoreOptions}>
                <Field>
                  <FieldLabel htmlFor="binding-label">显示名称</FieldLabel>
                  <Input
                    id="binding-label"
                    value={labelDraft}
                    onChange={(e) => setLabelDraft(e.target.value)}
                    placeholder={platformLabels[platform] ?? platform}
                  />
                </Field>
                <Field>
                  <FieldLabel>回复模型</FieldLabel>
                  <ModelRouteSelector
                    ariaLabel="选择回复模型"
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
                    className={`${modelSelectTriggerClass} w-full`}
                  />
                </Field>
                {!allowAll && platform !== "zakurabot" ? (
                  <Field>
                    <FieldLabel htmlFor="sheet-allowed">白名单用户 ID</FieldLabel>
                    <Textarea
                      id="sheet-allowed"
                      value={allowedUsers}
                      onChange={(e) => setAllowedUsers(e.target.value)}
                      placeholder="每行一个平台用户 ID"
                      rows={2}
                      className="font-mono"
                    />
                    <FieldDescription>可以留空，用户发来第一条消息后再批准。</FieldDescription>
                  </Field>
                ) : null}
              </AdvancedFields>

              {notice ? (
                <p role={notice.error ? "alert" : "status"} className={notice.error ? "text-caption text-destructive" : "text-caption text-muted-foreground"}>
                  {notice.text}
                </p>
              ) : null}

              <DialogFooter className="mt-2 flex-wrap items-center">
                {confirmingDelete ? (
                  <>
                    <p className="mr-auto min-w-0 flex-1 basis-48 text-caption text-pretty">
                      凭据与绑定一并移除，自动注册的 Webhook 也会解绑。
                    </p>
                    <Button type="button" variant="secondary" disabled={saving} onClick={() => setConfirmingDelete(false)}>
                      取消
                    </Button>
                    <Button type="button" variant="destructive" loading={saving} onClick={() => void remove()}>
                      删除连接
                    </Button>
                  </>
                ) : (
                  <>
                    {editingId ? (
                      <Button type="button" variant="ghost" className="mr-auto" disabled={saving} onClick={() => setConfirmingDelete(true)}>
                        删除连接
                      </Button>
                    ) : null}
                    <Button type="button" variant="secondary" disabled={saving} onClick={closeSheet}>
                      取消
                    </Button>
                    <Button type="submit" loading={saving}>
                      {editingId ? "保存" : isAutoWebhook ? "保存并连接" : "保存并生成 Webhook"}
                    </Button>
                  </>
                )}
              </DialogFooter>
            </form>
          ) : platform ? (
            <p className="text-body text-muted-foreground">找不到该平台的连接器定义。</p>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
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
  const id = `channel-field-${field.key}`;
  const placeholder = configured
    ? "已保存；留空保持原值"
    : field.placeholder ?? field.defaultValue ?? "";
  const label = `${field.label}${field.required && !configured ? " *" : ""}`;
  const help = field.help ? <FieldDescription>{field.help}</FieldDescription> : null;

  if (field.type === "boolean") {
    return (
      <Switch label={field.label} checked={value === "true"} onToggle={() => onChange(String(value !== "true"))} />
    );
  }

  if (field.type === "select") {
    const options = (field.options ?? []).filter((o) => o.value !== "");
    const currentValue = value || field.defaultValue || "";
    return (
      <Field>
        <FieldLabel htmlFor={id}>{field.label}</FieldLabel>
        <Select value={currentValue || undefined} onValueChange={(next) => onChange(next ?? "")}>
          <SelectTrigger id={id} className="w-full" placeholder="请选择" aria-label={field.label} />
          <SelectContent>
            {options.map((o, index) => (
              <SelectItem key={o.value} index={index} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {help}
      </Field>
    );
  }

  const secret = /key|secret|password|token/i.test(field.key);
  if (field.type === "textarea") {
    return (
      <Field>
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <Textarea
          id={id}
          className={secret ? "font-mono [-webkit-text-security:disc]" : undefined}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={placeholder}
          rows={3}
        />
        {help}
      </Field>
    );
  }

  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type={field.type === "secret" || /privatekey|apikey|secret|password|token/i.test(field.key) ? "password" : "text"}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        autoComplete="off"
      />
      {help}
    </Field>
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
    <div className="flex flex-col gap-1">
      <p className="text-body font-medium">{users.length} 人请求对话</p>
      <ul className="flex flex-col [&>*:not(:first-child)]:border-t [&>*:not(:first-child)]:border-border">
        {users.map((u) => (
          <li key={u.userKey} className="flex items-center justify-between gap-3 py-2">
            <div className="min-w-0">
              <div className="truncate font-mono text-body">{u.userKey}</div>
              {u.displayName || u.email ? (
                <div className="truncate text-caption text-muted-foreground">{u.displayName || u.email}</div>
              ) : null}
            </div>
            <div className="flex shrink-0 gap-1">
              <Button type="button" size="compact" variant="ghost" disabled={saving} onClick={() => onDeny(u.userKey)}>
                拒绝
              </Button>
              <Button type="button" size="compact" variant="secondary" disabled={saving} onClick={() => onApprove(u.userKey)}>
                批准
              </Button>
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}
