"use client";

import { useId } from "react";
import { ExternalLink, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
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

  const enabledId = useId();
  return (
    <section
      className={cn(
        plain
          ? "space-y-5"
          : "space-y-4 rounded-xl bg-surface-2/60 p-4 ring-1 ring-border/65",
        className,
      )}
    >
      {resolvedTitle || description ? (
        <header>
          {resolvedTitle ? <h2 className="text-sm font-medium">{resolvedTitle}</h2> : null}
          {description ? (
            <p className="mt-1 text-xs text-muted-foreground">{description}</p>
          ) : null}
        </header>
      ) : null}

      <div className="flex items-center justify-between gap-4">
        <div>
          <Label htmlFor={enabledId} className="leading-5">{enableLabel}</Label>
          {enableHint ? (
            <p className="text-xs text-muted-foreground">{enableHint}</p>
          ) : null}
        </div>
        <Switch
          id={enabledId}
          checked={enabled}
          onCheckedChange={onEnabledChange}
          disabled={!canManage}
        />
      </div>

      <div className="space-y-4">
        {fields.map((field) => (
          <div key={field.key} className="space-y-1.5">
            <Label htmlFor={`cred-${field.key}`}>
              {field.label}
              {field.required ? " *" : ""}
            </Label>
            {field.type === "boolean" ? (
              <Switch
                id={`cred-${field.key}`}
                checked={draft[field.key] === "true"}
                onCheckedChange={(checked) =>
                  onDraftChange({ ...draft, [field.key]: String(checked) })
                }
                disabled={!canManage}
              />
            ) : field.type === "select" ? (
              (() => {
                const selectItems = (field.options ?? [])
                  .filter((option) => option.value !== "")
                  .map((option) => ({ value: option.value, label: option.label }));
                const currentValue = (draft[field.key] ?? field.defaultValue ?? "") || null;
                return (
                  <Select
                    value={currentValue}
                    onValueChange={(value) =>
                      onDraftChange({ ...draft, [field.key]: value ?? "" })
                    }
                    items={selectItems}
                    disabled={!canManage}
                  >
                    <SelectTrigger id={`cred-${field.key}`} className="w-full">
                      <SelectValue placeholder={field.placeholder ?? "请选择…"} />
                    </SelectTrigger>
                    <SelectContent>
                      {selectItems.map((option) => (
                        <SelectItem key={option.value} value={option.value}>
                          {option.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                );
              })()
            ) : field.type === "textarea" ? (
              <Textarea
                id={`cred-${field.key}`}
                value={draft[field.key] ?? ""}
                onChange={(event) =>
                  onDraftChange({ ...draft, [field.key]: event.target.value })
                }
                placeholder={
                  configuredFields.includes(field.key)
                    ? "已保存；留空保持原值"
                    : field.placeholder ?? field.defaultValue
                }
                autoComplete="off"
                disabled={!canManage}
              />
            ) : (
              <Input
                id={`cred-${field.key}`}
                type={field.type === "secret" ? "password" : "text"}
                value={draft[field.key] ?? ""}
                onChange={(event) =>
                  onDraftChange({ ...draft, [field.key]: event.target.value })
                }
                placeholder={
                  configuredFields.includes(field.key)
                    ? "已保存；留空保持原值"
                    : field.placeholder ?? field.defaultValue
                }
                autoComplete="off"
                disabled={!canManage}
              />
            )}
            {field.help ? (
              <p className="text-[11px] leading-4 text-muted-foreground">{field.help}</p>
            ) : null}
          </div>
        ))}

        {redirectUri ? (
          <div className="space-y-1.5">
            <Label>OAuth 回调 URI</Label>
            <code className="block break-all rounded-md bg-muted/50 px-2.5 py-2 text-xs">
              {redirectUri}
            </code>
          </div>
        ) : null}

        {docsUrl ? (
          <a
            href={docsUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
          >
            打开厂商控制台
            <ExternalLink className="size-3" />
          </a>
        ) : null}
      </div>

      <div className="flex items-center justify-between gap-3 pt-2">
        {!canManage ? (
          <p className="text-xs text-muted-foreground">
            {lockedHint ?? "仅管理员可修改"}
          </p>
        ) : (
          <span />
        )}
        <Button onClick={onSave} disabled={saving || !canManage}>
          {saving ? <Loader2 className="animate-spin" /> : null}
          保存
        </Button>
      </div>
    </section>
  );
}
