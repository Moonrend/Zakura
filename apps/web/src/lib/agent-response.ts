type Row = Record<string, unknown>;

function isRow(value: unknown): value is Row {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function discardLastError(value: unknown) {
  if (!isRow(value)) return;
  delete value.lastError;
  delete value.last_error;
}

function cleanAgent(agent: unknown) {
  if (!isRow(agent)) return;
  discardLastError(agent);
  if (isRow(agent.config)) {
    discardLastError(agent.config);
    discardLastError(agent.config.cloud);
  }
}

// Only normalize freshly decoded Agent responses, before the GET cache sees
// them. A nested task, tool, provider or session may have its own diagnostics.
export function discardLegacyAgentErrors(path: string, data: unknown) {
  const route = path.split(/[?#]/, 1)[0]!.replace(/\/$/, "");
  if (route === "/api/agents" && Array.isArray(data)) {
    data.forEach(cleanAgent);
  } else if (isRow(data)) {
    if (/^\/api\/agents(?:\/[^/]+(?:\/(?:start|stop|duplicate))?)?$/.test(route)) {
      cleanAgent(data);
    } else if (/^\/api\/agents\/[^/]+\/cloud\/config$/.test(route)) {
      discardLastError(data.cloud);
    } else if (/^\/api\/agents\/[^/]+\/progress$/.test(route)) {
      const { agent, progress } = data;
      if (isRow(progress)) {
        const legacy = isRow(agent) ? agent.lastError ?? agent.last_error : null;
        if (progress.phase !== "error" || progress.done === true) progress.error = null;
        else if (legacy && progress.error === legacy) progress.error = "工作区不可用";
      }
      cleanAgent(agent);
    } else if (route === "/api/zakurabot/bots" || route === "/api/zakurabot/agents") {
      if (Array.isArray(data.bots)) data.bots.forEach(cleanAgent);
      if (Array.isArray(data.agents)) data.agents.forEach(cleanAgent);
    } else if (/^\/api\/zakurabot\/agents\/[^/]+$/.test(route) || route === "/api/tenant/onboarding/bootstrap") {
      cleanAgent(data.agent);
    }
  }
}
