"use client";

import {
  effectivePermission,
  groupCatalog,
  type PermissionCatalogItem,
  type PermissionOverride,
} from "@/lib/permissions";
import { SettingsRow, SettingsSection } from "@/components/settings-shell";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";

export type OverrideChoice = "inherit" | PermissionOverride;

const CHOICES: Array<{ value: OverrideChoice; label: string }> = [
  { value: "inherit", label: "跟随默认" },
  { value: "allow", label: "允许" },
  { value: "deny", label: "禁止" },
];

const CHOICE_LABEL: Record<OverrideChoice, string> = { inherit: "跟随默认", allow: "允许", deny: "禁止" };

/**
 * One permission per row, grouped: 跟随默认 / 允许 / 禁止 and the result.
 * `defaults` is null when the viewer can't read the team defaults; the rows
 * then show the server's effective result only.
 */
export function PermissionOverrideRows({
  catalog,
  defaults,
  overrides,
  effective,
  editable,
  onChoose,
}: {
  catalog: PermissionCatalogItem[];
  defaults: ((key: string) => boolean) | null;
  overrides: Record<string, PermissionOverride>;
  /** The server's effective answer, used where the defaults are unknown. */
  effective?: Record<string, boolean>;
  editable: boolean;
  onChoose: (key: string, choice: OverrideChoice) => void;
}) {
  return (
    <div className="flex flex-col gap-6">
      {groupCatalog(catalog).map(({ group, items }) => (
        <SettingsSection key={group} title={group}>
          {items.map((item) => {
            const override = overrides[item.key];
            const defaultValue = defaults?.(item.key);
            const allowed =
              defaultValue === undefined ? Boolean(effective?.[item.key]) : effectivePermission(defaultValue, override);
            const result = allowed ? "允许" : "不允许";
            const description = override
              ? defaultValue === undefined
                ? `当前${result}，单独设置。`
                : `当前${result}，单独设置。默认${defaultValue ? "允许" : "不允许"}。`
              : `当前${result}，跟随默认。`;
            return (
              <SettingsRow key={item.key} label={item.label} description={description}>
                {editable ? (
                  <Select value={override ?? "inherit"} onValueChange={(value) => onChoose(item.key, value as OverrideChoice)}>
                    <SelectTrigger className="w-32" aria-label={`${item.label}：单独设置`} />
                    <SelectContent>
                      {CHOICES.map((choice, index) => (
                        <SelectItem key={choice.value} index={index} value={choice.value}>
                          {choice.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                ) : (
                  <span className="text-body text-muted-foreground">{CHOICE_LABEL[override ?? "inherit"]}</span>
                )}
              </SettingsRow>
            );
          })}
        </SettingsSection>
      ))}
    </div>
  );
}
