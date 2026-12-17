// Runtime configuration for static deployments (e.g. app.moonrend.com -> zakura-api.moonrend.com).
// Override this file at deploy/container startup without rebuilding the static bundle:
//   window.__ZAKURA_CONFIG__ = { apiBaseUrl: "https://zakura-api.moonrend.com" };
window.__ZAKURA_CONFIG__ =
  window.__ZAKURA_CONFIG__ ||
  (typeof location !== "undefined" && location.hostname === "app.moonrend.com"
    ? { apiBaseUrl: "https://zakura-api.moonrend.com" }
    : {});
