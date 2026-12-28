import type { ReactNode } from "react";

export function SpaceSettingsSection({ title, description, action, children }: {
  title?: string;
  description?: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="min-w-0 space-y-3 border-t pt-4 first:border-0 first:pt-0">
      {(title || action) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          {title && <h2 className="text-lg font-normal">{title}</h2>}
          {action}
        </div>
      )}
      {description && <p className="text-sm text-muted-foreground">{description}</p>}
      {children}
    </section>
  );
}
