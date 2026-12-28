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
        "grid-cols-1 overflow-y-auto p-4 wrap-anywhere sm:p-5",
        "[&_[data-slot=dialog-title]]:pr-7 [&_[data-slot=dialog-title]]:leading-6",
        className,
      )}
    />
  );
}
