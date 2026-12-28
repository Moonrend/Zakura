"use client";

import { DialogContent } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

/** Portals sit outside the settings page. Keep long names and every action in reach. */
export function SettingsDialogContent({
  className,
  ...props
}: React.ComponentProps<typeof DialogContent>) {
  return (
    <DialogContent
      {...props}
      className={cn(
        "grid-cols-1 overflow-y-auto rounded-[6px] p-4 wrap-anywhere shadow-none sm:p-5",
        "[&_[data-slot=dialog-title]]:pr-7 [&_[data-slot=dialog-title]]:leading-6",
        "[&_[data-slot=button]]:rounded-[6px] [&_[data-slot=input]]:rounded-[6px] [&_[data-slot=select-trigger]]:rounded-[6px]",
        className,
      )}
    />
  );
}
