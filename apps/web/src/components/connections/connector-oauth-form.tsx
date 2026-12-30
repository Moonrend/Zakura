"use client";

import { ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { SettingsRow, switchLabelHidden } from "@/components/settings-shell";
import { cn } from "@/lib/utils";

export type ConnectorOauthField = {
  key: string;
  label: string;
  type: "text" | "secret" | "url" | "textarea" | "select" | "boolean";
  required?: boolean;
  placeholder?: string;
  help?: string;
  options?: Array<{ value: string; label: string }>;
  defaultValue?: string;
};

export type ConnectorOauthFormProps = {
  title?: string;
  description?: string;
  fields: ConnectorOauthField[];
  configuredFields: string[];
  draft: Record<string, string>;
  onDraftChange: (next: Record<string, string>) => void;
  enabled: boolean;
  onEnabledChange: (enabled: boolean) => void;
  redirectUri?: string;
  docsUrl?: string;
  canManage: boolean;
  lockedHint?: string;
  saving?: boolean;
  onSave: () => void;
  enableLabel?: string;
  enableHint?: string;
  plain?: boolean;
  className?: string;
};

/** 连接器配置表单：OAuth、静态令牌和自定义字段共用 */
export function ConnectorOauthForm({
  title,
  description,
  fields,
  configuredFields,
  draft,
  onDraftChange,
  enabled,
  onEnabledChange,
  redirectUri,
  docsUrl,
  canManage,
  lockedHint,
  saving,
  onSave,
  enableLabel = "启用",
  enableHint,
  plain = false,
  className,
}: ConnectorOauthFormProps) {
  const resolvedTitle = title ?? (plain ? undefined : "OAuth 客户端");

  return (
    <section className={cn("flex flex-col gap-4", className)}>
      {resolvedTitle || description ? (
        <header>
          {resolvedTitle ? <h2 className="text-subtitle font-medium">{resolvedTitle}</h2> : null}
          {description ? (
            <p className="mt-0.5 text-caption text-muted-foreground">{description}</p>
          ) : null}
        </header>
      ) : null}

      <SettingsRow label={enableLabel} description={enableHint} className="py-0">
        <Switch
          label={enableLabel}
          className={switchLabelHidden}
          checked={enabled}
          onToggle={() => onEnabledChange(!enabled)}
          disabled={!canManage}
        />
      </SettingsRow>

      {fields.map((field) => {
        const placeholder = configuredFields.includes(field.key)
          ? "已保存；留空保持原值"
          : field.placeholder ?? field.defaultValue;
        const id = `cred-${field.key}`;
        const label = `${field.label}${field.required ? " *" : ""}`;
        if (field.type === "boolean") {
          return (
            <Switch
              key={field.key}
              label={field.label}
              checked={draft[field.key] === "true"}
              onToggle={() => onDraftChange({ ...draft, [field.key]: String(draft[field.key] !== "true") })}
              disabled={!canManage}
            />
          );
        }
        return (
          <Field key={field.key}>
            <FieldLabel htmlFor={id}>{label}</FieldLabel>
            {field.type === "select" ? (
              <Select
                value={(draft[field.key] ?? field.defaultValue ?? "") || undefined}
                onValueChange={(value) => onDraftChange({ ...draft, [field.key]: value ?? "" })}
                disabled={!canManage}
              >
                <SelectTrigger id={id} className="w-full" placeholder={field.placeholder ?? "请选择"} />
                <SelectContent>
                  {(field.options ?? [])
                    .filter((option) => option.value !== "")
                    .map((option, index) => (
                      <SelectItem key={option.value} index={index} value={option.value}>
                        {option.label}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
            ) : field.type === "textarea" ? (
              <Textarea
                id={id}
                value={draft[field.key] ?? ""}
                onChange={(event) => onDraftChange({ ...draft, [field.key]: event.target.value })}
                placeholder={placeholder}
                autoComplete="off"
                disabled={!canManage}
              />
            ) : (
              <Input
                id={id}
                type={field.type === "secret" ? "password" : "text"}
                value={draft[field.key] ?? ""}
                onChange={(event) => onDraftChange({ ...draft, [field.key]: event.target.value })}
                placeholder={placeholder}
                autoComplete="off"
                disabled={!canManage}
              />
            )}
            {field.help ? <FieldDescription>{field.help}</FieldDescription> : null}
          </Field>
        );
      })}

      {redirectUri ? <InputCopy label="OAuth 回调 URI" value={redirectUri} className="font-mono" /> : null}

      {docsUrl ? (
        <a
          href={docsUrl}
          target="_blank"
          rel="noreferrer"
          className="inline-flex w-fit items-center gap-1 rounded-[2px] text-caption text-muted-foreground hover:text-foreground"
        >
          打开厂商控制台
          <ExternalLink aria-hidden="true" className="size-3" />
        </a>
      ) : null}

      <div className="flex items-center justify-between gap-3 pt-2">
        {!canManage ? (
          <p className="text-caption text-muted-foreground">
            {lockedHint ?? "仅管理员可修改"}
          </p>
        ) : (
          <span />
        )}
        <Button onClick={onSave} loading={saving} disabled={!canManage}>
          保存
        </Button>
      </div>
    </section>
  );
}
