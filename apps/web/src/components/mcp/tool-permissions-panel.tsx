"use client";

import type { McpToolPermissionState } from "@/lib/mcp-config";
import { Switch } from "@/components/ui/switch";
import { SettingsSection, SettingsRow, switchLabelHidden } from "@/components/settings-shell";
import { mcpToolTitle, type McpToolRow } from "@/components/mcp/capability-explorers";

type McpToolPermissionsPanelProps = {
  rules: McpToolPermissionState[];
  disabled?: boolean;
  onChange: (ruleId: string, enabled: boolean) => void;
  className?: string;
  /** Listed tools, used to show each rule tool's MCP title next to its name. */
  tools?: McpToolRow[];
};

function ruleToolLabel(name: string, tools?: McpToolRow[]) {
  const tool = tools?.find((t) => (t.localName ?? t.qualifiedName) === name || t.qualifiedName === name);
  const title = tool ? mcpToolTitle(tool) : undefined;
  return title && title !== name ? `${title}（${name}）` : name;
}

export function McpToolPermissionsPanel({ rules, disabled, onChange, className, tools }: McpToolPermissionsPanelProps) {
  if (!rules.length) return null;
  return (
    <SettingsSection title="工具权限" className={className}>
      {rules.map((rule) => (
        <SettingsRow
          key={rule.id}
          label={rule.label}
          description={
            rule.description || rule.tools.length ? (
              <>
                {rule.description ? <span className="block">{rule.description}</span> : null}
                {rule.tools.length ? <span className="block wrap-anywhere">{rule.tools.map((name) => ruleToolLabel(name, tools)).join("、")}</span> : null}
              </>
            ) : undefined
          }
        >
          <Switch
            label={rule.label}
            checked={rule.enabled}
            disabled={disabled}
            onToggle={() => onChange(rule.id, !rule.enabled)}
            className={switchLabelHidden}
          />
        </SettingsRow>
      ))}
    </SettingsSection>
  );
}
