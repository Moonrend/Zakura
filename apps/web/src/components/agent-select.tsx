"use client";

import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { cn } from "@/lib/utils";

export function AgentSelect({ agents, value, onChange, label, extraOption, id, className }: {
  agents: ReadonlyArray<{ id: string; name: string }>;
  value: string | null;
  onChange: (id: string) => void;
  label: string;
  extraOption?: { value: string; label: string };
  id?: string;
  className?: string;
}) {
  const items = agents.map(agent => ({ value: agent.id, label: agent.name }));
  if (extraOption) items.unshift(extraOption);

  return (
    <Select items={items} value={value} disabled={!items.length} onValueChange={next => {
      if (next !== null) onChange(next);
    }}>
      <SelectTrigger id={id} aria-label={label} className={cn("w-full min-w-0 max-w-full", className)}>
        <SelectValue className="min-w-0 overflow-hidden" placeholder={items.length ? "选择 Agent" : "暂无 Agent"}>
          {selected => <span className="truncate">{items.find(item => item.value === selected)?.label ?? (items.length ? "选择 Agent" : "暂无 Agent")}</span>}
        </SelectValue>
      </SelectTrigger>
      <SelectContent align="start">
        {items.map(item => <SelectItem key={item.value} value={item.value}>
          <span className="min-w-0 truncate" title={item.label}>{item.label}</span>
        </SelectItem>)}
      </SelectContent>
    </Select>
  );
}
