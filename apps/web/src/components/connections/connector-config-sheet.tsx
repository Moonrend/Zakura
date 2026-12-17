import type { ConnectorOauthField } from "@/components/connections/connector-oauth-form";

export type ConnectorView = {
  id: string;
  ref: string;
  name: string;
  description?: string | null;
  status: string;
  ready: boolean;
  enabled: boolean;
  lockedByPlatform?: boolean;
  auth: {
    kind: "none" | "oauth2" | "oauth2_dynamic" | "token" | "custom";
    profile: string;
    profileLabel?: string;
    fields: ConnectorOauthField[];
    settings: ConnectorOauthField[];
    docsUrl?: string;
  };
  profile: {
    key: string;
    label: string;
    shared: boolean;
    connectorRefs: string[];
    configuredFields: string[];
    enabled: boolean;
  };
  configuredFields: string[];
  configuredSettings?: string[];
  authorized?: boolean;
  installations?: Array<{
    id: string;
    spaceId: string;
    connectorRef: string;
    enabled: boolean;
    updatedAt: string;
  }>;
  docsUrl?: string;
  package: {
    slug: string;
    name: string;
    icon?: string | null;
    accent?: string | null;
    homepage?: string | null;
  };
  capabilities: Array<{
    id: string;
    kind: string;
    ref: string;
    name: string;
    description?: string | null;
    config: Record<string, unknown>;
    installed?: boolean;
  }>;
};
