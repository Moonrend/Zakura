import { ThemeProvider } from "@/components/theme-provider";
import { TooltipProvider } from "@/components/ui/tooltip";
import { Toaster } from "@/components/ui/sonner";
import { ConfirmDialogProvider } from "@/components/ui/confirm-dialog";
import { ConnectorBrowserNotifications } from "@/components/connector-browser-notifications";
import { PwaRegister } from "@/components/pwa-register";
import { OtelProvider } from "@/components/otel-provider";
import { FluidProvider } from "@/lib/fluid-provider";
import "./globals.css";

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <ThemeProvider>
      <FluidProvider shape="rounded" size="default">
        <TooltipProvider>
          <ConfirmDialogProvider>
            <OtelProvider>
              {children}
              <Toaster position="top-center" closeButton />
              <PwaRegister />
              <ConnectorBrowserNotifications />
            </OtelProvider>
          </ConfirmDialogProvider>
        </TooltipProvider>
      </FluidProvider>
    </ThemeProvider>
  );
}
