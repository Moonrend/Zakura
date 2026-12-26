"use client";

/**
 * 对话侧栏 · Routine 列表。
 * 新建走 Agent 对话创建；本面板只负责查看与管理。
 */
import { useCallback, useEffect, useMemo, useState } from "react";
import { AnimatePresence, motion } from "framer-motion";
import { toast } from "sonner";
import {
  Copy,
  Loader2,
  MoreHorizontal,
  Play,
  Plus,
  Trash2,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Disclosure } from "@/components/ui/disclosure";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";
import {
  type AgentSchedule,
  type WhenPresetId,
  WHEN_PRESETS,
  deleteSchedule,
  describePattern,
  describeTrigger,
  formatRelativeTime,
  formatAbsoluteTime,
  listSchedules,
  patternFromWhenPreset,
  revealWebhookSecret,
  runScheduleNow,
  statusLabel,
  updateSchedule,
  whenPresetFromPattern,
} from "@/lib/automation";

type EditForm = {
  name: string;
  preset: WhenPresetId;
  customPattern: string;
  prompt: string;
  enabled: boolean;
  bypassToolApproval: boolean;
  project: string;
};

export function AutomationPanel({
  agentId,
  projects = [],
  onAskAgentCreate,
  onOpenSession,
  className,
  layout = "rail",
}: {
  agentId: string | null;
  projects?: string[];
  /** 用自然语言描述，交给 Agent 创建 Routine */
  onAskAgentCreate: (goal: string) => void;
  onOpenSession?: (sessionId: string) => void;
  className?: string;
  /** rail=侧栏列表；page=主区完整表 */
  layout?: "rail" | "page";
}) {
  const { confirm } = useConfirmDialog();
  const [schedules, setSchedules] = useState<AgentSchedule[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);

  const [createOpen, setCreateOpen] = useState(false);
  const [createGoal, setCreateGoal] = useState("");
  const [createProject, setCreateProject] = useState("");
  const [createBypassApproval, setCreateBypassApproval] = useState(false);

  const [editOpen, setEditOpen] = useState(false);
  const [editing, setEditing] = useState<AgentSchedule | null>(null);
  const [form, setForm] = useState<EditForm | null>(null);
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    if (!agentId) {
      setSchedules([]);
      setLoading(false);
      return;
    }
    try {
      setSchedules(await listSchedules(agentId));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [agentId]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const groupedSchedules = useMemo(() => {
    const by = new Map<string, AgentSchedule[]>();
    const unbound: AgentSchedule[] = [];
    for (const s of schedules) {
      if (s.project) {
        const list = by.get(s.project) ?? [];
        list.push(s);
        by.set(s.project, list);
      } else {
        unbound.push(s);
      }
    }
    const named = [...by.entries()].sort(([a], [b]) => a.localeCompare(b));
    return { named, unbound };
  }, [schedules]);

  function openCreate() {
    setCreateGoal("");
    setCreateBypassApproval(false);
    setCreateProject(projects[0] ?? "");
    setCreateOpen(true);
  }

  function submitCreate() {
    const goal = createGoal.trim();
    if (!goal) {
      toast.error("说一下要定时做什么");
      return;
    }
    const bits = [goal, `请将 create_routine 的 bypassToolApproval 设置为 ${createBypassApproval}。${createBypassApproval ? "我允许此后台任务运行时绕过始终审批，显式拒绝与人工审批规则仍需遵守。" : "此任务遵循当前审批策略。"}`];
    if (createProject.trim()) {
      bits.push(`请把 create_routine 的 project 设为 ${createProject.trim()}。`);
    }
    setCreateOpen(false);
    onAskAgentCreate(bits.join("\n"));
  }

  function openEdit(s: AgentSchedule) {
    const { preset, custom } = whenPresetFromPattern(s.pattern);
    setEditing(s);
    setForm({
      name: s.name,
      preset,
      customPattern: custom || s.pattern,
      prompt: s.prompt,
      enabled: s.enabled,
      bypassToolApproval: s.bypassToolApproval ?? false,
      project: s.project ?? "",
    });
    setEditOpen(true);
  }

  async function saveEdit() {
    if (!agentId || !editing || !form) return;
    const name = form.name.trim();
    const prompt = form.prompt.trim();
    if (!name || !prompt) {
      toast.error("名称和内容不能为空");
      return;
    }
    const isListener = editing.triggerKind === "listener";
    const pattern = isListener
      ? editing.pattern
      : patternFromWhenPreset(form.preset, form.customPattern);
    if (!isListener && !pattern) {
      toast.error("请选择执行时间");
      return;
    }
    setSaving(true);
    try {
      await updateSchedule(agentId, editing.id, {
        name,
        prompt,
        enabled: form.enabled,
        bypassToolApproval: form.bypassToolApproval,
        project: form.project.trim() || null,
        ...(isListener ? {} : { pattern }),
      });
      setEditOpen(false);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function toggleSchedule(s: AgentSchedule, enabled: boolean) {
    if (!agentId) return;
    try {
      await updateSchedule(agentId, s.id, { enabled });
      setSchedules((prev) => prev.map((x) => (x.id === s.id ? { ...x, enabled } : x)));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function removeSchedule(s: AgentSchedule) {
    if (!agentId) return;
    if (
      !(await confirm({
        title: `删除「${s.name}」？`,
        description: "之后不会再自动执行。",
        confirmLabel: "删除",
      }))
    ) {
      return;
    }
    try {
      await deleteSchedule(agentId, s.id);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function runSchedule(s: AgentSchedule) {
    if (!agentId) return;
    setBusyId(s.id);
    try {
      const run = await runScheduleNow(agentId, s.id);
      toast.success("已开始");
      await load();
      if (run.sessionId && onOpenSession) onOpenSession(run.sessionId);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyId(null);
    }
  }

  if (!agentId) {
    return (
      <div className={cn("px-3 py-6 text-sm text-muted-foreground", className)}>
        先选择 Agent
      </div>
    );
  }

  if (loading) {
    return (
      <div
        role="status"
        className={cn(
          "flex items-center gap-2 px-3 py-6 text-sm text-muted-foreground",
          className,
        )}
      >
        <Loader2 className="size-3.5 animate-spin" />
        加载中…
      </div>
    );
  }

  return (
    <div className={cn("flex min-h-0 flex-1 flex-col", className)}>
      {layout === "page" ? (
        <div className="min-h-0 flex-1 overflow-y-auto px-5 pb-10 pt-4 md:px-8">
          <div className="mb-6 flex items-end justify-between gap-3">
            <div>
              <h2 className="text-lg font-medium tracking-tight">Routine</h2>
              <p className="mt-1 text-sm text-muted-foreground">
                到点或事件触发时自动跑，你不在线也会执行。
              </p>
            </div>
            <Button size="sm" variant="ghost" onClick={openCreate}>
              <Plus className="size-3.5" />
              新建
            </Button>
          </div>
          {schedules.length === 0 ? (
            <button
              type="button"
              onClick={openCreate}
              className="w-full max-w-lg rounded-xl border border-dashed border-border/60 px-4 py-10 text-left text-sm text-muted-foreground transition-colors hover:border-border hover:text-foreground"
            >
              还没有 Routine。描述什么时候 / 听什么 / 干完告诉谁，交给 Agent 创建。
            </button>
          ) : (
            <div className="flex flex-col">
              <div className="mb-1 hidden grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_7.5rem_5.5rem_auto] gap-3 px-2 text-[11px] text-muted-foreground md:grid">
                <span>名称</span>
                <span>何时</span>
                <span>下次</span>
                <span>上次</span>
                <span />
              </div>
              {groupedSchedules.named.map(([name, items]) => (
                <div key={name} className="mb-4">
                  <div className="px-2 pb-1 pt-2 text-sm font-medium text-foreground [overflow-wrap:anywhere]">{name}</div>
                  <FluidList>
                    <AnimatePresence initial={false}>
                      {items.map((s) => (
                        <motion.div
                          key={s.id}
                          layout="position"
                          initial={{ opacity: 0, y: 6 }}
                          animate={{ opacity: 1, y: 0 }}
                          exit={{ opacity: 0, y: -4 }}
                          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
                        >
                          <FluidItem>
                            <TaskPageRow
                              schedule={s}
                              busy={busyId === s.id}
                              onOpen={() => openEdit(s)}
                              onToggle={(on) => void toggleSchedule(s, on)}
                              onRun={() => void runSchedule(s)}
                              onDelete={() => void removeSchedule(s)}
                            />
                          </FluidItem>
                        </motion.div>
                      ))}
                    </AnimatePresence>
                  </FluidList>
                </div>
              ))}
              {groupedSchedules.unbound.length > 0 ? (
                <div>
                  <div className="px-2 pb-1 pt-2 text-sm font-medium text-foreground [overflow-wrap:anywhere]">其他任务</div>
                  <FluidList>
                    <AnimatePresence initial={false}>
                      {groupedSchedules.unbound.map((s) => (
                        <motion.div
                          key={s.id}
                          layout="position"
                          initial={{ opacity: 0, y: 6 }}
                          animate={{ opacity: 1, y: 0 }}
                          exit={{ opacity: 0, y: -4 }}
                          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
                        >
                          <FluidItem>
                            <TaskPageRow
                              schedule={s}
                              busy={busyId === s.id}
                              onOpen={() => openEdit(s)}
                              onToggle={(on) => void toggleSchedule(s, on)}
                              onRun={() => void runSchedule(s)}
                              onDelete={() => void removeSchedule(s)}
                            />
                          </FluidItem>
                        </motion.div>
                      ))}
                    </AnimatePresence>
                  </FluidList>
                </div>
              ) : null}
            </div>
          )}
        </div>
      ) : (
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3 pt-2">
        <div className="mb-1 flex items-center justify-between gap-2 px-1">
          <h3 className="text-xs font-medium text-muted-foreground">Routine</h3>
          <button
            type="button"
            onClick={openCreate}
            className="inline-flex items-center gap-0.5 text-xs text-muted-foreground hover:text-foreground"
          >
            <Plus className="size-3" />
            新建
          </button>
        </div>

        {schedules.length === 0 ? (
          <button
            type="button"
            onClick={openCreate}
            className="w-full rounded-lg px-2 py-4 text-left text-xs text-muted-foreground hover:bg-muted/50 hover:text-foreground"
          >
            暂无 Routine，点此让 Agent 创建
          </button>
        ) : (
          <div className="flex flex-col gap-3">
            {groupedSchedules.named.map(([name, items]) => (
              <div key={name}>
                <div className="px-1 pb-0.5 text-xs font-medium text-muted-foreground [overflow-wrap:anywhere]">{name}</div>
                <ul>
                  {items.map((s) => (
                    <li key={s.id}>
                      <TaskRow
                        schedule={s}
                        busy={busyId === s.id}
                        onOpen={() => openEdit(s)}
                        onToggle={(on) => void toggleSchedule(s, on)}
                        onRun={() => void runSchedule(s)}
                        onDelete={() => void removeSchedule(s)}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            ))}
            {groupedSchedules.unbound.length > 0 ? (
              <div>
                <div className="px-1 pb-0.5 text-xs font-medium text-muted-foreground [overflow-wrap:anywhere]">其他任务</div>
                <ul>
                  {groupedSchedules.unbound.map((s) => (
                    <li key={s.id}>
                      <TaskRow
                        schedule={s}
                        busy={busyId === s.id}
                        onOpen={() => openEdit(s)}
                        onToggle={(on) => void toggleSchedule(s, on)}
                        onRun={() => void runSchedule(s)}
                        onDelete={() => void removeSchedule(s)}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
          </div>
        )}
      </div>
      )}

      {/* 新建：自然语言 → Agent */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="text-base">新建 Routine</DialogTitle>
          </DialogHeader>
          <div className="space-y-2 py-1">
            <Label htmlFor="at-goal">什么时候 / 听什么 / 做什么？</Label>
            <Textarea
              id="at-goal"
              rows={4}
              autoFocus
              placeholder="例如：每个工作日早上 9 点汇总未读 GitHub 通知；或 moonrend/zakura 有 PR 合并就告诉我"
              value={createGoal}
              onChange={(e) => setCreateGoal(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  submitCreate();
                }
              }}
            />
            <p className="text-[11px] text-muted-foreground">
              Agent 会自行决定名称、cron 或事件监听、以及任务意图。⌘/Ctrl + Enter 发送
            </p>
            <ApprovalBypassSwitch checked={createBypassApproval} onChange={setCreateBypassApproval} />
            {projects.length > 0 ? (
              <div className="space-y-1.5">
                <Label>项目</Label>
                <Select
                  value={createProject || "__none__"}
                  onValueChange={(v) => {
                    if (v == null || v === "__none__") setCreateProject("");
                    else setCreateProject(v);
                  }}
                  items={[
                    { value: "__none__", label: "不绑定" },
                    ...projects.map((p) => ({ value: p, label: p })),
                  ]}
                >
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__none__">不绑定</SelectItem>
                    {projects.map((p) => (
                      <SelectItem key={p} value={p}>
                        {p}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
          </div>
          <DialogFooter className="gap-2">
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button onClick={submitCreate} disabled={!createGoal.trim()}>
              让 Agent 创建
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 编辑已有任务 */}
      <Dialog open={editOpen} onOpenChange={setEditOpen}>
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="text-base">编辑任务</DialogTitle>
          </DialogHeader>
          {form ? (
            <div className="space-y-3 py-1">
              <div className="space-y-1.5">
                <Label htmlFor="at-name">名称</Label>
                <Input
                  id="at-name"
                  value={form.name}
                  onChange={(e) => setForm((f) => (f ? { ...f, name: e.target.value } : f))}
                />
              </div>
              <div className="space-y-1.5">
                <Label>何时</Label>
                {editing?.triggerKind === "listener" ? (
                  <p className="text-sm text-muted-foreground">
                    {editing.listenerSummary || "事件触发"}
                  </p>
                ) : (
                  <>
                <Select
                  value={form.preset}
                  onValueChange={(v) => {
                    if (v == null) return;
                    setForm((f) => (f ? { ...f, preset: v as WhenPresetId } : f));
                  }}
                  items={WHEN_PRESETS.map((p) => ({ value: p.id, label: p.label }))}
                >
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {WHEN_PRESETS.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Disclosure open={form.preset === "custom"}>
                  <div className="pt-1.5">
                    <Input
                      placeholder="@every_45m 或 0 9 * * 1-5"
                      value={form.customPattern}
                      onChange={(e) =>
                        setForm((f) => (f ? { ...f, customPattern: e.target.value } : f))
                      }
                    />
                  </div>
                </Disclosure>
                {form.preset !== "custom" ? (
                  <p className="text-[11px] text-muted-foreground">
                    {describePattern(patternFromWhenPreset(form.preset, form.customPattern))}
                  </p>
                ) : null}
                  </>
                )}
              </div>
              {editing?.triggerKind === "listener" && editing.webhookUrl ? (
                <WebhookSecretBlock agentId={agentId} schedule={editing} />
              ) : null}
              <div className="space-y-1.5">
                <Label htmlFor="at-prompt">做什么</Label>
                <Textarea
                  id="at-prompt"
                  rows={4}
                  value={form.prompt}
                  onChange={(e) =>
                    setForm((f) => (f ? { ...f, prompt: e.target.value } : f))
                  }
                />
              </div>
              <div className="space-y-1.5">
                <Label>项目</Label>
                <Select
                  value={form.project || "__none__"}
                  onValueChange={(v) => {
                    if (v == null || v === "__none__") {
                      setForm((f) => (f ? { ...f, project: "" } : f));
                    } else {
                      setForm((f) => (f ? { ...f, project: v } : f));
                    }
                  }}
                  items={[
                    { value: "__none__", label: "不绑定" },
                    ...projects.map((p) => ({ value: p, label: p })),
                    ...(form.project && !projects.includes(form.project)
                      ? [{ value: form.project, label: `${form.project}（目录已删）` }]
                      : []),
                  ]}
                >
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__none__">不绑定</SelectItem>
                    {projects.map((p) => (
                      <SelectItem key={p} value={p}>
                        {p}
                      </SelectItem>
                    ))}
                    {form.project && !projects.includes(form.project) ? (
                      <SelectItem value={form.project}>{form.project}（目录已删）</SelectItem>
                    ) : null}
                  </SelectContent>
                </Select>
              </div>
              <ApprovalBypassSwitch checked={form.bypassToolApproval} onChange={value => setForm(current => current ? { ...current, bypassToolApproval: value } : current)} />
              <div className="flex items-center justify-between gap-3">
                <span className="text-sm">启用</span>
                <Switch
                  checked={form.enabled}
                  onCheckedChange={(v) =>
                    setForm((f) => (f ? { ...f, enabled: v } : f))
                  }
                />
              </div>
            </div>
          ) : null}
          <DialogFooter className="gap-2">
            <Button variant="outline" onClick={() => setEditOpen(false)} disabled={saving}>
              取消
            </Button>
            <Button onClick={() => void saveEdit()} disabled={saving}>
              {saving ? <Loader2 className="size-3.5 animate-spin" /> : null}
              保存
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ApprovalBypassSwitch({ checked, onChange }: { checked: boolean; onChange: (value: boolean) => void }) {
  return <div className="flex items-start justify-between gap-4 py-2">
    <div className="space-y-1"><p className="text-sm">绕过始终审批</p><p className="text-xs text-muted-foreground">仅此任务运行时自动继续。显式拒绝、人工审批规则和 AI 审批仍然生效。</p></div>
    <Switch className="mt-0.5 shrink-0" aria-label="绕过始终审批" checked={checked} onCheckedChange={onChange} />
  </div>;
}

function TaskRow({
  schedule: s,
  busy,
  onOpen,
  onToggle,
  onRun,
  onDelete,
}: {
  schedule: AgentSchedule;
  busy: boolean;
  onOpen: () => void;
  onToggle: (on: boolean) => void;
  onRun: () => void;
  onDelete: () => void;
}) {
  return (
    <div
      className={cn(
        "group flex items-center gap-1 rounded-lg px-1 py-1.5",
        "hover:bg-muted/50",
      )}
    >
      <button type="button" onClick={onOpen} className="min-w-0 flex-1 text-left">
        <div className="truncate text-sm">{s.name}</div>
        <div className="truncate text-[11px] text-muted-foreground">
          {describeTrigger(s)}
          {s.enabled && s.triggerKind === "cron" && s.nextRunAt
            ? ` · ${formatRelativeTime(s.nextRunAt)}`
            : null}
          {s.enabled && s.triggerKind === "listener" ? " · 等事件" : null}
          {!s.enabled ? " · 已暂停" : null}
        </div>
      </button>

      <div className="flex shrink-0 items-center opacity-100 md:opacity-0 md:group-hover:opacity-100 md:group-focus-within:opacity-100">
        <button
          type="button"
          title="立即运行"
          aria-label={`立即运行 ${s.name}`}
          disabled={busy}
          onClick={onRun}
          className="rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
        >
          {busy ? (
            <Loader2 className="size-3.5 animate-spin" />
          ) : (
            <Play className="size-3.5" />
          )}
        </button>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label={`${s.name} 的更多操作`}
                className="rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
              />
            }
          >
            <MoreHorizontal className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-28">
            <DropdownMenuItem onClick={onOpen}>编辑</DropdownMenuItem>
            <DropdownMenuItem onClick={() => onToggle(!s.enabled)}>
              {s.enabled ? "暂停" : "启用"}
            </DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={onDelete}>
              <Trash2 />
              删除
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  );
}

function TaskPageRow({
  schedule: s,
  busy,
  onOpen,
  onToggle,
  onRun,
  onDelete,
}: {
  schedule: AgentSchedule;
  busy: boolean;
  onOpen: () => void;
  onToggle: (on: boolean) => void;
  onRun: () => void;
  onDelete: () => void;
}) {
  return (
    <div
      className={cn(
        "group grid grid-cols-[minmax(0,1fr)_auto] items-center gap-1 rounded-lg px-2 py-2.5 transition-colors duration-150 ease-fluid hover:bg-muted/35",
        "md:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_7.5rem_5.5rem_auto] md:gap-3",
      )}
    >
      <button type="button" onClick={onOpen} className="min-w-0 text-left">
        <div className="text-sm font-medium [overflow-wrap:anywhere]">{s.name}</div>
        <div className="mt-1 text-xs text-muted-foreground md:hidden">
          {describeTrigger(s)}
          {s.enabled && s.triggerKind === "cron" && s.nextRunAt
            ? ` · ${formatRelativeTime(s.nextRunAt)}`
            : null}
        </div>
      </button>
      <div className="hidden truncate text-sm text-muted-foreground md:block">
        {describeTrigger(s)}
      </div>
      <div className="hidden text-sm text-muted-foreground md:block">
        {s.enabled
          ? s.triggerKind === "listener"
            ? "等事件"
            : formatRelativeTime(s.nextRunAt)
          : "已暂停"}
      </div>
      <div
        className="text-xs text-muted-foreground md:text-sm"
        title={formatAbsoluteTime(s.lastRunAt)}
      >
        <span className="md:hidden">{!s.enabled && "已暂停，"}上次运行 </span>
        {statusLabel(s.lastStatus)}
      </div>
      <div className="flex shrink-0 items-center justify-end max-md:col-start-2 max-md:row-span-2 max-md:row-start-1 max-md:[&_button]:size-10">
        <button
          type="button"
          title="立即运行"
          aria-label={`立即运行 ${s.name}`}
          disabled={busy}
          onClick={onRun}
          className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
        >
          {busy ? (
            <Loader2 className="size-3.5 animate-spin" />
          ) : (
            <Play className="size-3.5" />
          )}
        </button>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label={`${s.name} 的更多操作`}
                className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
              />
            }
          >
            <MoreHorizontal className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-28">
            <DropdownMenuItem onClick={onOpen}>编辑</DropdownMenuItem>
            <DropdownMenuItem onClick={() => onToggle(!s.enabled)}>
              {s.enabled ? "暂停" : "启用"}
            </DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={onDelete}>
              <Trash2 />
              删除
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  );
}

function WebhookSecretBlock({
  agentId,
  schedule,
}: {
  agentId: string | null;
  schedule: AgentSchedule;
}) {
  const [secret, setSecret] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.success("已复制");
    } catch {
      toast.error("复制失败");
    }
  }
  return (
    <div className="space-y-1.5">
      <Label>Webhook</Label>
      <p className="break-all text-xs text-muted-foreground">{schedule.webhookUrl}</p>
      <div className="flex flex-wrap gap-1.5">
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => void copy(schedule.webhookUrl ?? "")}
        >
          <Copy className="size-3.5" />
          复制 URL
        </Button>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={!agentId || busy}
          onClick={() => {
            if (!agentId) return;
            setBusy(true);
            void revealWebhookSecret(agentId, schedule.id)
              .then((s) => {
                setSecret(s);
                return copy(s);
              })
              .catch((err) => toast.error(err instanceof Error ? err.message : String(err)))
              .finally(() => setBusy(false));
          }}
        >
          {busy ? <Loader2 className="size-3.5 animate-spin" /> : null}
          复制密钥
        </Button>
      </div>
      {secret ? (
        <p className="break-all font-mono text-[11px] text-muted-foreground">{secret}</p>
      ) : (
        <p className="text-[11px] text-muted-foreground">密钥只在面板里，Agent 看不到。</p>
      )}
    </div>
  );
}
