"use client";

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Check, Copy, ExternalLink, Plus } from "lucide-react";
import { toast } from "sonner";
import { safeConnectionText } from "@/lib/connection-text";
import { AgentSelect } from "@/components/agent-select";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import {
  EmptyState,
  ListGroup,
  ListRow,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { ListSkeleton } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox";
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
import { ApiError, api } from "@/lib/api";
import { DUPLICATE_BOT_CODE, defaultChannelName, duplicateBotMessage, sharedBotWarning } from "@/lib/remote-channels";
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
  createdAt?: string;
  /** Set on a connection that shares its bot with an older one (saved before duplicates were refused). */
  duplicateOf?: { id: string; label: string };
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

type Draft = { label: string; labelEdited: boolean; profile: Record<string, string> };

export function AgentPlatformsPanel({
  agentId,
  spaceId,
  memberAgents,
  initialPlatform,
  initialBindingId,
  onInitialHandled,
  onChanged,
  title = "消息连接",
  description = "在 Telegram、Slack 等平台上和 Agent 对话。同一个平台可以添加多个机器人。",
  notice: sectionNotice,
}: {
  agentId?: string;
  spaceId?: string;
  memberAgents?: Array<{ id: string; name: string }>;
  /** Opens the add dialog with this platform picked. */
  initialPlatform?: string | null;
  /** Opens this existing connection. */
  initialBindingId?: string | null;
  onInitialHandled?: () => void;
  onChanged?: () => void;
  title?: ReactNode;
  description?: ReactNode;
  /** A status line under the section header. */
  notice?: ReactNode;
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

  // Connection dialog. `adding` is fixed when the dialog opens so the title
  // stays put after the first save turns the new connection into an edit.
  const [sheetOpen, setSheetOpen] = useState(false);
  const [adding, setAdding] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [platform, setPlatform] = useState("");
  const [labelDraft, setLabelDraft] = useState("");
  const [labelEdited, setLabelEdited] = useState(false);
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
  // Typed values per platform while picking one in the add dialog.
  const draftsRef = useRef<Map<string, Draft>>(new Map());

  const agentBindings = useMemo(
    () =>
      allBindings
        .filter(
          (b) =>
            (agentId
              ? b.agentId === agentId
              : spaceId
                ? b.spaceId === spaceId
                : true) &&
            b.platform !== "email" &&
            b.platform !== "zakurabot",
        )
        // Oldest first, so a new connection lands at the end and nothing above it moves.
        .sort((a, b) => (a.createdAt ?? "").localeCompare(b.createdAt ?? "") || a.id.localeCompare(b.id)),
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

  const platformItems = useMemo(
    () =>
      remotePlatforms.map((c) => {
        const p = platformFromRef(c.ref);
        return { value: p, label: platformLabels[p] ?? c.name };
      }),
    [remotePlatforms],
  );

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
      setLoadError(safeConnectionText(err));
    } finally {
      setLoading(false);
    }
  }, [agentId, spaceId]);

  useEffect(() => {
    void load();
  }, [load]);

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

  function resetDialog() {
    setGeneratedSecrets({});
    setConfirmingDelete(false);
    setNotice(null);
    setProfileDraft({});
  }

  function applyNewDefaults(p: string) {
    const cached = draftsRef.current.get(p);
    setPlatform(p);
    setLabelDraft(cached?.label ?? defaultChannelName(p, platformLabels[p] ?? p, agentBindings));
    setLabelEdited(cached?.labelEdited ?? false);
    setProfileDraft(cached?.profile ?? {});
  }

  function openAdd(p?: string) {
    draftsRef.current = new Map();
    resetDialog();
    setAdding(true);
    setEditingId(null);
    setReplyAgentId(defaultReplyAgentId);
    setEnabled(Boolean(defaultReplyAgentId));
    setAllowAll(false);
    setAllowedUsers("");
    setModel("");
    setModelRouteId(null);
    setShowMoreOptions(false);
    if (p) applyNewDefaults(p);
    else {
      setPlatform("");
      setLabelDraft("");
      setLabelEdited(false);
    }
    setSheetOpen(true);
  }

  function choosePlatform(p: string) {
    if (!p || p === platform) return;
    if (platform) {
      draftsRef.current.set(platform, { label: labelDraft, labelEdited, profile: profileDraft });
    }
    setNotice(null);
    applyNewDefaults(p);
  }

  function openBinding(b: Binding) {
    resetDialog();
    setAdding(false);
    setEditingId(b.id);
    setPlatform(b.platform);
    setReplyAgentId(b.agentId || defaultReplyAgentId);
    setEnabled(b.enabled);
    setLabelDraft(bindingTitle(b));
    setLabelEdited(true);
    setAllowAll(b.settings.allowAll === true);
    const users = (b.settings.allowedUsers ?? []).join("\n");
    setAllowedUsers(users);
    const savedModel = b.settings.model ?? "";
    setModel(savedModel);
    setModelRouteId(b.settings.modelRouteId ?? null);
    setShowMoreOptions(Boolean(savedModel) || Boolean(users.trim()));
    setSheetOpen(true);
  }

  function closeSheet() {
    setSheetOpen(false);
    setEditingId(null);
    draftsRef.current = new Map();
    resetDialog();
  }

  // Deep links: a platform opens a new connection for it, a binding id opens that connection.
  useEffect(() => {
    if (loading) return;
    if (initialBindingId) {
      const found = agentBindings.find((b) => b.id === initialBindingId);
      if (found) openBinding(found);
      onInitialHandled?.();
      return;
    }
    if (initialPlatform) {
      openAdd(initialPlatform);
      onInitialHandled?.();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, initialPlatform, initialBindingId]);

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

  function errorText(err: unknown): string {
    if (err instanceof ApiError && err.body.code === DUPLICATE_BOT_CODE) {
      const existingId = typeof err.body.existingId === "string" ? err.body.existingId : "";
      const existing = allBindings.find((b) => b.id === existingId);
      return duplicateBotMessage(existing ? bindingTitle(existing) : null);
    }
    return safeConnectionText(err, Object.values(profileDraft));
  }

  function upsertBinding(next: Binding) {
    setAllBindings((cur) =>
      cur.some((b) => b.id === next.id) ? cur.map((b) => (b.id === next.id ? next : b)) : [...cur, next],
    );
  }

  async function save() {
    if (!platform) return;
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
        label: labelDraft.trim() || defaultChannelName(platform, platformLabels[platform] ?? platform, agentBindings),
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
      const wasEditing = Boolean(editingId);
      const res = await api<{ binding: Binding; generatedSecrets?: Record<string, string> }>(
        editingId ? `/api/remote-channels/${editingId}` : "/api/remote-channels",
        { method: editingId ? "PATCH" : "POST", json: payload },
      );
      upsertBinding(res.binding);
      setEditingId(res.binding.id);
      setLabelDraft(bindingTitle(res.binding));
      setLabelEdited(true);
      setProfileDraft({});
      draftsRef.current = new Map();
      const secrets = Boolean(res.generatedSecrets && Object.keys(res.generatedSecrets).length);
      if (secrets) setGeneratedSecrets(res.generatedSecrets!);
      const webhookPending = !res.binding.autoWebhook && !AUTO_WEBHOOK_PLATFORMS.has(res.binding.platform);
      onChanged?.();
      // An edit is done once saved. A new connection stays open: the webhook
      // address and one-time secrets below are the next thing to copy.
      if (wasEditing && !secrets && !res.binding.webhookError) {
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
      setNotice({ text: errorText(err), error: true });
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
      upsertBinding(res.binding);
      setNotice(null);
    } catch (err) {
      setNotice({ text: errorText(err), error: true });
    } finally {
      setSyncingWebhook(false);
    }
  }

  async function remove() {
    if (!editingId) return;
    const id = editingId;
    setSaving(true);
    try {
      await api(`/api/remote-channels/${id}`, { method: "DELETE" });
      closeSheet();
      setAllBindings((cur) => cur.filter((b) => b.id !== id));
      onChanged?.();
    } catch (err) {
      setConfirmingDelete(false);
      setNotice({ text: errorText(err), error: true });
    } finally {
      setSaving(false);
    }
  }

  async function updateAccess(userKey: string, approve: boolean) {
    if (!editingId) return;
    setSaving(true);
    try {
      const res = await api<{ binding: Binding }>(
        `/api/remote-channels/${editingId}/access/${approve ? "approve" : "deny"}`,
        { method: "POST", json: { userKey } },
      );
      upsertBinding(res.binding);
    } catch (err) {
      setNotice({ text: errorText(err), error: true });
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

  const addButton = (
    <Button
      variant="secondary"
      size="compact"
      leadingIcon={Plus}
      aria-haspopup="dialog"
      disabled={loading || Boolean(loadError) || platformItems.length === 0}
      onClick={() => openAdd()}
    >
      添加
    </Button>
  );

  if (loading || loadError) {
    return (
      <SettingsSection title={title} description={description} plain>
        {loadError ? (
          <SettingsLoadError label="消息平台" error={loadError} onRetry={() => void load()} />
        ) : (
          <ListSkeleton rows={2} />
        )}
      </SettingsSection>
    );
  }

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
  const platformName = platformLabels[platform] ?? platform;
  const dialogTitle = adding
    ? "添加消息连接"
    : editingBinding
      ? bindingTitle(editingBinding)
      : platformName;
  const hint = !platform
    ? "选择平台后填写机器人的凭据。"
    : platform === "telegram"
      ? "从 @BotFather 获取 Token，仅支持 Webhook 推送。"
      : isAutoWebhook
        ? "保存后自动向平台注册 Webhook。"
        : "保存后生成回调地址，填到平台后台。";

  return (
    <SettingsSection
      title={title}
      description={description}
      action={agentBindings.length > 0 ? addButton : undefined}
      plain
    >
      <div className="flex min-w-0 flex-col gap-3">
        {sectionNotice}
        {remoteError ? (
          <p role="alert" className="text-caption text-destructive">{remoteError}</p>
        ) : null}

        {agentBindings.length > 0 ? (
          <ListGroup aria-label="消息连接">
            {agentBindings.map((b) => {
              const pendingCount = b.settings.pendingUsers?.length ?? 0;
              const replyName = b.agentId
                ? agents.find((a) => a.id === b.agentId)?.name ?? "已绑定 Agent"
                : "未指定 Agent";
              const name = bindingTitle(b);
              const platformText = platformLabels[b.platform] ?? b.platform;
              const secondary = [
                platformText !== name ? platformText : "",
                b.botUsername ? `@${b.botUsername}` : "",
              ].filter(Boolean).join(" ");
              return (
                <ListRow
                  key={b.id}
                  aria-haspopup="dialog"
                  onClick={() => openBinding(b)}
                  title={secondary ? <>{name}<span className="ml-2 font-normal text-caption text-muted-foreground">{secondary}</span></> : name}
                  description={b.duplicateOf ? (
                    <>
                      {b.agentId ? `由 ${replyName} 回复` : replyName}
                      <span className="block truncate">{sharedBotWarning(b.duplicateOf.label)}</span>
                    </>
                  ) : b.agentId ? `由 ${replyName} 回复` : replyName}
                  meta={pendingCount > 0 ? <span className="text-foreground">{pendingCount} 人待批准</span> : bindingState(b)}
                />
              );
            })}
          </ListGroup>
        ) : (
          <div className="rounded-xl border border-border bg-card">
            <EmptyState
              title="还没有消息连接"
              description={platformItems.length ? "添加一个机器人后，就能在对应平台上和 Agent 对话。" : "暂无可用平台，请检查连接器配置。"}
              action={platformItems.length ? (
                <Button
                  variant="secondary"
                  size="compact"
                  leadingIcon={Plus}
                  aria-haspopup="dialog"
                  onClick={() => openAdd()}
                >
                  添加消息连接
                </Button>
              ) : undefined}
            />
          </div>
        )}
      </div>

      <Dialog open={sheetOpen} onOpenChange={(o) => { if (!o && !saving) closeSheet(); }}>
        <DialogContent size="lg" className="max-h-[calc(100dvh-2rem)] overflow-y-auto wrap-anywhere">
          <DialogHeader>
            <DialogTitle className="pr-8">{dialogTitle}</DialogTitle>
            <DialogDescription>
              {hint}
              {platform && catalogConnector?.auth.docsUrl ? (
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

          <form
            className="flex flex-col gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              if (platform && catalogConnector) void save();
            }}
          >
            {adding && !editingId ? (
              <Field>
                <FieldLabel htmlFor="channel-add-platform">平台</FieldLabel>
                <Combobox items={platformItems} value={platform} onValueChange={(v: string) => choosePlatform(v)}>
                  <ComboboxInput id="channel-add-platform" placeholder="搜索平台" autoFocus={!platform} />
                  <ComboboxContent>
                    <ComboboxEmpty>没有匹配的平台</ComboboxEmpty>
                    <ComboboxList>
                      {(item) => {
                        const value = typeof item === "string" ? item : item.value;
                        const label = typeof item === "string" ? item : item.label;
                        return <ComboboxItem key={value} value={value}>{label}</ComboboxItem>;
                      }}
                    </ComboboxList>
                  </ComboboxContent>
                </Combobox>
              </Field>
            ) : null}

            {platform && catalogConnector ? (
              <>
                <Field>
                  <FieldLabel htmlFor="binding-label">名称</FieldLabel>
                  <Input
                    id="binding-label"
                    maxLength={80}
                    value={labelDraft}
                    onChange={(e) => { setLabelDraft(e.target.value); setLabelEdited(true); }}
                    placeholder={platformName}
                    autoFocus={adding && !editingId}
                  />
                </Field>

                {editingBinding && !allowAll && pendingUsers.length > 0 ? (
                  <PendingUsers
                    users={pendingUsers}
                    saving={saving}
                    onApprove={(k) => void updateAccess(k, true)}
                    onDeny={(k) => void updateAccess(k, false)}
                  />
                ) : null}

                {credentialFields.map((field) => (
                  <CredentialField
                    key={`${platform}:${field.key}`}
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
                    <SettingsRow label="启用渠道" description={replyAgentId ? "关闭后不再接收和回复这个机器人的消息。" : "指定回复 Agent 后才能启用。"}>
                      <Switch
                        label="启用渠道"
                        className={switchLabelHidden}
                        checked={enabled}
                        disabled={!replyAgentId}
                        onToggle={() => setEnabled(!enabled)}
                      />
                    </SettingsRow>
                  ) : null}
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
                  {editingId && isAutoWebhook ? (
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

                {editingId && !isAutoWebhook && webhookUrl ? (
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
                      className="w-full"
                    />
                  </Field>
                  {!allowAll ? (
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
              </>
            ) : platform ? (
              <p className="text-body text-muted-foreground">找不到该平台的连接器定义。</p>
            ) : null}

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
              ) : editingId && adding ? (
                <>
                  <Button type="button" variant="ghost" className="mr-auto" disabled={saving} onClick={() => setConfirmingDelete(true)}>
                    删除连接
                  </Button>
                  <Button type="submit" variant="secondary" loading={saving}>保存</Button>
                  <Button type="button" disabled={saving} onClick={closeSheet}>完成</Button>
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
                  <Button type="submit" loading={saving} disabled={!platform || !catalogConnector}>
                    {editingId ? "保存" : isAutoWebhook ? "保存并连接" : "保存并生成 Webhook"}
                  </Button>
                </>
              )}
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </SettingsSection>
  );
}

function bindingTitle(b: Binding): string {
  return b.label || platformLabels[b.platform] || b.platform;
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
