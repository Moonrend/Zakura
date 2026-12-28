"use client";

import type { ReactNode } from "react";
import { ThemeToggle } from "@/components/theme-toggle";
import { Label } from "@/components/ui/label";

export function AuthScreen({
  title,
  description,
  children,
  footer,
}: {
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <main className="relative flex min-h-svh flex-col bg-background px-4 py-16 [--radius:6px] sm:px-6">
      <div className="absolute right-4 top-4">
        <ThemeToggle />
      </div>
      <div className="mx-auto my-auto w-full max-w-sm wrap-anywhere text-sm leading-5 [&_[data-slot=input]]:h-10 [&_[data-slot=button]]:min-h-10">
        <header className="mb-6">
          <h1 className="text-[28px] leading-9 font-normal sm:text-[34px] sm:leading-10">{title}</h1>
          {description ? <p className="mt-2 text-muted-foreground">{description}</p> : null}
        </header>
        {children}
        {footer}
      </div>
    </main>
  );
}

export function AuthFooter({ children }: { children: ReactNode }) {
  return <p className="mt-6 text-center text-sm text-muted-foreground">{children}</p>;
}

export function AuthField({
  label,
  htmlFor,
  action,
  children,
}: {
  label: string;
  htmlFor?: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="space-y-2">
      <div className="flex items-center flex-wrap justify-between gap-2">
        <Label htmlFor={htmlFor}>{label}</Label>
        {action}
      </div>
      {children}
    </div>
  );
}
