"use client";

import { FluidList, FluidItem } from "@/components/ui/fluid-hover";
import { SettingsSection } from "@/components/settings-shell";
import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { RunnerInstall, RunnerDetails } from "@/components/runner-details";
import { toast } from "sonner";
import { createRuntimeNode, kindLabel, listRuntimeNodes, type RuntimeNode } from "@/lib/runners";
import { RunnerError, RunnerPage, runnerDialog, runnerStatus, runnerSystem, useCanManageRunners, useRunnerEvents } from "@/components/runner-page";
import { TailscaleMeshPanel, type TailscaleMeshReady } from "@/components/tailscale-mesh-panel";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";

export default function RunnersPage() {
  const canManage = useCanManageRunners();
  const [rows, setRows] = useState<RuntimeNode[] | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const router = useRouter();
  const params = useSearchParams();
  const [selected, setSelected] = useState<string | null>(null);
  const addTrigger = useRef<HTMLButtonElement>(null);
  const deviceTrigger = useRef<HTMLElement>(null);
  const deviceId = selected ?? params.get("device");
  const device = rows?.find((row) => row.id === deviceId);
  function closeDevice() {
    // A link from Updates opens the dialog without a focused trigger.
    deviceTrigger.current = document.getElementById(`device-${deviceId}`);
    setSelected(null);
    if (params.has("device")) {
      const next = new URLSearchParams(params);
      next.delete("device");
      router.replace(`/dashboard/runners${next.size ? `?${next}` : ""}`, { scroll: false });
    }
  }
  const filtered = useFuzzySearch(rows ?? [], query, {
    keys: [{ name: "name", weight: 3 }, "hostInfo.hostname", "hostInfo.primaryIp", "hostInfo.platform", "hostInfo.os", "hostInfo.arch"],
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
  // A socket disconnect may have no corresponding platform event.
  useEffect(() => {
    if (!deviceId) return;
    void load();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [deviceId, load]);

  return (
    <RunnerPage title="设备" actions={
      <>
        {!!rows?.length && <Link className="px-2 py-2 hover:underline" href="/dashboard/runners/upgrades">设备更新</Link>}
        {canManage && <Button ref={addTrigger} className="h-9 px-3" onClick={() => setOpen(true)}>添加设备</Button>}
      </>
    }>
      {error && <RunnerError error={error} retry={load} />}
      {!rows && !error && <PageLoading />}
      {rows && (rows.length > 5 || query) && (
        <SearchField value={query} onValueChange={setQuery} placeholder="搜索设备名称、系统或 IP" className="max-w-sm" />
      )}
      {rows && (filtered.length ? (
        <SettingsSection>
          <FluidList role="list" gapClick={false} className="-mx-2 -my-2 space-y-1">
            {filtered.map((node) => {
              const description = [node.kind !== "runner" && kindLabel(node.kind), runnerSystem(node),
                (node.access === "shared" || node.isShared) && "共享"].filter(Boolean).join(" · ");
              return (
                <FluidItem role="listitem" key={node.id}>
                  <button id={`device-${node.id}`} type="button" aria-haspopup="dialog" onClick={() => setSelected(node.id)}
                    className="flex w-full cursor-pointer items-center justify-between gap-4 rounded-lg px-2 py-3 text-left transition-colors duration-150 ease-fluid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring active:bg-foreground/10 motion-reduce:transition-none">
                    <span className="min-w-0 space-y-1">
                      <span className="block text-base">{node.name}</span>
                      {description && <span className="block text-muted-foreground">{description}</span>}
                    </span>
                    <span className={node.status === "online" ? "shrink-0" : "shrink-0 text-muted-foreground"}>{runnerStatus(node)}</span>
                  </button>
                </FluidItem>
              );
            })}
          </FluidList>
        </SettingsSection>
      ) : <p className="text-muted-foreground">{query ? "没有匹配的设备" : "暂无设备"}</p>)}
      <Dialog open={!!deviceId && !!rows} onOpenChange={(value) => { if (!value) closeDevice(); }}>
        <DialogContent className={runnerDialog} finalFocus={() => deviceTrigger.current?.isConnected ? deviceTrigger.current : addTrigger.current}>
          {device ? <RunnerDetails key={device.id} node={device} reload={load} close={closeDevice} /> : (
            <>
              <DialogTitle>找不到设备</DialogTitle>
              <RunnerError error={error || "设备已删除或你没有访问权限。"} retry={load} />
            </>
          )}
        </DialogContent>
      </Dialog>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className={runnerDialog} finalFocus={addTrigger}>
          <AddDevice rows={rows} reload={load} close={() => setOpen(false)} />
        </DialogContent>
      </Dialog>
    </RunnerPage>
  );
}

function AddDevice({ rows, reload, close }: { rows: RuntimeNode[] | null; reload: () => void; close: () => void }) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState<"computer" | "server">("computer");
  const [tailscale, setTailscale] = useState(false);
  const [mesh, setMesh] = useState<TailscaleMeshReady | null>(null);
  const [busy, setBusy] = useState(false);
  const [created, setCreated] = useState<Awaited<ReturnType<typeof createRuntimeNode>> | null>(null);
  const canSubmit = name.trim() && (tailscale ? mesh?.ready : !mesh?.platformMode);

  const current = created && rows?.find(row => row.id === created.node.id);
  const connected = current?.status === "online" || current?.executable;
  // The installer may finish while the browser's event stream is offline.
  useEffect(() => {
    if (!created || connected) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") reload();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [created, connected, reload]);

  if (created) {
    return (
      <>
        <DialogHeader><DialogTitle className="pr-8">{created.node.name}</DialogTitle></DialogHeader>
        {connected ? <p role="status">已连接</p> : <RunnerInstall node={created.node} mesh={tailscale} initial={created.install && !current?.lastSeenAt ? {
          node: created.node, install: created.install, installTailscale: created.installTailscale ?? null,
        } : undefined} />}
        <DialogFooter>
          <Button onClick={close}>完成</Button>
        </DialogFooter>
      </>
    );
  }

  return (
    <>
      <DialogHeader><DialogTitle>添加设备</DialogTitle></DialogHeader>
      <form className="space-y-4" onSubmit={async (event) => {
        event.preventDefault();
        if (busy || !canSubmit) return;
        setBusy(true);
        try {
          setCreated(await createRuntimeNode({ name: name.trim(), kind, enableTailscale: tailscale }));
          reload();
        } catch (err) {
          toast.error(err instanceof Error ? err.message : String(err));
        } finally {
          setBusy(false);
        }
      }}>
        <fieldset disabled={busy} className="min-w-0 space-y-4">
          <div className="space-y-2">
            <Label htmlFor="runner-name">设备名称</Label>
            <Input id="runner-name" required autoFocus value={name} onChange={(event) => setName(event.target.value)} />
          </div>
          <fieldset className="flex flex-wrap gap-x-5 gap-y-2">
            <legend className="mb-2 font-medium">设备类型</legend>
            {(["computer", "server"] as const).map((value) => (
              <label key={value} className="flex items-center gap-2 py-1">
                <input type="radio" name="kind" checked={kind === value} onChange={() => setKind(value)} className="accent-foreground" />
                {value === "computer" ? "直连电脑" : "Docker 服务器"}
              </label>
            ))}
          </fieldset>
          <fieldset className="flex flex-wrap gap-x-5 gap-y-2">
            <legend className="mb-2 font-medium">连接方式</legend>
            <label className="flex items-center gap-2 py-1 has-disabled:opacity-50">
              <input type="radio" name="access" disabled={mesh?.platformMode} checked={!tailscale} className="accent-foreground"
                onChange={() => { setTailscale(false); setMesh(null); }} />公网直连
            </label>
            <label className="flex items-center gap-2 py-1">
              <input type="radio" name="access" checked={tailscale} onChange={() => setTailscale(true)} className="accent-foreground" />Tailscale 组网
            </label>
          </fieldset>
          {tailscale && <TailscaleMeshPanel compact onStatusChange={setMesh} />}
        </fieldset>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={close}>取消</Button>
          <Button type="submit" disabled={busy || !canSubmit}>{busy ? "正在添加…" : "添加"}</Button>
        </DialogFooter>
      </form>
    </>
  );
}
