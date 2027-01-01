"use client";

import { useCallback, useEffect, useState } from "react";
import { redirect, useSearchParams } from "next/navigation";
import { useMe } from "@/components/me-context";
import { RunnerInstall } from "@/components/runner-details";
import { DirectComputerAccess } from "@/components/direct-computer-access";
import {
  RunnerError, runnerAddresses, runnerDescription, runnerStatus, useCachedImageUpdates, useCanManageRunners,
  useRunnerEvents, useVisiblePolling,
} from "@/components/runner-page";
import { useUpdateAll } from "@/components/runner-updates";
import { EmptyState, ListGroup, ListRow, PageHeader, PageShell } from "@/components/settings-shell";
import { TailscaleMeshPanel, type TailscaleMeshReady } from "@/components/tailscale-mesh-panel";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { RadioGroup, RadioItem } from "@/components/ui/radio-group";
import { SearchField } from "@/components/ui/search-field";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { pendingEntries } from "@/lib/runner-updates";
import { createRuntimeNode, listRuntimeNodes, runnerErrorMessage, type RuntimeNode } from "@/lib/runners";
import { cn } from "@/lib/utils";

export default function RunnersPage() {
  const device = useSearchParams().get("device");
  // Old links opened a device dialog here; the device has its own page now.
  if (device) redirect(`/dashboard/runners/${encodeURIComponent(device)}`);
  return <DeviceList />;
}

function DeviceList() {
  const { isPlatformAdmin } = useMe();
  const canManage = useCanManageRunners();
  const [rows, setRows] = useState<RuntimeNode[] | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [adding, setAdding] = useState(0);
  const updates = useCachedImageUpdates();
  const updateAll = useUpdateAll({ nodes: rows ?? [], checks: updates.checks, admin: isPlatformAdmin === true, replaceCheck: updates.replace });
  const filtered = useFuzzySearch(rows ?? [], query, {
    keys: [{ name: "name", weight: 3 }, "hostInfo.hostname", "hostInfo.primaryIp", "hostInfo.tailscale.ip", "endpoint", "hostInfo.platform", "hostInfo.os", "hostInfo.arch"],
  });
  const load = useCallback(async () => {
    try {
      setRows(await listRuntimeNodes());
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }, []);
  useEffect(() => { void load(); }, [load]);
  useRunnerEvents(load);

  const add = canManage ? <Button onClick={() => setAdding((value) => value + 1)}>添加设备</Button> : null;

  return (
    <PageShell>
      <PageHeader title="设备" actions={<>
        {updateAll.targets.length > 0 || updateAll.running ? (
          <Button variant="secondary" loading={updateAll.running} onClick={() => void updateAll.run()}>全部更新</Button>
        ) : null}
        {add}
      </>} />
      {error && <RunnerError error={error} retry={load} />}
      {!rows && !error && <PageLoading />}
      {rows && (
        <div className="flex min-w-0 flex-col gap-3">
          {(rows.length > 5 || query) && (
            <SearchField value={query} onValueChange={setQuery} placeholder="搜索设备名称、系统或 IP" className="max-w-sm" />
          )}
          <ListGroup aria-label="设备">
            {!filtered.length ? (
              query
                ? <EmptyState title="没有匹配的设备" />
                : <EmptyState title="还没有设备" description="直连电脑可操作本机，Docker 服务器可运行容器工作区。" action={add} />
            ) : filtered.map((node) => {
              const run = updateAll.runs[node.id];
              const pending = pendingEntries(updates.checks?.get(node.id)).length > 0;
              const failed = run?.failed && !run.running;
              const description = [runnerDescription(node), runnerAddresses(node)[0]].filter(Boolean).join(" · ");
              return (
                <ListRow key={node.id} href={`/dashboard/runners/${encodeURIComponent(node.id)}`} title={node.name}
                  description={failed ? <span title={run.text}>{run.text}</span> : description || undefined}
                  meta={<>
                    {run?.text && !failed ? <span>{run.text}</span> : null}
                    {failed ? <span className="text-destructive">更新失败</span> : null}
                    {!run?.text && pending ? <span>有更新</span> : null}
                    <span className={cn(node.status === "online" && "text-foreground")}>{runnerStatus(node)}</span>
                  </>} />
              );
            })}
          </ListGroup>
        </div>
      )}
      {canManage && <AddDeviceDialog key={adding} open={adding > 0} rows={rows} reload={load} />}
    </PageShell>
  );
}

function AddDeviceDialog({ open: initial, rows, reload }: {
  open: boolean;
  rows: RuntimeNode[] | null;
  reload: () => Promise<void>;
}) {
  const [open, setOpen] = useState(initial);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent size="lg">
        <AddDevice rows={rows} reload={reload} close={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}

type Created = Awaited<ReturnType<typeof createRuntimeNode>>;

function AddDevice({ rows, reload, close }: {
  rows: RuntimeNode[] | null;
  reload: () => Promise<void>;
  close: () => void;
}) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState<"computer" | "server">("computer");
  const [tailscale, setTailscale] = useState(false);
  const [mesh, setMesh] = useState<TailscaleMeshReady | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [created, setCreated] = useState<Created | null>(null);
  const canSubmit = name.trim() && (tailscale ? mesh?.ready : !mesh?.platformMode);
  const current = created ? rows?.find((row) => row.id === created.node.id) : undefined;
  const connected = current?.status === "online" || current?.executable;
  // The installer may finish while the browser's event stream is offline.
  useVisiblePolling(reload, !!created && !connected);

  async function submit() {
    if (busy || !canSubmit) return;
    setBusy(true);
    setError("");
    try {
      const result = await createRuntimeNode({ name: name.trim(), kind, enableTailscale: tailscale });
      setCreated(result);
      void reload();
    } catch (err) {
      setError(runnerErrorMessage(err, "创建设备失败，请稍后重试。"));
    } finally {
      setBusy(false);
    }
  }

  if (created) {
    return (
      <>
        <DialogHeader>
          <DialogTitle className="pr-7">添加设备</DialogTitle>
          <DialogDescription>在「{created.node.name}」上运行安装命令，完成后它会自动连接。</DialogDescription>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-4">
          <p role="status" className={cn("text-body", connected ? "text-foreground" : "text-muted-foreground")}>
            {connected && current ? ["已连接", ...runnerAddresses(current)].join(" · ") : "等待连接…"}
          </p>
          {connected && <p className="text-caption text-muted-foreground">{kind === "computer"
            ? "现在可以在对话的电脑菜单中选择这台电脑。"
            : "可在空间的服务器设置中选择这台 Docker 服务器。"}</p>}
          {kind === "computer" && <DirectComputerAccess nodeId={created.node.id} />}
          {!connected && (
            <RunnerInstall node={created.node} mesh={tailscale} initial={created.install && !current?.lastSeenAt ? {
              node: created.node, install: created.install, installTailscale: created.installTailscale ?? null,
            } : undefined} />
          )}
        </div>
        <DialogFooter>
          <Button onClick={close}>完成</Button>
        </DialogFooter>
      </>
    );
  }

  return (
    <form onSubmit={(event) => { event.preventDefault(); void submit(); }}>
      <DialogHeader>
        <DialogTitle className="pr-7">添加设备</DialogTitle>
        <DialogDescription>{kind === "computer" ? "连接后所有空间默认可用本机账户执行命令、读写文件。可在安装前按空间关闭。Mac 授权后还可查看主屏幕和操作键鼠。" : "服务器使用 Docker 运行隔离工作区，可在同一台机器上安装多个节点。"}</DialogDescription>
      </DialogHeader>
      <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4">
        <Field>
          <FieldLabel htmlFor="runner-name">设备名称</FieldLabel>
          <Input id="runner-name" required autoFocus value={name} onChange={(event) => setName(event.target.value)} />
        </Field>
        <FieldSet className="gap-1">
          <FieldLegend variant="label">设备类型</FieldLegend>
          <RadioGroup className="w-full" value={kind} onValueChange={(value) => setKind(value === "server" ? "server" : "computer")}>
            <RadioItem index={0} value="computer" label="直连电脑" />
            <RadioItem index={1} value="server" label="Docker 服务器" />
          </RadioGroup>
        </FieldSet>
        <FieldSet className="gap-1">
          <FieldLegend variant="label">连接方式</FieldLegend>
          <RadioGroup className="w-full" value={tailscale ? "tailscale" : "direct"} onValueChange={(value) => {
            if (value === "tailscale") setTailscale(true);
            else if (!mesh?.platformMode) {
              setTailscale(false);
              setMesh(null);
            }
          }}>
            <RadioItem index={0} value="direct" label="公网直连" aria-disabled={mesh?.platformMode || undefined}
              className={cn(mesh?.platformMode && "pointer-events-none opacity-50")} />
            <RadioItem index={1} value="tailscale" label="Tailscale 组网" />
          </RadioGroup>
        </FieldSet>
        {tailscale && <TailscaleMeshPanel compact onStatusChange={setMesh} />}
        {error && <p role="alert" className="text-body text-destructive wrap-anywhere">{error}</p>}
      </fieldset>
      <DialogFooter>
        <Button type="button" variant="secondary" onClick={close}>取消</Button>
        <Button type="submit" loading={busy} disabled={!canSubmit}>添加设备</Button>
      </DialogFooter>
    </form>
  );
}
