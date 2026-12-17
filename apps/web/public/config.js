// Runtime configuration for static deployments (e.g. app.moonrend.com -> api.moonrend.com).
// Override this file at deploy/container startup without rebuilding the static bundle:
//   window.__ZAKURA_CONFIG__ = { apiBaseUrl: "https://api.moonrend.com" };
window.__ZAKURA_CONFIG__ = window.__ZAKURA_CONFIG__ || {};
