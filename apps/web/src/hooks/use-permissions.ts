"use client";

import { useCallback, useEffect, useMemo, useSyncExternalStore } from "react";
import { api, getSession } from "@/lib/api";
import { useMeOptional, type MeInfo } from "@/components/me-context";
import {
  PERMISSION_DENIED_EVENT,
  PERMISSIONS_CHANGED_EVENT,
  hasPermission,
  isStale,
  isTeamAdminRole,
  parsePermissionSet,
  type PermissionKey,
  type PermissionSet,
} from "@/lib/permissions";

// Permissions arrive with /api/me (the dashboard's MeProvider). This store
// only holds a newer answer from /api/me/permissions, fetched after a
// permission change, a refusal, or a focus once the /api/me copy is stale.
type Store = {
  session: string | null;
  set: PermissionSet | null;
  /** When the freshest answer we have (from /api/me or a refresh) arrived. */
  fetchedAt: number | null;
  pending: Promise<void> | null;
};

const store: Store = { session: null, set: null, fetchedAt: null, pending: null };
const listeners = new Set<() => void>();
let snapshot: PermissionSet | null = null;

function emit() {
  snapshot = store.set;
  for (const listener of listeners) listener();
}

function syncSession() {
  const session = getSession();
  if (session !== store.session) {
    store.session = session;
    store.set = null;
    store.fetchedAt = null;
    store.pending = null;
    emit();
  }
}

/** /api/me was read: its copy counts as fresh from now. */
function noteMePayload() {
  syncSession();
  if (store.fetchedAt === null) store.fetchedAt = Date.now();
}

function refetch(force: boolean): Promise<void> {
  syncSession();
  if (!store.session) return Promise.resolve();
  if (store.pending) return store.pending;
  if (!force && !isStale(store.fetchedAt, Date.now())) return Promise.resolve();
  const session = store.session;
  const job = api<unknown>("/api/me/permissions", { cacheTtlMs: false })
    .then((raw) => {
      if (store.session !== session) return;
      const set = parsePermissionSet(raw);
      if (set) store.set = set;
      store.fetchedAt = Date.now();
    })
    .catch(() => undefined)
    .finally(() => {
      if (store.pending === job) store.pending = null;
      emit();
    });
  store.pending = job;
  return job;
}

/** Call after changing anyone's permissions: every hook re-reads the server. */
export function refreshPermissions() {
  if (typeof window !== "undefined") window.dispatchEvent(new Event(PERMISSIONS_CHANGED_EVENT));
  return refetch(true);
}

let wired = false;
function wireGlobalEvents() {
  if (wired || typeof window === "undefined") return;
  wired = true;
  window.addEventListener("focus", () => void refetch(false));
  window.addEventListener("zakura_session_changed", () => syncSession());
  // The server refused something: what we hold is out of date.
  window.addEventListener(PERMISSION_DENIED_EVENT, () => void refetch(true));
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

const getSnapshot = () => snapshot;
const getServerSnapshot = () => null;

export function usePermissions(viewerInfo?: Pick<MeInfo, "role" | "permissions" | "isPlatformAdmin"> | null) {
  const me = useMeOptional() ?? viewerInfo;
  const refreshed = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
  const fromMe = useMemo(
    () => (me?.permissions ? parsePermissionSet({ role: me.role, permissions: me.permissions }) : null),
    [me?.permissions, me?.role],
  );

  useEffect(() => {
    wireGlobalEvents();
    noteMePayload();
  }, []);

  const set = refreshed ?? fromMe;
  const viewer = { role: me?.role, isPlatformAdmin: me?.isPlatformAdmin };
  const role = set?.role ?? me?.role ?? "member";
  const can = useCallback(
    (key: PermissionKey) => hasPermission(set, key, viewer),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [set, me?.role, me?.isPlatformAdmin],
  );

  return {
    /** Always true: permissions come with /api/me, and role defaults cover an older server. */
    ready: true,
    role,
    /** Owners and admins: member and permission management, login and security policy. */
    isTeamAdmin: isTeamAdminRole(role),
    can,
    refresh: refreshPermissions,
  };
}
