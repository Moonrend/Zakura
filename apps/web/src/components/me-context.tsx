"use client";

import { createContext, useContext, useEffect } from "react";
import { setOtelIdentity } from "@/lib/otel";

export type MeInfo = {
  user?: { id: string; name?: string | null; email?: string; avatarRev?: number };
  tenant: {
    id?: string;
    name: string;
    onboardingCompleted?: boolean;
    onboardingSteps?: Record<string, unknown> | string;
  };
  isPlatformAdmin?: boolean;
  multiTenant?: boolean;
  role?: string;
  edition?: "oss" | "saas" | string;
  /** SaaS：是否授权使用本机 Local Runner；自托管恒为 true */
  canUseLocalRunner?: boolean;
  /** Team permissions from /api/me; read them through usePermissions(). */
  permissions?: Record<string, boolean>;
};

const MeContext = createContext<MeInfo | null>(null);

export function MeProvider({
  value,
  children,
}: {
  value: MeInfo;
  children: React.ReactNode;
}) {
  useEffect(() => {
    setOtelIdentity(value.user?.id, value.tenant?.id);
  }, [value.user?.id, value.tenant?.id]);
  return <MeContext.Provider value={value}>{children}</MeContext.Provider>;
}

export function useMe(): MeInfo {
  const me = useContext(MeContext);
  if (!me) throw new Error("useMe must be used within MeProvider");
  return me;
}

export function useMeOptional(): MeInfo | null {
  return useContext(MeContext);
}
