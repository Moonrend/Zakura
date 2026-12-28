"use client";

import type { McpToolPermissionState } from "@/lib/mcp-config";
import { Switch } from "@/components/ui/switch";

type McpToolPermissionsPanelProps = {
  rules: McpToolPermissionState[];
  disabled?: boolean;
  onChange: (ruleId: string, enabled: boolean) => void;
  className?: string;
};

export function McpToolPermissionsPanel({ rules, disabled, onChange, className }: McpToolPermissionsPanelProps) {
  if (!rules.length) return null;
  return (
    <section className={className}>
      <h3 className="mb-1 text-base font-medium">工具权限</h3>
      <ul className="space-y-1 rounded-xl bg-muted/50 px-4">
        {rules.map((rule) => (
          <li key={rule.id} className="flex items-center justify-between gap-3 py-3">
            <div className="min-w-0 [overflow-wrap:anywhere]">
              <p>{rule.label}</p>
              {rule.description ? <p className="mt-1 text-muted-foreground">{rule.description}</p> : null}
              {rule.tools.length ? <p className="mt-1 text-muted-foreground">{rule.tools.join("、")}</p> : null}
            </div>
            <Switch aria-label={rule.label} checked={rule.enabled} disabled={disabled}
              onCheckedChange={(enabled) => onChange(rule.id, enabled)} />
          </li>
        ))}
      </ul>
    </section>
  );
}
