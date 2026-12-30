"use client";

import { useId, useRef, useState } from "react";
import { Popover } from "@base-ui/react/popover";
import { Check, Pencil, Pipette, RotateCcw, X } from "lucide-react";
import { AgentCharacter } from "@/components/chat/agent-character";
import { BotAvatar } from "@/components/chat/bot-avatar";
import { Button } from "@/components/ui/button";
import {
  BOT_COLOR_PRESETS,
  BOT_SHAPE_PRESETS,
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
} from "@/lib/bot-appearance";
import { cn } from "@/lib/utils";
import styles from "./agent-edit-sheet.module.css";

export type BotAppearance = {
  avatarColor: string | null;
  avatarShape: string | null;
  avatarUrl: string | null;
};

export function BotAppearancePicker({
  name,
  value,
  onSave,
}: {
  name: string;
  value: BotAppearance;
  onSave: (appearance: BotAppearance) => void;
}) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const [draft, setDraft] = useState<BotAppearance | null>(null);
  const { avatarColor, avatarShape, avatarUrl } = draft ?? value;
  const shape = normalizeBotShape(avatarShape);
  const color = resolveBotColor(name, avatarColor);
  const preset = avatarColor
    ? BOT_COLOR_PRESETS.find((item) => item.value === color.toLowerCase())
    : null;
  const custom = Boolean(avatarColor && !preset);
  const colors = [
    { id: "auto", label: "随名称配色", value: resolveBotColor(name, null) },
    ...BOT_COLOR_PRESETS,
  ];

  function change(patch: Partial<BotAppearance>) {
    setDraft({ avatarUrl, avatarColor, avatarShape, ...patch });
  }

  return (
    <Popover.Root
      modal
      open={draft !== null}
      onOpenChange={(open) => setDraft(open ? value : null)}
    >
      <Popover.Trigger
        ref={trigger}
        type="button"
        aria-label="编辑头像"
        title="编辑头像"
        className="group relative grid size-20 shrink-0 cursor-pointer place-items-center rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        {avatarUrl ? (
          <BotAvatar name={name} url={avatarUrl} className="size-18" />
        ) : (
          <AgentCharacter
            ariaHidden
            name={name}
            color={avatarColor}
            shape={shape}
            mood="idle"
            staticFrame
            className="size-20"
            svgClassName="size-20"
          />
        )}
        <span className="absolute right-0 bottom-0 grid size-6 place-items-center rounded-full border border-border bg-card text-muted-foreground group-hover:text-foreground">
          <Pencil className="size-3.5" />
        </span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner side="bottom" align="start" sideOffset={8} collisionPadding={12} className="z-[var(--z-popover,60)]">
          <Popover.Popup
            aria-label="头像外观"
            finalFocus={trigger}
            className="max-h-(--available-height) w-[min(22rem,calc(100vw-24px))] overflow-y-auto overscroll-contain rounded-xl border border-border bg-popover p-3 text-body text-popover-foreground shadow-surface-5 outline-none"
          >
            <div className="flex min-h-7 items-center justify-between gap-2">
              {avatarUrl ? (
                <Button variant="ghost" size="compact" onClick={() => change({ avatarUrl: null })}>
                  移除图片，使用角色
                </Button>
              ) : (
                <span id={`${id}-shape-label`} className="text-caption text-muted-foreground">
                  形状
                </span>
              )}
              <Popover.Close
                aria-label="取消编辑头像"
                render={
                  <Button variant="ghost" size="icon-compact">
                    <X />
                  </Button>
                }
              />
            </div>
            {!avatarUrl && (
              <>
                <fieldset aria-labelledby={`${id}-shape-label`}>
                  <div className="mt-1 grid grid-cols-6 gap-y-1">
                    {BOT_SHAPE_PRESETS.map((option) => (
                      <label
                        key={option.id}
                        title={option.label}
                        className={cn(styles.choice, "h-12", shape === option.id && "bg-selected")}
                      >
                        <input
                          type="radio"
                          name={`${id}-shape`}
                          aria-label={option.label}
                          checked={shape === option.id}
                          onChange={() =>
                            change({ avatarShape: option.id === "blob" ? null : option.id })
                          }
                        />
                        <AgentCharacter
                          staticFrame
                          ariaHidden
                          name={name}
                          mood="idle"
                          color={avatarColor}
                          shape={option.id}
                          className="pointer-events-none size-9"
                          svgClassName="size-9"
                        />
                      </label>
                    ))}
                  </div>
                </fieldset>
                <fieldset className="mt-3 border-b border-border pb-3">
                  <legend className="text-caption text-muted-foreground">颜色</legend>
                  <div className="mt-1 grid grid-cols-7">
                    {colors.map((option) => {
                      const auto = option.id === "auto";
                      const selected = auto ? !avatarColor : preset?.id === option.id;
                      return (
                        <label key={option.id} title={option.label} className={styles.choice}>
                          <input
                            type="radio"
                            name={`${id}-color`}
                            aria-label={option.label}
                            checked={selected}
                            onChange={() => change({ avatarColor: auto ? null : option.value })}
                          />
                          <span
                            className={cn(
                              styles.dot,
                              selected && "outline-2 outline-offset-2 outline-foreground",
                            )}
                            style={{
                              backgroundColor: option.value,
                              color: resolveBotEyeColor(option.value),
                            }}
                          >
                            {auto ? "A" : selected && <Check className="size-3.5" />}
                          </span>
                        </label>
                      );
                    })}
                    <label title="自定义颜色" className={styles.choice}>
                      <input
                        type="color"
                        aria-label="选择自定义头像颜色"
                        value={/^#[0-9a-f]{6}$/i.test(color) ? color : "#228aff"}
                        onChange={(event) => change({ avatarColor: event.target.value })}
                      />
                      <span
                        className={cn(
                          styles.dot,
                          custom
                            ? "outline-2 outline-offset-2 outline-foreground"
                            : "border-dashed border-muted-foreground",
                        )}
                        style={
                          custom
                            ? { backgroundColor: color, color: resolveBotEyeColor(color) }
                            : undefined
                        }
                      >
                        <Pipette className="size-3.5" />
                      </span>
                    </label>
                  </div>
                </fieldset>
                <div className="mt-3 flex items-center justify-between gap-2">
                  <Button
                    variant="ghost"
                    size="compact"
                    leadingIcon={RotateCcw}
                    disabled={!avatarColor && shape === "blob"}
                    onClick={() => change({ avatarColor: null, avatarShape: null })}
                  >
                    恢复默认
                  </Button>
                  <Popover.Close
                    render={<Button size="compact" />}
                    onClick={() => {
                      if (draft) onSave(draft);
                    }}
                  >
                    保存
                  </Popover.Close>
                </div>
              </>
            )}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}
