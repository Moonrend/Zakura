"use client";

import { AnimatePresence, motion } from "framer-motion";
import { Pencil, Trash2, Waypoints } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import type { CloudAgentQueuedMessage } from "@/lib/cloud-agent";

const QUEUE_EASE = [0.32, 0.72, 0, 1] as const;

function previewText(item: CloudAgentQueuedMessage): string {
  const text = item.content.trim();
  if (text) return text;
  return item.attachments?.length
    ? item.attachments.map((a) => a.name).join("、")
    : "空消息";
}

/**
 * 输入框上方的排队消息（服务端权威队列）。
 * 行内只读预览；「编辑」召回主输入框；「立即发送」只打断并用这一条开新回合。
 */
export function MessageQueue({
  items,
  onEdit,
  onRemove,
  onInterrupt,
  className,
}: {
  items: CloudAgentQueuedMessage[];
  onEdit: (messageId: string) => void;
  onRemove: (messageId: string) => void;
  onInterrupt: (messageId: string) => void;
  className?: string;
}) {
  return (
    <AnimatePresence initial={false}>
      {items.length > 0 ? (
        <motion.div
          key="message-queue-wrap"
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: "auto", opacity: 1 }}
          exit={{ height: 0, opacity: 0 }}
          transition={{ duration: 0.2, ease: QUEUE_EASE }}
          className="overflow-hidden"
        >
          <div
            className={cn(
              "flex flex-col items-end gap-1.5 px-1 pb-2",
              className,
            )}
          >
            <AnimatePresence initial={false}>
              {items.map((item, index) => (
                <motion.div
                  key={item.messageId}
                  layout="position"
                  initial={{ opacity: 0, y: 6, scale: 0.97 }}
                  animate={{ opacity: 1, y: 0, scale: 1 }}
                  exit={{ opacity: 0, y: -4, scale: 0.96 }}
                  transition={{ duration: 0.18, ease: QUEUE_EASE }}
                  className={cn(
                    "flex max-w-[min(100%,28rem)] items-center gap-2 py-0.5 pr-0.5 pl-1",
                    item.interrupt && "text-foreground",
                  )}
                >
                  <span className="min-w-0 flex-1 truncate text-sm text-foreground/90">
                    {previewText(item)}
                  </span>
                  {item.attachments && item.attachments.length > 0 ? (
                    <Badge
                      variant="outline"
                      className="shrink-0 font-normal tabular-nums"
                    >
                      {item.attachments.length}
                    </Badge>
                  ) : null}
                  <div className="flex shrink-0 items-center">
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      aria-label={`编辑排队消息 ${index + 1}`}
                      className="text-muted-foreground"
                      onClick={() => onEdit(item.messageId)}
                    >
                      <Pencil />
                    </Button>
                    {!item.interrupt ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        aria-label="立即发送此条"
                        className="text-muted-foreground"
                        onClick={() => onInterrupt(item.messageId)}
                      >
                        <Waypoints />
                      </Button>
                    ) : null}
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      aria-label="移除"
                      className="text-muted-foreground"
                      onClick={() => onRemove(item.messageId)}
                    >
                      <Trash2 />
                    </Button>
                  </div>
                </motion.div>
              ))}
            </AnimatePresence>
          </div>
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}
