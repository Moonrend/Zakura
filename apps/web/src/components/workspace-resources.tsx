"use client";

import { useId } from "react";
import { SettingsRow } from "@/components/settings-shell";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import type { RuntimeNode } from "@/lib/runners";

export type Resources = { cpuMillis: number; memoryMiB: number; storageGiB: number };
export const standardResources: Resources = { cpuMillis: 2000, memoryMiB: 4096, storageGiB: 20 };
const presets = [
  { name: "轻量", limits: { cpuMillis: 500, memoryMiB: 1024, storageGiB: 5 } },
  { name: "基础", limits: { cpuMillis: 1000, memoryMiB: 2048, storageGiB: 10 } },
  { name: "标准", limits: standardResources },
  { name: "高性能", limits: { cpuMillis: 4000, memoryMiB: 8192, storageGiB: 50 } },
  { name: "大型", limits: { cpuMillis: 8000, memoryMiB: 16384, storageGiB: 100 } },
  { name: "无限制", limits: { cpuMillis: 0, memoryMiB: 0, storageGiB: 0 } },
];
const fields = [
  { key: "cpuMillis", label: "处理器", max: 2000, options: [500, 1000, 1500, 2000, 3000, 4000, 6000, 8000, 12000, 16000, 0] },
  { key: "memoryMiB", label: "内存", max: 4096, options: [512, 1024, 2048, 3072, 4096, 6144, 8192, 12288, 16384, 32768, 65536, 0] },
  { key: "storageGiB", label: "数据盘空间", max: 50, options: [1, 5, 10, 20, 30, 50, 100, 200, 500, 1024, 0] },
] as const;

function format(key: keyof Resources, n: number) {
  if (!n) return "无限制";
  if (key === "cpuMillis") return `${n / 1000} 核`;
  if (key === "memoryMiB") return n < 1024 ? `${n} MiB` : `${n / 1024} GiB`;
  return `${n} GiB`;
}
export function resourceSummary(r: Resources) {
  return `处理器 ${format("cpuMillis", r.cpuMillis)} · 内存 ${format("memoryMiB", r.memoryMiB)} · 数据盘 ${format("storageGiB", r.storageGiB)}`;
}
export function availableResources(r: Resources, node?: RuntimeNode) {
  return !(node?.isShared || node?.access === "shared") || fields.every(f => r[f.key] > 0 && r[f.key] <= f.max);
}

export function WorkspaceResources({ value, onChange, node, disabled, usedBytes }: {
  value: Resources; onChange: (next: Resources) => void; node?: RuntimeNode; disabled?: boolean; usedBytes?: number | null;
}) {
  const id = useId();
  const shared = node?.isShared || node?.access === "shared";
  const preset = presets.find(p => fields.every(f => p.limits[f.key] === value[f.key]));
  const usage = usedBytes == null ? "" : `上次统计已用 ${(usedBytes / 2 ** 30).toFixed(2)} GiB。`;
  return <>
    <SettingsRow label="资源档位" htmlFor={`${id}-preset`} description={shared ? "共享节点最多 2 核、4 GiB 内存、50 GiB 数据盘。" : "选择档位后仍可单独调整。无限制时受节点容量和策略约束。"}>
      <Select value={preset?.name ?? "自定义"} disabled={disabled} onValueChange={name => {
        const next = presets.find(p => p.name === name);
        if (next) onChange(next.limits);
      }}>
        <SelectTrigger id={`${id}-preset`} aria-label="资源档位" className="w-60 max-w-full" />
        <SelectContent>
          {presets.map(({ name, limits }, index) => <SelectItem index={index} key={name} value={name} disabled={!availableResources(limits, node)}>
            {limits.cpuMillis ? `${name} · ${limits.cpuMillis / 1000} 核 / ${limits.memoryMiB / 1024} GiB / ${limits.storageGiB} GiB` : name}
          </SelectItem>)}
          {!preset && <SelectItem index={presets.length} value="自定义" disabled>自定义</SelectItem>}
        </SelectContent>
      </Select>
    </SettingsRow>
    {fields.map(({ key, label, max, options }) => (
      <SettingsRow key={key} label={label} htmlFor={`${id}-${key}`} description={key === "storageGiB" ? `${usage}软限制，定期检查 /workspace，超额后停止工作区并保留文件。` : undefined}>
        <Select value={String(value[key])} disabled={disabled} onValueChange={v => { if (v != null) onChange({ ...value, [key]: Number(v) }); }}>
          <SelectTrigger id={`${id}-${key}`} aria-label={label} className="w-60 max-w-full" />
          <SelectContent>
            {Array.from(new Set<number>([...options, value[key]])).map((n, index) => <SelectItem key={n} index={index} value={String(n)} disabled={!!shared && (!n || n > max)}>{format(key, n)}</SelectItem>)}
          </SelectContent>
        </Select>
      </SettingsRow>
    ))}
  </>;
}
