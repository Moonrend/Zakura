import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import RootLayout from "./app/layout";
import { getApiBaseUrl } from "./lib/api";
import { SpaRouteOutlet } from "./spa/app-router";
import { NavigationProvider } from "./spa/navigation";

const container = document.getElementById("root");
if (!container) {
  throw new Error("Missing #root mount element");
}

// Do not render login forms or initialize sessions on an insecure page.
let ready = false;
try {
  ready = Boolean(getApiBaseUrl());
} catch {
  container.textContent = "连接配置不安全。请使用 HTTPS 打开页面，并检查 API 地址和证书配置。";
}
if (ready) {
  createRoot(container).render(
    <StrictMode>
      <NavigationProvider>
        <RootLayout>
          <SpaRouteOutlet />
        </RootLayout>
      </NavigationProvider>
    </StrictMode>,
  );
}
