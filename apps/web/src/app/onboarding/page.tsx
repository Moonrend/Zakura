"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";
import {
  OnboardingHeader,
  type OnboardingStepId,
  type OnboardingStepperItem,
} from "@/components/onboarding/onboarding-stepper";
import {
  StepAiProvider,
  type OnboardingUpstream,
  type ProviderProtocolOption,
} from "@/components/onboarding/step-ai-provider";
import {
  StepCreateAgent,
  type AssistantAgentDraft,
} from "@/components/onboarding/step-create-agent";
import {
  StepComputerSetup,
  type ComputerSetupSummary,
} from "@/components/onboarding/step-computer-setup";
import { StepMcpSetup } from "@/components/onboarding/step-mcp-setup";
import { Button } from "@/components/ui/button";
import { fetchAgent } from "@/lib/agents";
import { api, invalidateApiCache, setSession } from "@/lib/api";
import { getCloudConfig, saveCloudConfig } from "@/lib/cloud-agent";
import {
  defaultChatHref,
  readDefaultChatMode,
  writeDefaultChatMode,
  type DefaultChatMode,
} from "@/lib/default-chat-mode";
import { isSaaSEdition } from "@/lib/saas-policy";
import { fetchSpaceProviders, saveSpaceProviders } from "@/lib/spaces";
import { cn } from "@/lib/utils";

const START_PROMPT = "请简要介绍你能为我做什么，以及现在已经具备哪些能力。";
const LEGACY_BOOTSTRAP_DESC = "引导自动创建的默认 Agent";
const DEFAULT_ASSISTANT_DESC = "日常智能助手，协助对话、检索与调用工具";

type OnboardingSteps = {
  aiProviderConfigured?: boolean;
  aiSkipped?: boolean;
  mcpConnected?: boolean;
  mcpVisited?: boolean;
  computerConfigured?: boolean;
  computerVisited?: boolean;
  connectReady?: boolean;
  agentCreated?: boolean;
  agentTried?: boolean;
  profileNamed?: boolean;
  defaultChatMode?: DefaultChatMode;
};

type BootstrapAgent = {
  id: string;
  name: string;
  slug: string;
  enableComputer: boolean;
  enableMemory: boolean;
};

type BootstrapSpace = {
  id: string;
  name: string;
  slug: string;
  mcpUrl: string;
};

type BootstrapResult = {
  edition?: "oss" | "saas" | string;
  agent: BootstrapAgent;
  spaces: BootstrapSpace[];
  steps?: OnboardingSteps;
  completed: boolean;
};

type ModelRouteRow = {
  model?: string;
  displayName?: string;
  upstream?: OnboardingUpstream | null;
};

const STEP_ORDER: Record<OnboardingStepId, number> = {
  ai: 0,
  mcp: 1,
  computer: 2,
  agent: 3,
};

export default function TenantOnboardingPage() {
  const router = useRouter();
  const bootstrapOnce = useRef(false);

  const [agent, setAgent] = useState<BootstrapAgent | null>(null);
  const [space, setSpace] = useState<BootstrapSpace | null>(null);
  const [protocols, setProtocols] = useState<ProviderProtocolOption[]>([]);
  const [upstreams, setUpstreams] = useState<OnboardingUpstream[]>([]);
  const [configuredUpstream, setConfiguredUpstream] =
    useState<OnboardingUpstream | null>(null);
  const [defaultModelLabel, setDefaultModelLabel] = useState<string | null>(
    null,
  );
  const [hasChatModel, setHasChatModel] = useState(false);
  const [isSaaS, setIsSaaS] = useState(false);
  const [aiSkipped, setAiSkipped] = useState(false);
  const [mcpVisited, setMcpVisited] = useState(false);
  const [mcpNames, setMcpNames] = useState<string[]>([]);
  const [computerVisited, setComputerVisited] = useState(false);
  const [computerSummary, setComputerSummary] =
    useState<ComputerSetupSummary>({ configured: false, label: null });

  const [draft, setDraft] = useState<AssistantAgentDraft>({
    name: "Zakura",
    description: DEFAULT_ASSISTANT_DESC,
    systemPrompt: "",
    enableMemory: true,
    avatarColor: null,
    avatarShape: null,
    model: "",
    modelRouteId: null,
    userNickname: "",
    defaultChatMode: "agent",
  });

  const [step, setStep] = useState<OnboardingStepId>("ai");
  const [stepDirection, setStepDirection] = useState<"forward" | "back">(
    "forward",
  );
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [completionSaved, setCompletionSaved] = useState(false);

  const updateDraft = useCallback((patch: Partial<AssistantAgentDraft>) => {
    setDraft((prev) => ({ ...prev, ...patch }));
  }, []);

  const handleUpstreamChange = useCallback((saved: OnboardingUpstream) => {
    setConfiguredUpstream(saved);
    setUpstreams((prev) => {
      const idx = prev.findIndex((u) => u.id === saved.id);
      if (idx === -1) return [...prev, saved];
      const next = [...prev];
      next[idx] = saved;
      return next;
    });
  }, []);

  const runBootstrap = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [boot, platformRes, upstreamRes, routesRes, instancesRes] =
        await Promise.all([
          api<BootstrapResult>("/api/tenant/onboarding/bootstrap", {
            method: "POST",
          }),
          api<{ edition?: string; multiTenant?: boolean }>("/api/platform").catch(
            () => ({ edition: undefined, multiTenant: undefined }),
          ),
          api<{
            upstreams: OnboardingUpstream[];
            protocols?: ProviderProtocolOption[];
          }>("/api/model-upstreams").catch(() => ({
            upstreams: [] as OnboardingUpstream[],
            protocols: [] as ProviderProtocolOption[],
          })),
          api<{ routes: ModelRouteRow[] }>(
            "/api/model-routes?capability=chat",
          ).catch(() => ({
            routes: [] as ModelRouteRow[],
          })),
          api<Array<{ id: string; name: string }>>("/api/instances").catch(
            () => [] as Array<{ id: string; name: string }>,
          ),
        ]);

      if (boot.completed) {
        router.replace(defaultChatHref(boot.steps));
        return;
      }

      const detectedSaaS = isSaaSEdition({
        edition: boot.edition ?? platformRes.edition,
        multiTenant: platformRes.multiTenant,
      });
      setIsSaaS(detectedSaaS);

      const primarySpace = boot.spaces?.[0] ?? null;
      setAgent(boot.agent);
      setSpace(primarySpace);
      setProtocols(upstreamRes.protocols ?? []);
      setUpstreams(upstreamRes.upstreams ?? []);
      setMcpNames(instancesRes.map((r) => r.name));

      const chatRoute = routesRes.routes[0];
      const routeReady = Boolean(chatRoute);
      setHasChatModel(routeReady);
      setConfiguredUpstream(
        chatRoute?.upstream ?? upstreamRes.upstreams[0] ?? null,
      );
      setDefaultModelLabel(
        chatRoute?.displayName || chatRoute?.model || null,
      );

      // Hydrate existing agent details, cloud config & computer state if present
      const [agentDetail, cloudRes, spaceCompRes, attachedCompRes] =
        await Promise.all([
          fetchAgent(boot.agent.id).catch(() => null),
          getCloudConfig(boot.agent.id).catch(() => null),
          primarySpace
            ? api<{ space?: { runtimeNodeId?: string | null } }>(
                `/api/spaces/${encodeURIComponent(primarySpace.id)}/computer`,
                { cacheTtlMs: false },
              ).catch(() => null)
            : Promise.resolve(null),
          primarySpace
            ? api<
                Array<{ id: string; name: string; role?: string; provider?: string }>
              >(`/api/spaces/${encodeURIComponent(primarySpace.id)}/computers`, {
                cacheTtlMs: false,
              }).catch(() => [])
            : Promise.resolve([]),
        ]);

      const attachedOnly = attachedCompRes.filter(
        (c) => c.role !== "server" && c.provider !== "server",
      );
      const hasBoundWorkspace = Boolean(spaceCompRes?.space?.runtimeNodeId);
      const initialComputerReady =
        hasBoundWorkspace ||
        attachedOnly.length > 0 ||
        Boolean(boot.agent.enableComputer && hasBoundWorkspace);
      setComputerSummary({
        configured: initialComputerReady,
        label: hasBoundWorkspace
          ? "隔离工作区已就绪"
          : attachedOnly.length > 0
            ? attachedOnly[0]?.name ?? "已配置"
            : null,
      });

      const rawDesc = agentDetail?.description?.trim() ?? "";
      const cleanDesc =
        !rawDesc || rawDesc === LEGACY_BOOTSTRAP_DESC
          ? DEFAULT_ASSISTANT_DESC
          : rawDesc;

      const savedSteps = boot.steps ?? {};
      const preferredMode = readDefaultChatMode(savedSteps);

      setDraft({
        name: agentDetail?.name || boot.agent.name || "Zakura",
        description: cleanDesc,
        systemPrompt: cloudRes?.cloud.systemPrompt ?? "",
        // 记忆默认开启
        enableMemory: agentDetail ? Boolean(agentDetail.enableMemory ?? true) : true,
        avatarColor:
          agentDetail?.avatarColor ||
          (typeof agentDetail?.config?.avatarColor === "string"
            ? agentDetail.config.avatarColor
            : null),
        avatarShape:
          agentDetail?.avatarShape ||
          (typeof agentDetail?.config?.avatarShape === "string"
            ? agentDetail.config.avatarShape
            : null),
        model: cloudRes?.cloud.model ?? "",
        modelRouteId: cloudRes?.cloud.modelRouteId ?? null,
        userNickname: "",
        defaultChatMode: preferredMode,
      });

      const skippedAi = Boolean(savedSteps.aiSkipped && !routeReady);
      const visitedMcp = Boolean(
        savedSteps.mcpVisited || savedSteps.mcpConnected,
      );
      const visitedComputer = Boolean(
        savedSteps.computerVisited ||
          savedSteps.computerConfigured ||
          initialComputerReady,
      );
      setAiSkipped(skippedAi);
      setMcpVisited(visitedMcp);
      setComputerVisited(visitedComputer);

      if (visitedComputer && visitedMcp) {
        setStep("agent");
      } else if (visitedMcp) {
        setStep("computer");
      } else if (savedSteps.aiProviderConfigured || skippedAi) {
        setStep("mcp");
      } else {
        setStep("ai");
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      if (
        message.toLowerCase().includes("unauthorized") ||
        message.includes("401")
      ) {
        setSession(null);
        router.replace("/login");
        return;
      }
      setError(message);
    } finally {
      setLoading(false);
    }
  }, [router]);

  useEffect(() => {
    if (bootstrapOnce.current) return;
    bootstrapOnce.current = true;
    void runBootstrap();
  }, [runBootstrap]);

  useEffect(() => {
    router.prefetch("/chat");
  }, [router]);

  const moveTo = useCallback(
    (next: OnboardingStepId) => {
      setStep((current) => {
        if (current === next) return current;
        setStepDirection(
          STEP_ORDER[next] >= STEP_ORDER[current] ? "forward" : "back",
        );
        return next;
      });
    },
    [],
  );

  const markProgress = useCallback(async (stepsPatch: OnboardingSteps) => {
    try {
      await api("/api/tenant/onboarding", {
        method: "PATCH",
        json: { steps: stepsPatch },
      });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }, []);

  const handleDraftChange = useCallback(
    (patch: Partial<AssistantAgentDraft>) => {
      updateDraft(patch);
      if (patch.defaultChatMode) {
        writeDefaultChatMode(patch.defaultChatMode, {
          spaceId: space?.id,
          agentId: agent?.id,
        });
        void markProgress({ defaultChatMode: patch.defaultChatMode });
      }
    },
    [agent?.id, markProgress, space?.id, updateDraft],
  );

  const finishOnboarding = useCallback(
    async (stepsPatch: OnboardingSteps, destination: string) => {
      setBusy(true);
      try {
        if (!completionSaved) {
          await api("/api/tenant/onboarding", {
            method: "PATCH",
            json: { steps: stepsPatch, complete: true },
          });
          setCompletionSaved(true);
        }
        sessionStorage.setItem("zakura_skip_onboarding", "1");
        router.push(destination);
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        setBusy(false);
      }
    },
    [completionSaved, router],
  );

  const handleCreateAssistant = useCallback(async () => {
    if (!agent) return;
    const trimmedName = draft.name.trim();
    if (!trimmedName) {
      toast.error("请填写助手名称");
      return;
    }

    setBusy(true);
    try {
      await api(`/api/agents/${encodeURIComponent(agent.id)}`, {
        method: "PATCH",
        json: {
          name: trimmedName,
          description: draft.description.trim(),
          enableMemory: draft.enableMemory,
          avatarColor: draft.avatarColor || null,
          avatarShape:
            draft.avatarShape && draft.avatarShape !== "blob"
              ? draft.avatarShape
              : null,
        },
      });
      invalidateApiCache(`/api/agents/${agent.id}`);
      invalidateApiCache("/api/agents");

      await saveCloudConfig(agent.id, {
        systemPrompt: draft.systemPrompt,
        model: draft.model || null,
        modelRouteId: draft.model ? draft.modelRouteId : null,
      });

      writeDefaultChatMode(draft.defaultChatMode, {
        spaceId: space?.id,
        agentId: agent.id,
      });

      const nickname = draft.userNickname.trim();
      const shouldSendGreeting =
        draft.defaultChatMode === "agent" && hasChatModel && Boolean(nickname);
      const destination = defaultChatHref(
        { defaultChatMode: draft.defaultChatMode },
        {
          mode: draft.defaultChatMode,
          spaceId: space?.id,
          agentId: agent.id,
          prompt: shouldSendGreeting
            ? `你好，我叫${nickname}，${START_PROMPT}`
            : null,
        },
      );

      await finishOnboarding(
        {
          aiProviderConfigured: hasChatModel,
          aiSkipped: !hasChatModel,
          mcpConnected: mcpNames.length > 0,
          computerConfigured: computerSummary.configured,
          agentCreated: true,
          defaultChatMode: draft.defaultChatMode,
          ...(nickname ? { profileNamed: true } : {}),
          ...(shouldSendGreeting ? { agentTried: true } : {}),
        },
        destination,
      );
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }, [
    agent,
    computerSummary.configured,
    draft,
    finishOnboarding,
    hasChatModel,
    mcpNames.length,
    space?.id,
  ]);

  const providerLabel =
    configuredUpstream?.meta?.name ?? configuredUpstream?.name ?? null;

  const stepperItems = useMemo<OnboardingStepperItem[]>(() => {
    const aiDetail = hasChatModel
      ? (providerLabel ?? "已连接")
      : aiSkipped
        ? "稍后"
        : null;

    const mcpDetail = mcpNames.length > 0 ? `${mcpNames.length} 项` : null;
    const computerDetail = computerSummary.configured
      ? "已就绪"
      : computerVisited && step === "agent"
        ? "稍后"
        : null;

    return [
      {
        id: "ai",
        label: "接入 AI",
        state:
          step === "ai"
            ? "active"
            : hasChatModel
              ? "done"
              : aiSkipped
                ? "skipped"
                : "pending",
        detail: aiDetail,
        canNavigate: true,
      },
      {
        id: "mcp",
        label: "MCP 工具",
        state:
          step === "mcp"
            ? "active"
            : mcpNames.length > 0
              ? "done"
              : step === "computer" || step === "agent" || mcpVisited
                ? "skipped"
                : "pending",
        detail: mcpDetail,
        canNavigate: hasChatModel || aiSkipped || step !== "ai",
      },
      {
        id: "computer",
        label: "电脑环境",
        state:
          step === "computer"
            ? "active"
            : computerSummary.configured
              ? "done"
              : step === "agent" || computerVisited
                ? "skipped"
                : "pending",
        detail: computerDetail,
        canNavigate:
          mcpVisited ||
          step === "mcp" ||
          step === "computer" ||
          step === "agent",
      },
      {
        id: "agent",
        label: "创建助手",
        state: step === "agent" ? "active" : "pending",
        detail: null,
        canNavigate:
          computerVisited || step === "computer" || step === "agent",
      },
    ];
  }, [
    aiSkipped,
    computerSummary.configured,
    computerVisited,
    hasChatModel,
    mcpNames.length,
    mcpVisited,
    providerLabel,
    step,
  ]);

  return (
    <div className="min-h-svh bg-background">
      <OnboardingHeader
        steps={!loading && !error && agent ? stepperItems : undefined}
        busy={busy}
        onSelectStep={moveTo}
        onSkipAll={
          !loading && !error && agent
            ? () => {
                writeDefaultChatMode(draft.defaultChatMode, {
                  spaceId: space?.id,
                  agentId: agent.id,
                });
                void finishOnboarding(
                  { defaultChatMode: draft.defaultChatMode },
                  defaultChatHref(
                    { defaultChatMode: draft.defaultChatMode },
                    {
                      mode: draft.defaultChatMode,
                      spaceId: space?.id,
                      agentId: agent.id,
                    },
                  ),
                );
              }
            : undefined
        }
      />

      <main className="px-5 pb-10 pt-6 sm:px-8 sm:pt-8">
        {loading ? (
          <div
            className="mx-auto flex min-h-[55svh] items-center justify-center gap-2 text-sm text-muted-foreground"
            role="status"
          >
            <Loader2 className="size-4 animate-spin" />
            正在初始化空间与助手环境…
          </div>
        ) : error || !agent ? (
          <div className="mx-auto flex min-h-[55svh] max-w-sm flex-col items-center justify-center space-y-4 text-center">
            <div>
              <p className="text-sm font-medium">环境准备失败</p>
              <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                {error ?? "未能获取空间与助手信息"}
              </p>
            </div>
            <Button
              variant="outline"
              onClick={() => {
                bootstrapOnce.current = false;
                void runBootstrap();
              }}
            >
              重试
            </Button>
          </div>
        ) : (
          <div
            key={step}
            className={cn(
              "onboarding-step-enter",
              stepDirection === "back"
                ? "onboarding-step-enter-back"
                : "onboarding-step-enter-forward",
            )}
          >
            {step === "ai" ? (
              <StepAiProvider
                protocols={protocols}
                upstreams={upstreams}
                alreadyConfigured={hasChatModel}
                initialUpstream={configuredUpstream}
                initialModelLabel={defaultModelLabel}
                isSaaS={isSaaS}
                busy={busy}
                onUpstreamChange={handleUpstreamChange}
                onConfigured={({ upstream, modelLabel }) => {
                  if (upstream) handleUpstreamChange(upstream);
                  if (modelLabel) setDefaultModelLabel(modelLabel);
                  setHasChatModel(true);
                  setAiSkipped(false);
                  void markProgress({
                    aiProviderConfigured: true,
                    aiSkipped: false,
                  });
                  moveTo("mcp");
                }}
                onSkipProvider={() => {
                  setAiSkipped(true);
                  void markProgress({ aiSkipped: true });
                  moveTo("mcp");
                }}
              />
            ) : step === "mcp" ? (
              <StepMcpSetup
                space={space}
                highlightGateway={aiSkipped && !hasChatModel}
                isSaaS={isSaaS}
                busy={busy}
                onBack={() => moveTo("ai")}
                onSummaryChange={setMcpNames}
                onGatewayConfigured={() => {
                  void markProgress({ connectReady: true });
                }}
                onInstalled={async (instanceIds) => {
                  if (space) {
                    const options = await fetchSpaceProviders(space.id);
                    const selected = options.mcp.instances
                      .filter((instance) => instance.bound)
                      .map((instance) => instance.id);
                    await saveSpaceProviders(space.id, {
                      mcp: {
                        mode: "selected",
                        instanceIds: [...new Set([...selected, ...instanceIds])],
                      },
                    });
                  }
                  await markProgress({ mcpConnected: true });
                }}
                onContinue={() => {
                  setMcpVisited(true);
                  void markProgress({ mcpVisited: true });
                  moveTo("computer");
                }}
              />
            ) : step === "computer" ? (
              <StepComputerSetup
                space={space}
                isSaaS={isSaaS}
                busy={busy}
                onBack={() => moveTo("mcp")}
                onSummaryChange={setComputerSummary}
                onConfigured={() => {
                  setComputerVisited(true);
                  void markProgress({
                    computerConfigured: true,
                    computerVisited: true,
                  });
                }}
                onContinue={() => {
                  setComputerVisited(true);
                  void markProgress({
                    computerVisited: true,
                    ...(computerSummary.configured
                      ? { computerConfigured: true }
                      : {}),
                  });
                  moveTo("agent");
                }}
              />
            ) : (
              <StepCreateAgent
                draft={draft}
                spaceName={space?.name}
                hasChatModel={hasChatModel}
                providerLabel={providerLabel}
                defaultModelLabel={defaultModelLabel}
                mcpNames={mcpNames}
                computerSummary={computerSummary.label}
                busy={busy}
                onDraftChange={handleDraftChange}
                onBack={() => moveTo("computer")}
                onConfigureAi={() => moveTo("ai")}
                onConfigureComputer={() => moveTo("computer")}
                onSubmit={handleCreateAssistant}
              />
            )}
          </div>
        )}
      </main>
    </div>
  );
}
