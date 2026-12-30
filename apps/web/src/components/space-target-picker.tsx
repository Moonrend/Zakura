"use client";

import { Checkbox } from "@/components/ui/checkbox";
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

const optionClass =
  "flex min-h-8 min-w-0 cursor-pointer items-center gap-2 rounded-[4px] px-2 text-body hover:bg-hover has-data-disabled:pointer-events-none has-data-disabled:opacity-50";

/**
 * 安装目标选择：默认「全部空间」，也可以逐个勾选。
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
    <div role="group" aria-label="安装到" className={cn("flex min-w-0 flex-col gap-1", className)}>
      <p className="text-caption text-muted-foreground">安装到</p>
      <label className={cn(optionClass, "font-medium")}>
        <Checkbox
          checked={value.all && spaces.length > 0}
          indeterminate={!value.all && count > 0 && count < spaces.length}
          disabled={disabled || spaces.length === 0}
          onCheckedChange={(all) => onChange({ all, spaceIds: [] })}
        />
        <span className="min-w-0 flex-1 truncate">全部空间</span>
        <span className="shrink-0 text-caption font-normal text-muted-foreground">
          {value.all ? `${spaces.length} 个` : `已选 ${count} / ${spaces.length}`}
        </span>
      </label>

      {spaces.length === 0 ? (
        <p className="px-2 text-caption text-muted-foreground">还没有空间，先创建一个。</p>
      ) : (
        <div className="flex max-h-60 min-w-0 flex-col gap-0.5 overflow-y-auto pl-6">
          {spaces.map((space) => (
            <label key={space.id} className={optionClass} title={space.name}>
              <Checkbox
                checked={value.all || value.spaceIds.includes(space.id)}
                disabled={disabled}
                onCheckedChange={(checked) => toggle(space.id, checked)}
              />
              <span className="min-w-0 truncate">{space.name}</span>
            </label>
          ))}
        </div>
      )}
    </div>
  );
}
