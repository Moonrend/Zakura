"use client";

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
    <main className="relative flex min-h-svh flex-col bg-background px-4 py-16 sm:px-6">
      <div className="absolute right-4 top-4">
        <ThemeToggle />
      </div>
      <Card className="mx-auto my-auto w-full max-w-md wrap-anywhere leading-5 sm:[--card-spacing:--spacing(7)] [&_[data-slot=input]]:h-10 [&_[data-slot=button]]:min-h-10">
        <CardHeader className="gap-2">
          <CardTitle><h1 className="text-[28px] leading-9 font-normal sm:text-[34px] sm:leading-10">{title}</h1></CardTitle>
          {description && <CardDescription>{description}</CardDescription>}
        </CardHeader>
        <CardContent>
          {children}
          {footer}
        </CardContent>
      </Card>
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
