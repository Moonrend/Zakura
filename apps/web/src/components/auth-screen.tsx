"use client";

import { useState, type ReactNode } from "react";
import { Eye, EyeOff } from "lucide-react";
import { BrandMark } from "@/components/brand-mark";
import { ThemeToggle } from "@/components/theme-toggle";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { isSafeInternalPath } from "@/lib/safe-url";

export const authLinkClass =
  "rounded-[2px] text-foreground underline decoration-foreground/25 underline-offset-[3px] hover:decoration-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring";

export const authQuietLinkClass =
  "inline-flex items-center gap-1 rounded-[2px] text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50";

/**
 * One column with one left edge: brand, title, context line, form, footer.
 * The column is pinned to the top, so steps of different heights never move
 * the title.
 */
export function AuthScreen({
  title,
  description,
  children,
  footer,
}: {
  title: string;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <main className="relative min-h-svh bg-background text-foreground">
      <div className="absolute top-3 right-3 sm:top-4 sm:right-4">
        <ThemeToggle />
      </div>
      <div className="mx-auto w-full max-w-[22.5rem] px-6 pt-16 pb-16 text-sm wrap-anywhere sm:px-0 sm:pt-[max(4rem,15vh)]">
        <BrandMark iconClassName="size-7" />
        <div className="mt-10 mb-7 grid gap-1.5">
          <h1 className="text-[22px] leading-[30px] font-medium text-balance">{title}</h1>
          {description ? (
            <div className="leading-[22px] text-pretty text-muted-foreground">{description}</div>
          ) : null}
        </div>
        {children}
        {footer}
      </div>
    </main>
  );
}

export function AuthFooter({ children }: { children: ReactNode }) {
  return <p className="mt-8 text-muted-foreground">{children}</p>;
}

export function AuthField({
  label,
  htmlFor,
  action,
  hint,
  children,
}: {
  label: string;
  htmlFor?: string;
  action?: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="grid gap-2">
      <div className="flex min-h-5 flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <Label htmlFor={htmlFor} className="text-[13px] leading-5">{label}</Label>
        {action ? <div className="text-[13px] leading-5">{action}</div> : null}
      </div>
      {children}
      {hint ? <p className="text-xs leading-4 text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

export function AuthDivider({ children = "或" }: { children?: ReactNode }) {
  return (
    <div aria-hidden="true" className="flex items-center gap-3 text-xs text-muted-foreground">
      <span className="h-px flex-1 bg-border" />
      {children}
      <span className="h-px flex-1 bg-border" />
    </div>
  );
}

/** Inline result of the last action. Sits under the action, so nothing above it moves. */
export function AuthMessage({ children, tone = "error" }: { children: ReactNode; tone?: "error" | "info" }) {
  return (
    <p role="alert" className={tone === "error" ? "text-destructive" : "text-foreground"}>
      {children}
    </p>
  );
}

/** The shape of a sign-in form while its options load. Shown only on a wait longer than 300ms. */
export function AuthPending({ label }: { label: string }) {
  return (
    <div role="status" className="wait-reveal grid gap-4">
      <span className="sr-only">{label}</span>
      <div className="grid gap-2">
        <div className="h-5 w-12 rounded-sm bg-hover" />
        <div className="h-9 rounded-md bg-hover" />
      </div>
      <div className="h-9 rounded-md bg-hover" />
    </div>
  );
}

/** A password field with a show/hide toggle inside its right edge. */
export function AuthPasswordInput({
  id,
  value,
  onChange,
  autoComplete,
  autoFocus,
  minLength,
  required = true,
  "aria-describedby": describedBy,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  autoComplete: string;
  autoFocus?: boolean;
  minLength?: number;
  required?: boolean;
  "aria-describedby"?: string;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <div className="relative">
      <Input
        id={id}
        className="pr-10"
        type={visible ? "text" : "password"}
        autoComplete={autoComplete}
        autoFocus={autoFocus}
        minLength={minLength}
        required={required}
        aria-describedby={describedBy}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <button
        type="button"
        className="absolute inset-y-0 right-0 grid w-9 place-items-center rounded-r-[4px] text-muted-foreground transition-colors duration-150 hover:text-foreground focus-visible:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
        onClick={() => setVisible((v) => !v)}
        aria-label={visible ? "隐藏密码" : "显示密码"}
        aria-pressed={visible}
      >
        {visible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
      </button>
    </div>
  );
}

// Sign-in that leaves the site (OAuth, SSO) loses the `next` query, so the
// login page keeps it for the tab and the callback pages take it back.
const LOGIN_NEXT_KEY = "zakura:login-next";

function safeNext(path: string | null | undefined): string | null {
  return path && path !== "/login" && isSafeInternalPath(path) ? path : null;
}

export function rememberLoginNext(path: string | null) {
  try {
    const next = safeNext(path);
    if (next) sessionStorage.setItem(LOGIN_NEXT_KEY, next);
    else sessionStorage.removeItem(LOGIN_NEXT_KEY);
  } catch {
    /* storage unavailable: the redirect falls back to the default page */
  }
}

export function peekLoginNext(): string | null {
  try {
    return safeNext(sessionStorage.getItem(LOGIN_NEXT_KEY));
  } catch {
    return null;
  }
}

export function takeLoginNext(): string | null {
  const next = peekLoginNext();
  rememberLoginNext(null);
  return next;
}

/** Where a second factor or a required enrollment continues: the login page. */
export function secondFactorHref(res: {
  mfaRequired?: boolean;
  mfaTicket?: string;
  methods?: string[];
  mfaEnrollmentRequired?: boolean;
  mfaEnrollmentTicket?: string;
}): string | null {
  if (res.mfaRequired && res.mfaTicket) {
    return `/login?mfa_ticket=${encodeURIComponent(res.mfaTicket)}&mfa_methods=${encodeURIComponent(res.methods?.join(",") ?? "")}`;
  }
  if (res.mfaEnrollmentRequired && res.mfaEnrollmentTicket) {
    return `/login?enroll_ticket=${encodeURIComponent(res.mfaEnrollmentTicket)}`;
  }
  return null;
}
