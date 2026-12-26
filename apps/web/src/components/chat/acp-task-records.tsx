"use client";

import type { CloudAgentAcpTaskPayload } from "@zakura/shared";
import { toast } from "sonner";
import { cancelCloudRun } from "@/lib/cloud-agent";

const status = { running: "执行中", completed: "已完成", failed: "失败", cancelled: "已取消" };
const relation = { same: "同机", different: "异机", unknown: "未知" };

export function AcpTaskRecords({ tasks, agentId, bot = false }: {
  bot?: boolean;
  tasks?: CloudAgentAcpTaskPayload[];
  agentId?: string | null;
}) {
  if (!tasks?.length) return null;
  return tasks.map(task => {
    const e = task.executor;
    return (
      <details key={task.taskId} className="max-w-full text-xs leading-5 text-muted-foreground [overflow-wrap:anywhere]">
        <summary className="cursor-pointer select-none hover:text-foreground">
          {e.name} · {e.device || "未知设备"} · {status[task.status]}
          {task.attempt > 1 && ` · 第 ${task.attempt} 次`}
        </summary>
        <div className="mt-1 max-w-prose border-l pl-3">
          <p>执行器 {e.profileId} · 设备 {e.nodeId || "未知"}</p>
          <p>与发起方{relation[e.sameDeviceAsCaller]}{!bot && ` · 与项目${relation[e.sameDeviceAsProject]}`}</p>
          {!bot && <p>{e.project || "无项目"} · {e.workingDir || "工作目录未知"}</p>}
          {task.result && <p className="mt-1 max-h-64 overflow-auto whitespace-pre-wrap text-foreground">{task.result}</p>}
          {task.error && <p className="mt-1 whitespace-pre-wrap text-destructive">{task.error}</p>}
          {task.outcomeUnknown && <p>执行结果未知，请先核实变更。</p>}
          {task.status === "running" && agentId && (
            <button type="button" className="underline underline-offset-2 hover:text-foreground"
              onClick={() => void cancelCloudRun(agentId, task.taskId, task.runId).catch(err => toast.error(String(err)))}>
              取消执行
            </button>
          )}
        </div>
      </details>
    );
  });
}
