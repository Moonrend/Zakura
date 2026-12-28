"use client";

import { Boxes } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import type { SpaceItem } from "@/lib/spaces";
import { cn } from "@/lib/utils";

export type SpaceTargetValue = {
  /** 安装到全部空间 */
  all: boolean;
  /** all=false 时的选中列表 */
  spaceIds: string[];
};

export function resolveSpaceIds(
  value: SpaceTargetValue,
  spaces: SpaceItem[],
): string[] {
  if (value.all) return spaces.map((s) => s.id);
  return value.spaceIds;
}

/**
 * 安装目标选择：默认「全部空间」，点开可多选。
 * 用于 MCP 安装，避免再塞下拉框。
 */
export function SpaceTargetPicker({
  spaces,
  value,
  onChange,
  disabled,
  className,
}: {
  spaces: SpaceItem[];
  value: SpaceTargetValue;
  onChange: (next: SpaceTargetValue) => void;
  disabled?: boolean;
  className?: string;
}) {
  const count = value.all ? spaces.length : value.spaceIds.length;

  function toggle(id: string, checked: boolean) {
    const set = new Set(value.all ? spaces.map((s) => s.id) : value.spaceIds);
    if (checked) set.add(id);
    else set.delete(id);
    const next = [...set];
    onChange({
      all: next.length === spaces.length && spaces.length > 0,
      spaceIds: next.length === spaces.length ? [] : next,
    });
  }

  return (
    <div className={cn("space-y-2", className)}>
      <div className="flex flex-wrap items-center gap-2">
        <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
          <Boxes className="size-3.5" />
          安装到
        </span>
        <Label className="min-h-10 cursor-pointer px-2 text-xs has-data-disabled:cursor-not-allowed has-data-disabled:opacity-50">
          <Checkbox
            checked={value.all && spaces.length > 0}
            indeterminate={!value.all && count > 0 && count < spaces.length}
            disabled={disabled || spaces.length === 0}
            onCheckedChange={(all) => onChange({ all, spaceIds: [] })}
          />
          全部空间（{spaces.length}）
        </Label>
        {!value.all ? (
          <span className="text-[11px] text-muted-foreground">
            已选 {count} 个
          </span>
        ) : null}
      </div>

      {spaces.length === 0 ? (
        <p className="text-[11px] text-muted-foreground">暂无空间，请先创建</p>
      ) : (
        <div className="flex flex-wrap gap-1.5">
          {spaces.map((space) => {
            const picked = value.all || value.spaceIds.includes(space.id);
            return (
              <Label
                key={space.id}
                className={cn(
                  "inline-flex min-h-10 max-w-full cursor-pointer items-center gap-2 rounded-lg border px-3 py-1 text-xs transition-colors",
                  picked
                    ? "border-foreground/30 bg-muted font-medium text-foreground"
                    : "border-border text-muted-foreground hover:bg-muted/60",
                  disabled && "cursor-not-allowed opacity-50",
                )}
                title={space.name}
              >
                <Checkbox
                  checked={picked}
                  disabled={disabled}
                  onCheckedChange={(checked) => toggle(space.id, checked)}
                />
                <span className="truncate">{space.name}</span>
              </Label>
            );
          })}
        </div>
      )}
    </div>
  );
}
