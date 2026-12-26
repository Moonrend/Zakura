import { api } from "@/lib/api";
import {
  parseSpaceToolApprovalConfig,
  type SpaceToolApprovalConfig,
} from "@zakura/shared";

export async function fetchSpaceApprovals(
  id: string,
): Promise<SpaceToolApprovalConfig> {
  const raw = await api<unknown>(
    `/api/spaces/${encodeURIComponent(id)}/approvals`,
    { cacheTtlMs: false },
  );
  return parseSpaceToolApprovalConfig(raw);
}

export async function saveSpaceApprovals(
  id: string,
  patch: Partial<SpaceToolApprovalConfig>,
): Promise<SpaceToolApprovalConfig> {
  const raw = await api<unknown>(
    `/api/spaces/${encodeURIComponent(id)}/approvals`,
    { method: "PUT", json: patch },
  );
  return parseSpaceToolApprovalConfig(raw);
}

export type SpaceItem = {
  id: string;
  tenantId: string;
  name: string;
  slug: string;
  description: string;
  workspaceImage: string | null;
  runtimeNodeId: string | null;
  workspaceKind: string;
  workspaceStatus: string;
  workspaceRevision: string | null;
  workspaceHostPath: string;
  isDefault: boolean;
  agentCount: number;
  mcpUrl?: string;
  createdAt: string;
  updatedAt: string;
};

export type SpaceWebStatus = {
  enabled: boolean;
  searchConfigured: boolean;
  fetchConfigured: boolean;
  defaultEngine: string | null;
  defaultBackend: string | null;
};

export type SpaceProviderOptions = {
  web?: SpaceWebStatus;
  webSearch?: {
    status?: string;
    tenantDefaultEngine?: string | null;
    tenantDefaultEngineName?: string | null;
    space?: { enabled?: boolean };
  };
  webFetch?: {
    status?: string;
    tenantDefaultBackend?: string | null;
    tenantDefaultBackendName?: string | null;
    space?: { enabled?: boolean };
  };
  memory?: {
    enabled?: boolean;
    configured?: boolean;
    defaultProviderName?: string | null;
  };
  mcp: {
    mode: "all" | "selected";
    exposeWorkspaceFs?: boolean;
    instances: Array<{
      id: string;
      name: string;
      slug: string;
      providerId: string;
      status: string;
      bound: boolean;
    }>;
  };
};

export type SpaceKey = {
  id: string;
  name: string;
  agentId: string | null;
  spaceId: string | null;
  keyPrefix: string;
  scopes: string[];
  expiresAt: string | null;
  lastUsedAt: string | null;
  createdAt: string;
  rawKey: string;
};

export async function fetchSpaces(): Promise<SpaceItem[]> {
  return api<SpaceItem[]>("/api/spaces", { timeoutMs: 12000 });
}

export async function fetchSpace(id: string): Promise<SpaceItem> {
  return api<SpaceItem>(`/api/spaces/${encodeURIComponent(id)}`);
}

export async function createSpace(input: {
  name: string;
  description?: string;
  workspaceImage?: string | null;
}): Promise<SpaceItem> {
  return api<SpaceItem>("/api/spaces", { method: "POST", json: input });
}

export async function updateSpace(
  id: string,
  patch: { name?: string; description?: string; workspaceImage?: string | null },
): Promise<SpaceItem> {
  return api<SpaceItem>(`/api/spaces/${encodeURIComponent(id)}`, {
    method: "PATCH",
    json: patch,
  });
}

export async function deleteSpace(id: string): Promise<void> {
  await api(`/api/spaces/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export async function fetchSpaceProviders(id: string): Promise<SpaceProviderOptions> {
  return api<SpaceProviderOptions>(
    `/api/spaces/${encodeURIComponent(id)}/providers`,
    { cacheTtlMs: false },
  );
}

export async function saveSpaceProviders(
  id: string,
  body: {
    web?: { enabled: boolean };
    memory?: { enabled: boolean };
    mcp?: {
      mode?: "all" | "selected";
      instanceIds?: string[];
      exposeWorkspaceFs?: boolean;
    };
  },
): Promise<SpaceProviderOptions> {
  return api<SpaceProviderOptions>(
    `/api/spaces/${encodeURIComponent(id)}/providers`,
    {
      method: "PUT",
      json: body,
    },
  );
}

export async function createSpaceKey(id: string, name: string): Promise<SpaceKey> {
  return api<SpaceKey>(`/api/spaces/${encodeURIComponent(id)}/keys`, {
    method: "POST",
    json: { name },
  });
}
