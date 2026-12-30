"use client";

import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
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
    <Select value={value ?? undefined} disabled={!items.length} onValueChange={next => onChange(next)}>
      <SelectTrigger
        id={id}
        aria-label={label}
        placeholder={items.length ? "选择 Agent" : "暂无 Agent"}
        className={cn("w-full min-w-0 max-w-full", className)}
      />
      <SelectContent>
        {items.map((item, index) => (
          <SelectItem key={item.value} index={index} value={item.value} title={item.label}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
