"use client";

import { Tooltip } from "@/components/ui/tooltip";
import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Check, ChevronDown, FolderGit2 } from "lucide-react";
import { acpAdapterId, acpAgentByProfile } from "@zakura/shared";

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";

import { RuntimeIcon } from "./runtime-icon";

export type SessionRuntimeOption = { id: string; label: string };

function ContextTrigger({
  icon,
  label,
  title,
  className,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  icon: ReactNode;
  label: string;
}) {
  return (
    <button
      type="button"
      title={title}
      {...props}
      className={cn(
        "inline-flex h-7 max-w-[min(14rem,60vw)] min-w-0 items-center gap-1.5 rounded-md px-1.5 text-xs text-muted-foreground outline-none",
        "transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-default disabled:opacity-60",
        className,
      )}
    >
      {icon}
      <span className="min-w-0 truncate">{label}</span>
      <ChevronDown className="size-3 shrink-0 opacity-45" />
    </button>
  );
}

export function SessionContextBar({
  project,
  projects,
  onProjectChange,
  runtimes,
  runtimeId,
  runtimeDisabled,
  runtimeLoading,
  runtimeDisabledHint,
  onRuntimeChange,
  flashProject,
  flashRuntime,
  projectDisabled = false,
  projectDisabledHint,
}: {
  project: string | null;
  projects: string[];
  onProjectChange: (project: string | null) => void;
  runtimes: SessionRuntimeOption[];
  runtimeId: string;
  runtimeDisabled?: boolean;
  runtimeLoading?: boolean;
  runtimeDisabledHint?: string;
  onRuntimeChange: (id: string) => void;
  flashProject?: number;
  flashRuntime?: number;
  /** The project can't change right now (an ACP Agent is running a turn). */
  projectDisabled?: boolean;
  projectDisabledHint?: string;
}) {
  const current = runtimes.find((r) => r.id === runtimeId) ?? { id: runtimeId, label: runtimeId };
  const groups = new Map<string, SessionRuntimeOption[]>();
  for (const runtime of runtimes) {
    const id = acpAdapterId(runtime.id);
    if (!groups.has(id)) groups.set(id, []);
    groups.get(id)!.push(runtime);
  }
  const projectNames =
    project && !projects.includes(project) ? [project, ...projects] : projects;

  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
      {current && (
        <DropdownMenu key={flashRuntime ? `runtime-${flashRuntime}` : "runtime"}>
          <DropdownMenuTrigger
            disabled={runtimeDisabled || runtimes.length < 2}
            render={
              <ContextTrigger
                aria-label="选择执行 Agent"
                title={runtimeLoading ? "Agent 加载中…" : runtimeDisabled ? runtimeDisabledHint : "选择执行 Agent"}
                icon={<RuntimeIcon id={current.id} />}
                label={current.label}
                className={flashRuntime ? "animate-remote-nudge" : undefined}
              />
            }
          />
          <DropdownMenuContent align="start" side="top" sideOffset={6} className="min-w-48">
            <DropdownMenuGroup>
              <DropdownMenuLabel>执行 Agent</DropdownMenuLabel>
              {Array.from(groups, ([adapterId, members]) => {
                const adapter = members.length > 1 ? acpAgentByProfile(adapterId) : undefined;
                const entries = members.map(r => (
                  <DropdownMenuItem key={r.id} onClick={() => onRuntimeChange(r.id)}>
                    {!adapter && <RuntimeIcon id={r.id} />}
                    <span className="min-w-0 flex-1 truncate">{r.label}</span>
                    {members.some(m => m.id !== r.id && m.label === r.label) && <span className="text-xs text-muted-foreground">{r.id.slice(-6)}</span>}
                    {r.id === runtimeId && <Check className="size-3.5" />}
                  </DropdownMenuItem>
                ));
                if (!adapter) return entries;
                return <DropdownMenuSub key={adapterId}>
                  <DropdownMenuSubTrigger>
                    <RuntimeIcon id={adapterId} />
                    <span className="min-w-0 flex-1 truncate">{adapter.name}</span>
                    {acpAdapterId(runtimeId) === adapterId && <Check className="size-3.5" />}
                  </DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="max-h-[60dvh] min-w-44 max-w-[70vw] overflow-y-auto">{entries}</DropdownMenuSubContent>
                </DropdownMenuSub>;
              })}
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      )}

      {projectNames.length > 0 && projectDisabled ? (
        // A disabled button gets no pointer events in some browsers, so the
        // tooltip sits on a focusable wrapper of the same size.
        <Tooltip content={projectDisabledHint ?? "现在不能换项目"}>
          <span tabIndex={0} aria-label={projectDisabledHint} className="inline-flex h-7 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring/50">
            <ContextTrigger
              aria-label="选择项目"
              disabled
              icon={<FolderGit2 className="size-3.5 shrink-0" />}
              label={project ?? "项目"}
              className="pointer-events-none"
            />
          </span>
        </Tooltip>
      ) : projectNames.length > 0 ? (
        <DropdownMenu key={flashProject ? `project-${flashProject}` : "project"}>
          <DropdownMenuTrigger
            render={
              <ContextTrigger
                aria-label="选择项目"
                icon={<FolderGit2 className="size-3.5 shrink-0" />}
                label={project ?? "项目"}
                title={project ?? "选择项目"}
                className={flashProject ? "animate-remote-nudge" : undefined}
              />
            }
          />
          <DropdownMenuContent align="start" side="top" sideOffset={6} className="min-w-44">
            <DropdownMenuGroup>
              <DropdownMenuLabel>项目</DropdownMenuLabel>
              {projectNames.map((name) => (
                <DropdownMenuItem key={name} onClick={() => onProjectChange(name)}>
                  <FolderGit2 />
                  <span className="min-w-0 flex-1 truncate">{name}</span>
                  {project === name ? <Check className="size-3.5" /> : null}
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => onProjectChange(null)}>
              不绑定项目
              {!project ? <Check className="ml-auto size-3.5" /> : null}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </div>
  );
}
