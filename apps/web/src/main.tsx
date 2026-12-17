import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import RootLayout from "./app/layout";
import { SpaRouteOutlet } from "./spa/app-router";
import { NavigationProvider } from "./spa/navigation";

const container = document.getElementById("root");
if (!container) {
  throw new Error("Missing #root mount element");
}

createRoot(container).render(
  <StrictMode>
    <NavigationProvider>
      <RootLayout>
        <SpaRouteOutlet />
      </RootLayout>
    </NavigationProvider>
  </StrictMode>,
);
