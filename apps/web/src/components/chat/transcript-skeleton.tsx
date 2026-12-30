"use client";

import type { ReactNode } from "react";
import { AnimatePresence, motion } from "motion/react";
import { spring } from "@/lib/springs";
import { cn } from "@/lib/utils";

/** Cross-fades a loading cover in and out (the 300ms delay and minimum live in useRevealAfterDelay). */
export function FadeCover({ show, className, children }: { show: boolean; className?: string; children: ReactNode }) {
  return (
    <AnimatePresence initial={false}>
      {show ? (
        <motion.div
          key="cover"
          className={cn("absolute inset-0", className)}
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0, transition: spring.moderate.exit }}
          transition={spring.moderate}
        >
          {children}
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}

/**
 * Solid cover shaped like a conversation, shown over the previous transcript
 * when opening another conversation takes longer than the reveal delay.
 * Static: no fade or shimmer, it appears and leaves in one frame.
 */
export function TranscriptSkeleton({ className }: { className?: string }) {
  return (
    <div
      role="status"
      className={cn("absolute inset-0 z-[5] overflow-hidden bg-background", className)}
    >
      <span className="sr-only">正在打开对话</span>
      <div aria-hidden className="mx-auto flex w-full max-w-[45.5rem] flex-col gap-6 px-4 pt-6">
        <div className="ml-auto h-9 w-2/5 rounded-xl bg-hover" />
        <div className="flex flex-col gap-2.5">
          <div className="h-4 w-full rounded-[4px] bg-hover" />
          <div className="h-4 w-11/12 rounded-[4px] bg-hover" />
          <div className="h-4 w-3/5 rounded-[4px] bg-hover" />
        </div>
        <div className="ml-auto h-9 w-1/3 rounded-xl bg-hover" />
        <div className="flex flex-col gap-2.5">
          <div className="h-4 w-full rounded-[4px] bg-hover" />
          <div className="h-4 w-2/3 rounded-[4px] bg-hover" />
        </div>
      </div>
    </div>
  );
}

/** Sidebar session rows while another Agent's list loads past the reveal delay. */
export function SessionListSkeleton() {
  return (
    <div role="status" className="flex flex-col gap-1 p-2 pt-0">
      <span className="sr-only">正在加载对话列表</span>
      <div aria-hidden className="px-2 pb-0.5 pt-1">
        <div className="h-3 w-10 rounded-[4px] bg-hover" />
      </div>
      {["w-4/5", "w-3/5", "w-2/3", "w-1/2", "w-3/4"].map((width) => (
        <div key={width} aria-hidden className="flex h-8 items-center px-2">
          <div className={cn("h-3.5 rounded-[4px] bg-hover", width)} />
        </div>
      ))}
    </div>
  );
}
