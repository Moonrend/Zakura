"use client";

import Link from "next/link";
import { useMeOptional } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import type { AcpConfinedReason, ChatAcpRuntimeView } from "./chat-helpers";

const CONFINED_TEXT: Record<AcpConfinedReason, string> = {
  host_workspace: "这个空间的工作区直接运行在主机上，Agent 能访问整个工作区",
  custom_command: "自定义命令 Agent 在工作区里运行，能访问整个工作区",
  runner_update_required: "运行设备需要更新才能只挂载项目目录，目前 Agent 能访问整个工作区",
  docker_update_required: "运行设备需要更新才能只挂载项目目录，目前 Agent 能访问整个工作区",
};

/**
 * The quiet lines of an ACP conversation's status area: why the Agent sees
 * the whole workspace, MCP tools missing, and the signed-in account. Static
 * rows from the runtime snapshot; no requests, no timers.
 */
export function AcpStatusLines({ runtime, project }: { runtime: ChatAcpRuntimeView | null; project: string | null }) {
  const me = useMeOptional();
  const { can } = usePermissions();
  if (!runtime) return null;
  const reason = project && runtime.confined === false ? runtime.confinedReason : undefined;
  const canManageDevices = Boolean(me?.isPlatformAdmin) || can("devices.manage");
  const accounts = runtime.authStatus?.state === "authenticated" ? runtime.authStatus.accounts : [];
  const active = accounts.find((a) => a.active) ?? accounts[0];
  const others = accounts.filter((a) => a !== active).map((a) => a.label);
  const directories = runtime.additionalDirectories?.map(dir => dir.replace(/^\/workspace\/projects\//, ""));
  if (!reason && !runtime.mcpWarning && !active && !directories?.length) return null;
  return (
    <div className="mx-auto mb-2 flex max-w-3xl flex-col gap-0.5 text-xs text-muted-foreground">
      {directories?.length ? <p className="break-all">额外授权项目 · {directories.join("、")}</p> : null}
      {reason ? (
        <p role="status" className="flex min-w-0 flex-wrap items-center gap-x-2">
          <span>{CONFINED_TEXT[reason]}</span>
          {(reason === "runner_update_required" || reason === "docker_update_required") && canManageDevices ? (
            <Link href="/dashboard/runners" className="text-foreground underline underline-offset-2">去更新</Link>
          ) : null}
        </p>
      ) : null}
      {runtime.mcpWarning ? (
        // Started without its MCP tools: one persistent line (the timeline notice isn't repeated).
        <p role="status" title={runtime.mcpWarning} className="truncate">{runtime.mcpWarning}</p>
      ) : null}
      {active ? (
        <p className="truncate" title={others.length ? `空间的其他账号：${others.join("、")}` : undefined}>
          空间账号：{active.label}
        </p>
      ) : null}
    </div>
  );
}
