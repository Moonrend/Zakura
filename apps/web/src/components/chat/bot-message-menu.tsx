"use client";
import { ContextMenu } from "@base-ui/react/context-menu";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import { api } from "@/lib/api";

export type BotMessageReaction = {
  userId: string;
  emoji: string;
  actorKind?: string;
  actorName?: string;
};

export function BotMessageMenu({
  text,
  mine,
  path,
  viewer,
  reply,
  liveReactions,
  disableActiveScale = false,
  children,
}: {
  text: string;
  mine: boolean;
  path: string;
  viewer?: string;
  reply: () => void;
  liveReactions?: BotMessageReaction[];
  disableActiveScale?: boolean;
  children?: ReactNode;
}) {
  const [fetchedReactions, setFetchedReactions] = useState<BotMessageReaction[] | null>(null);
  const mouseHold = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const didLongPressRef = useRef(false);
  const cancelHold = () => clearTimeout(mouseHold.current);
  useEffect(() => cancelHold, []);

  // Reset local override whenever live stream delivers updated reactions.
  useEffect(() => {
    if (liveReactions) {
      setFetchedReactions(null);
    }
  }, [liveReactions]);

  const reactions = fetchedReactions ?? liveReactions ?? [];

  const groupedReactions = useMemo(() => {
    const byEmoji = new Map<string, { count: number; names: string[]; mine: boolean }>();
    for (const r of reactions) {
      const cur = byEmoji.get(r.emoji) ?? { count: 0, names: [], mine: false };
      cur.count += 1;
      if (r.actorName && !cur.names.includes(r.actorName)) {
        cur.names.push(r.actorName);
      }
      if (viewer && r.userId === viewer) {
        cur.mine = true;
      }
      byEmoji.set(r.emoji, cur);
    }
    return Array.from(byEmoji.entries());
  }, [reactions, viewer]);

  const refresh = async () => {
    const result = await api<{ reactions: BotMessageReaction[] }>(path, { cacheTtlMs: false });
    setFetchedReactions(result.reactions);
  };
  async function react(emoji: string) {
    try {
      const remove = reactions.some((r) => r.userId === viewer && r.emoji === emoji);
      await api(
        remove ? `${path}?emoji=${encodeURIComponent(emoji)}` : path,
        remove ? { method: "DELETE" } : { method: "POST", json: { emoji } },
      );
      await refresh();
    } catch {
      toast.error("未能保存反应");
    }
  }
  const item = "cursor-default rounded-md px-3 py-2 text-sm outline-none data-highlighted:bg-muted";
  return (
    <div className="w-fit min-w-0 max-w-full select-none [-webkit-touch-callout:none]">
      <ContextMenu.Root
        onOpenChange={(open) => {
          if (open) void refresh().catch(() => toast.error("未能读取反应"));
        }}
      >
        <ContextMenu.Trigger
          tabIndex={0}
          onPointerDown={(event) => {
            didLongPressRef.current = false;
            if (event.pointerType !== "mouse" || event.button !== 0) return;
            const target = event.currentTarget;
            const { clientX, clientY } = event;
            cancelHold();
            mouseHold.current = setTimeout(() => {
              didLongPressRef.current = true;
              target.dispatchEvent(
                new MouseEvent("contextmenu", {
                  bubbles: true,
                  cancelable: true,
                  clientX,
                  clientY,
                  button: 2,
                }),
              );
            }, 450);
          }}
          onPointerMove={(event) => {
            if (event.movementX || event.movementY) cancelHold();
          }}
          onPointerUp={cancelHold}
          onPointerCancel={cancelHold}
          onPointerLeave={cancelHold}
          onClickCapture={(event) => {
            if (didLongPressRef.current) {
              didLongPressRef.current = false;
              event.preventDefault();
              event.stopPropagation();
            }
          }}
          className={`relative block max-w-full select-none ${disableActiveScale ? "" : "motion-safe:transition-transform motion-safe:duration-200 motion-safe:active:scale-[.96]"} whitespace-pre-wrap break-normal [overflow-wrap:break-word] [line-break:auto] rounded-[18px] px-3.5 py-2 text-[17px] leading-[23px] md:text-[14px] md:leading-5 ${mine ? "bg-[#595959] text-white" : "bg-neutral-100 text-neutral-950 dark:bg-[#212121] dark:text-neutral-100"}`}
        >
          {children ?? text}
        </ContextMenu.Trigger>
        <ContextMenu.Portal>
          <ContextMenu.Positioner className="z-50">
            <ContextMenu.Popup className="min-w-48 origin-[var(--transform-origin)] rounded-xl border border-border/75 bg-popover p-1.5 text-popover-foreground shadow-surface-5 outline-none motion-safe:duration-150 motion-safe:data-open:animate-in motion-safe:data-open:zoom-in-95">
              <div className="flex">
                {["👍", "❤️", "😂", "😮", "🎉"].map((emoji) => (
                  <ContextMenu.Item
                    key={emoji}
                    aria-label={`反应 ${emoji}`}
                    className={item}
                    onClick={() => void react(emoji)}
                  >
                    {emoji}
                  </ContextMenu.Item>
                ))}
              </div>
              <ContextMenu.Item
                className={item}
                onClick={() => {
                  if (navigator.clipboard)
                    void navigator.clipboard.writeText(text).catch(() => toast.error("未能复制消息"));
                  else toast.error("当前浏览器不支持剪贴板");
                }}
              >
                复制
              </ContextMenu.Item>
              <ContextMenu.Item className={item} onClick={reply}>
                回复
              </ContextMenu.Item>
            </ContextMenu.Popup>
          </ContextMenu.Positioner>
        </ContextMenu.Portal>
      </ContextMenu.Root>
      {groupedReactions.length > 0 && (
        <div className={`mt-1 flex flex-wrap gap-1 px-1 ${mine ? "justify-end" : "justify-start"}`}>
          {groupedReactions.map(([emoji, info]) => (
            <button
              key={emoji}
              type="button"
              title={info.names.length > 0 ? info.names.join("、") : undefined}
              onClick={() => void react(emoji)}
              className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs transition-colors ${
                info.mine
                  ? "border-foreground/30 bg-accent text-foreground"
                  : "border-border/60 bg-muted/60 text-muted-foreground hover:bg-muted"
              }`}
            >
              <span>{emoji}</span>
              {info.names.length === 1 && info.count === 1 ? (
                <span className="max-w-20 truncate text-[11px]">{info.names[0]}</span>
              ) : (
                <span className="text-[11px]">{info.count}</span>
              )}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
