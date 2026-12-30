"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { useCallback, useEffect, useRef, useState } from "react";
import { Clock, Cloud, Container, Monitor, MoreHorizontal, Plus, Terminal, type LucideIcon } from "lucide-react";
import { toast } from "sonner";
import { safeConnectionText } from "@/lib/connection-text";
import { apiErrorCode, computerErrorMessage } from "@/lib/session-resources";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { isSaaSEdition, validateSaaSSSHHost } from "@/lib/saas-policy";
import {
  kindLabel,
  listRuntimeNodes,
  statusLabel,
  type RuntimeNode,
} from "@/lib/runners";
import {
  EmptyState,
  ListGroup,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
} from "@/components/settings-shell";
import { ListSkeleton } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { ComputerRuntimeControls } from "@/components/computer-runtime-controls";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";

type Provider = "server" | "remote_agent" | "ssh" | "temporary" | "e2b" | "railway";
type Computer = {
  id: string;
  name: string;
  provider: Provider;
  role?: "server" | "attached";
  workspaceKind?: "container" | "host" | "local";
  runtimeNodeId?: string;
  capabilities: string[];
  idleSeconds: number;
  maxLifetimeSeconds: number;
};

// The Space server computer is created with the Space and cannot be added here.
type AttachedProvider = Exclude<Provider, "server">;
const PROVIDERS: { id: AttachedProvider; label: string; description: string; icon: LucideIcon }[] = [
  { id: "remote_agent", label: "远程电脑", description: "经远程代理接入任意节点", icon: Monitor },
  { id: "ssh", label: "SSH 电脑", description: "连接已有 SSH 主机", icon: Terminal },
  { id: "temporary", label: "临时电脑", description: "按对话隔离，到期销毁", icon: Clock },
  { id: "e2b", label: "E2B", description: "托管沙箱环境", icon: Cloud },
  { id: "railway", label: "Railway VM", description: "托管虚拟机，自动生成密钥", icon: Container },
];
const providerLabel = (p: Provider) =>
  p === "server" ? "服务器电脑" : (PROVIDERS.find((x) => x.id === p)?.label ?? p);

export function ComputerCatalog({ spaceId }: { spaceId: string }) {
  const [items, setItems] = useState<Computer[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<Computer | null>(null);
  const base = `/api/spaces/${encodeURIComponent(spaceId)}/computers`;
  const canManage = usePermissions().can("computers.manage");

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      setItems(await api<Computer[]>(base, { cacheTtlMs: false }));
    } catch (e) {
      setError(e instanceof Error ? e.message : "加载电脑失败");
    } finally {
      setLoading(false);
    }
  }, [base]);

  useEffect(() => {
    void load();
  }, [load]);

  const attached = items.filter((c) => c.role !== "server" && c.provider !== "server");
  const add = canManage && (
    <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={() => { setEditing(null); setOpen(true); }}>
      添加电脑
    </Button>
  );

  return (
    <>
      <SettingsSection
        id="computers"
        title="其他电脑"
        description="对话可以改用这些电脑执行命令。"
        action={attached.length > 0 ? add : null}
        plain={loading || Boolean(error) || attached.length === 0}
      >
        {error ? (
          <SettingsLoadError label="电脑" error={error} onRetry={() => void load()} />
        ) : loading ? (
          <ListSkeleton rows={2} />
        ) : attached.length === 0 ? (
          <ListGroup>
            <EmptyState
              title="暂无其他电脑"
              description="接入远程电脑、SSH 主机或按对话创建的临时电脑。"
              action={add}
            />
          </ListGroup>
        ) : (
          attached.map((c) => (
            <ComputerRow
              key={c.id}
              computer={c}
              spaceId={spaceId}
              base={base}
              onChanged={load}
              onEdit={() => { setEditing(c); setOpen(true); }}
            />
          ))
        )}
      </SettingsSection>

      <AddComputerDialog
        open={open}
        onOpenChange={setOpen}
        spaceId={spaceId}
        computer={editing ?? undefined}
        onCreated={load}
      />
    </>
  );
}

function ComputerRow({
  computer: c,
  spaceId,
  base,
  onChanged,
  onEdit,
}: {
  computer: Computer;
  spaceId: string;
  base: string;
  onChanged: () => Promise<void>;
  onEdit: () => void;
}) {
  const { confirm } = useConfirmDialog();
  const canManage = usePermissions().can("computers.manage");
  const [removing, setRemoving] = useState(false);
  const note = c.provider === "temporary" || c.provider === "e2b"
    ? `按对话隔离，空闲 ${Math.round(c.idleSeconds / 60)} 分钟回收，最长 ${Math.round(c.maxLifetimeSeconds / 60)} 分钟；到期文件不保留。`
    : c.provider === "ssh" ? "首次连接时锁定主机指纹。" : null;

  async function remove() {
    const ok = await confirm({
      title: `移除「${c.name}」？`,
      description: c.provider === "e2b" || c.provider === "temporary"
        ? "选用它的对话将改回服务器电脑，已有环境和文件将由后台回收。正在执行的对话结束后才能移除。"
        : "选用它的对话将改回服务器电脑。只移除连接配置，外部主机仍会保留。正在执行的对话结束后才能移除。",
      confirmLabel: "移除",
      destructive: true,
    });
    if (!ok) return;
    setRemoving(true);
    try {
      await api(`${base}/${encodeURIComponent(c.id)}`, { method: "DELETE" });
      await onChanged();
    } catch (err) {
      toast.error(apiErrorCode(err) ? computerErrorMessage(err, "移除失败") : err instanceof Error ? safeConnectionText(err) : "移除失败");
    } finally {
      setRemoving(false);
    }
  }

  return (
    <SettingsRow
      label={c.name}
      description={note ? `${providerLabel(c.provider)}。${note}` : providerLabel(c.provider)}
    >
      {c.provider === "remote_agent" || c.provider === "ssh" || c.provider === "railway" ? (
        <ComputerRuntimeControls
          key={`${spaceId}:${c.id}`}
          base={`${base}/${encodeURIComponent(c.id)}`}
          name={c.name}
          provider={c.provider}
        />
      ) : null}
      {canManage ? (
      <DropdownMenu size="compact">
        <DropdownTrigger
          disabled={removing}
          render={
            <Button variant="ghost" size="icon-compact" aria-label={`${c.name} 的更多操作`}>
              <MoreHorizontal />
            </Button>
          }
        />
        <DropdownContent align="end">
          <MenuItem index={0} label="编辑" onSelect={onEdit} />
          <MenuItem index={1} label="移除" destructive onSelect={() => void remove()} />
        </DropdownContent>
      </DropdownMenu>
      ) : null}
    </SettingsRow>
  );
}

function AddComputerDialog({
  open,
  onOpenChange,
  spaceId,
  onCreated,
  computer,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  spaceId: string;
  onCreated: () => Promise<void>;
  computer?: Computer;
}) {
  const wasOpen = useRef(false);
  const [provider, setProvider] = useState<AttachedProvider>("ssh");
  const [name, setName] = useState("");
  const [node, setNode] = useState("");
  const [config, setConfig] = useState<Record<string, string>>({});
  const [nodes, setNodes] = useState<RuntimeNode[]>([]);
  const [nodesLoading, setNodesLoading] = useState(false);
  const [nodesError, setNodesError] = useState("");
  const [busy, setBusy] = useState(false);
  const [configLoading, setConfigLoading] = useState(false);
  const [configError, setConfigError] = useState("");
  const [submitError, setSubmitError] = useState("");
  const [idleMinutes, setIdleMinutes] = useState(15);
  const [lifetimeMinutes, setLifetimeMinutes] = useState(60);
  const base = `/api/spaces/${encodeURIComponent(spaceId)}/computers`;

  const loadNodes = useCallback(async () => {
    setNodesLoading(true);
    setNodesError("");
    try {
      setNodes(await listRuntimeNodes());
    } catch (e) {
      setNodesError(e instanceof Error ? e.message : "加载设备失败");
    } finally {
      setNodesLoading(false);
    }
  }, []);

  useEffect(() => {
    if (open && (provider === "temporary" || provider === "remote_agent")) void loadNodes();
  }, [open, provider, loadNodes]);

  useEffect(() => {
    const opening = open && !wasOpen.current;
    wasOpen.current = open;
    if (!opening) return;
    setProvider(computer?.provider !== "server" ? computer?.provider ?? "ssh" : "ssh");
    setName(computer?.name ?? `电脑-${Math.random().toString(36).slice(2, 6)}`);
    setNode(computer?.runtimeNodeId ?? "");
    setIdleMinutes((computer?.idleSeconds ?? 900) / 60);
    setLifetimeMinutes((computer?.maxLifetimeSeconds ?? 3600) / 60);
    setConfig({});
    setConfigError("");
    setSubmitError("");
  }, [open, computer]);

  useEffect(() => {
    if (!open || !computer) return;
    let cancelled = false;
    setConfigLoading(true);
    api<{ config: Record<string, string> }>(`${base}/${encodeURIComponent(computer.id)}/config`, { cacheTtlMs: false })
      .then(result => { if (!cancelled) setConfig({ ...result.config, privateKey: "", apiKey: "" }); })
      .catch(err => { if (!cancelled) setConfigError(err instanceof Error ? safeConnectionText(err) : "加载配置失败"); })
      .finally(() => { if (!cancelled) setConfigLoading(false); });
    return () => { cancelled = true; };
  }, [open, computer?.id, base]);

  const me = useMe();
  const isSaaS = isSaaSEdition(me);
  const local = provider === "temporary" || provider === "remote_agent";
  const available = nodes.filter((n) =>
    provider === "remote_agent"
      ? !n.isShared && n.access !== "shared"
      : n.kind === "server" || n.kind === "computer" || n.kind === "local",
  );

  function handleOpenChange(next: boolean) {
    if (busy && !next) return;
    onOpenChange(next);
  }
  function pick(p: AttachedProvider) {
    setProvider(p);
    setConfig({});
    setNode("");
  }
  function setField(key: string, value: string) {
    setConfig((v) => ({ ...v, [key]: value }));
  }

  async function create(e: React.FormEvent) {
    e.preventDefault();
    if (provider === "ssh") {
      const sshHostErr = validateSaaSSSHHost(config.host ?? "", isSaaS);
      if (sshHostErr) {
        setSubmitError(sshHostErr);
        return;
      }
    }
    setBusy(true);
    setSubmitError("");
    try {
      const payload = Object.fromEntries(
        Object.entries(config).filter(([, v]) => v.trim() !== ""),
      );
      await api(computer ? `${base}/${encodeURIComponent(computer.id)}` : base, {
        method: computer ? "PATCH" : "POST",
        json: {
          name,
          ...(!computer && { provider }),
          runtimeNodeId: local ? node : "",
          idleSeconds: Math.round(idleMinutes * 60),
          maxLifetimeSeconds: Math.round(lifetimeMinutes * 60),
          config: payload,
        },
      });
      await onCreated();
      onOpenChange(false);
    } catch (err) {
      setSubmitError(err instanceof Error ? safeConnectionText(err, [config.apiKey ?? "", config.privateKey ?? ""]) : computer ? "更新失败" : "添加失败");
    } finally {
      setBusy(false);
    }
  }

  const usableNode = (n: RuntimeNode) => n.status === "online" && (provider !== "temporary" || n.capabilities.docker === true);

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent size="lg" className="max-h-[calc(100dvh-2rem)] overflow-y-auto wrap-anywhere">
        <DialogHeader>
          <DialogTitle>{computer ? `编辑 ${computer.name}` : "添加电脑"}</DialogTitle>
          <DialogDescription>
            {computer ? "模板和最长存活时长仅影响新环境。密钥留空不变。" : "保存后不会立即启动或计费。"}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={create}>
          <fieldset disabled={busy || configLoading} className="flex min-w-0 flex-col gap-4">
            {configLoading ? <p role="status" className="text-caption text-muted-foreground">正在加载配置…</p> : null}
            {configError ? <p role="alert" className="text-caption text-destructive">{configError}</p> : null}
            {!computer ? (
              <Field>
                <FieldLabel htmlFor="computer-provider">类型</FieldLabel>
                <Select value={provider} onValueChange={(value) => pick(value as AttachedProvider)}>
                  <SelectTrigger id="computer-provider" className="w-full" />
                  <SelectContent>
                    {PROVIDERS.map((p, index) => (
                      <SelectItem key={p.id} index={index} value={p.id} icon={p.icon}>
                        {p.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <FieldDescription>
                  {provider === "e2b" ? "每个对话单独确认创建、计费和回收。" : PROVIDERS.find(p => p.id === provider)?.description}
                </FieldDescription>
              </Field>
            ) : null}

            <Field>
              <FieldLabel htmlFor="computer-name">名称</FieldLabel>
              <Input
                id="computer-name"
                required
                autoFocus
                maxLength={200}
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如：开发电脑"
              />
            </Field>

            {provider === "ssh" ? (
              <>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="ssh-host">主机</FieldLabel>
                    <Input
                      id="ssh-host"
                      required
                      autoComplete="off"
                      value={config.host ?? ""}
                      onChange={(e) => setField("host", e.target.value)}
                      placeholder={isSaaS ? "host.example.com" : "10.0.0.5 或 host.example.com"}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="ssh-user">SSH 用户</FieldLabel>
                    <Input
                      id="ssh-user"
                      required
                      autoComplete="off"
                      value={config.user ?? ""}
                      onChange={(e) => setField("user", e.target.value)}
                      placeholder="root"
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="ssh-port">端口（可选）</FieldLabel>
                    <Input
                      id="ssh-port"
                      inputMode="numeric"
                      autoComplete="off"
                      value={config.port ?? ""}
                      onChange={(e) => setField("port", e.target.value)}
                      placeholder="22"
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="ssh-fingerprint">主机指纹（SHA256）</FieldLabel>
                    <Input
                      id="ssh-fingerprint"
                      required
                      autoComplete="off"
                      spellCheck={false}
                      value={config.hostKeyFingerprint ?? ""}
                      onChange={(e) => setField("hostKeyFingerprint", e.target.value)}
                    />
                  </Field>
                </div>
                <Field>
                  <FieldLabel htmlFor="ssh-key">SSH 私钥</FieldLabel>
                  <Textarea
                    id="ssh-key"
                    required={!computer}
                    autoComplete="off"
                    spellCheck={false}
                    className="min-h-28 font-mono [-webkit-text-security:disc]"
                    value={config.privateKey ?? ""}
                    onChange={(e) => setField("privateKey", e.target.value)}
                    placeholder={computer ? "留空保留现有私钥" : "-----BEGIN OPENSSH PRIVATE KEY-----"}
                  />
                </Field>
              </>
            ) : null}

            {provider === "e2b" ? (
              <>
                <Field>
                  <FieldLabel htmlFor="e2b-key">API Key</FieldLabel>
                  <Input
                    id="e2b-key"
                    type="password"
                    placeholder={computer ? "留空保留现有 API Key" : ""}
                    required={!computer}
                    autoComplete="off"
                    value={config.apiKey ?? ""}
                    onChange={(e) => setField("apiKey", e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="e2b-template">模板</FieldLabel>
                  <Input
                    id="e2b-template"
                    required
                    autoComplete="off"
                    value={config.template ?? ""}
                    onChange={(e) => setField("template", e.target.value)}
                  />
                </Field>
              </>
            ) : null}

            {provider === "e2b" || provider === "temporary" ? (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="computer-idle">空闲回收（分钟）</FieldLabel>
                  <Input id="computer-idle" type="number" min={1} step={1} max={lifetimeMinutes} required value={idleMinutes} onChange={event => setIdleMinutes(Number(event.target.value))} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="computer-lifetime">最长存活（分钟）</FieldLabel>
                  <Input id="computer-lifetime" type="number" min={idleMinutes || 1} step={1} required value={lifetimeMinutes} onChange={event => setLifetimeMinutes(Number(event.target.value))} />
                </Field>
              </div>
            ) : null}

            {provider === "railway" ? (
              <p className="text-caption text-muted-foreground">
                系统将自动生成 SSH 密钥；首次连接时记录主机指纹，之后自动校验。
              </p>
            ) : null}

            {local ? (
              <Field>
                <FieldLabel htmlFor="computer-node">运行设备</FieldLabel>
                {nodesLoading ? (
                  <div role="status" className="wait-reveal h-9 rounded-[4px] bg-hover"><span className="sr-only">正在加载设备</span></div>
                ) : nodesError ? (
                  <div role="alert" className="flex flex-wrap items-center gap-3 text-body">
                    <span className="min-w-0 text-destructive">{nodesError}</span>
                    <Button type="button" variant="secondary" size="compact" onClick={() => void loadNodes()}>
                      重试
                    </Button>
                  </div>
                ) : available.length === 0 ? (
                  <p className="text-caption text-muted-foreground">
                    {provider === "remote_agent"
                      ? "没有可用节点，请先在电脑与服务器页注册。"
                      : "没有可承载的服务器或电脑节点。"}
                  </p>
                ) : (
                  <Select value={node || undefined} onValueChange={(value) => setNode(value)}>
                    <SelectTrigger id="computer-node" placeholder="选择设备" className="w-full" />
                    <SelectContent>
                      {available.map((n, index) => (
                        <SelectItem key={n.id} index={index} value={n.id} disabled={!usableNode(n) && node !== n.id}>
                          {`${n.name}（${kindLabel(n.kind)}，${statusLabel(n.status)}${n.status === "online" && !usableNode(n) ? "，Docker 不可用" : ""}）`}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              </Field>
            ) : null}

            {computer ? (
              <p className="text-caption text-muted-foreground">运行中的环境保留原连接凭据。</p>
            ) : null}

            {submitError ? <p role="alert" className="text-caption text-destructive">{submitError}</p> : null}
            <DialogFooter className="mt-2">
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                onClick={() => handleOpenChange(false)}
              >
                取消
              </Button>
              <Button
                type="submit"
                loading={busy}
                disabled={configLoading || !!configError || !name.trim() || (local && !node) || idleMinutes <= 0 || lifetimeMinutes < idleMinutes}
              >
                {computer ? "保存" : "添加电脑"}
              </Button>
            </DialogFooter>
          </fieldset>
        </form>
      </DialogContent>
    </Dialog>
  );
}
