import * as React from "react";
import { BrowserRouter, Route, Routes } from "react-router";
import { Loader2 } from "lucide-react";
import { AuthProvider, useAuth } from "@/contexts/auth";
import { ConfirmProvider } from "@/contexts/confirm";
import { ThemeProvider } from "@/contexts/theme";
import { TooltipProvider } from "@/components/ui/tooltip";
import { Toaster } from "@/components/ui/sonner";
import { AdminLayout } from "@/layouts/admin-layout";
import { AuditPage } from "@/pages/audit/audit-page";
import { AuthShell } from "@/pages/auth/auth-shell";
import { LoginPage } from "@/pages/auth/login-page";
import { SetupPage } from "@/pages/auth/setup-page";
import { DevicesPage } from "@/pages/channels/devices-page";
import { ChannelsPage } from "@/pages/channels/channels-page";
import { DashboardPage } from "@/pages/dashboard/dashboard-page";
import { DeliveriesPage } from "@/pages/deliveries/deliveries-page";
import { DigestsPage } from "@/pages/digests/digests-page";
import { MessagesPage } from "@/pages/messages/messages-page";
import { NotFoundPage } from "@/pages/not-found-page";
import { RoutesPage } from "@/pages/routes/routes-page";
import { SettingsPage } from "@/pages/settings/settings-page";
import { TemplatesPage } from "@/pages/templates/templates-page";
import { TokensPage } from "@/pages/tokens/tokens-page";

function AppGate() {
  const auth = useAuth();
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");

  const runAuthAction = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "请求失败");
    } finally {
      setBusy(false);
    }
  };

  if (auth.loading) {
    return (
      <main
        aria-live="polite"
        className="flex min-h-screen items-center justify-center bg-background text-sm text-muted-foreground"
      >
        <Loader2 className="mr-2 size-4 animate-spin" />
        正在加载 NotifyRelay...
      </main>
    );
  }

  if (!auth.user) {
    return (
      <AuthShell>
        {auth.setupAvailable ? (
          <SetupPage
            busy={busy}
            error={error}
            requiresToken={auth.setupRequiresToken}
            onSubmit={(u, p, t) =>
              void runAuthAction(() => auth.setup(u, p, t))
            }
          />
        ) : (
          <LoginPage
            busy={busy}
            error={error}
            turnstileEnabled={auth.loginConfig.turnstile_enabled}
            turnstileSiteKey={auth.loginConfig.turnstile_site_key}
            onSubmit={(u, p, t) =>
              void runAuthAction(() => auth.login(u, p, t))
            }
          />
        )}
      </AuthShell>
    );
  }

  return (
    <BrowserRouter useTransitions={false}>
      <Routes>
        <Route element={<AdminLayout />}>
          <Route index element={<DashboardPage />} />
          <Route path="devices" element={<DevicesPage />} />
          <Route path="channels" element={<ChannelsPage />} />
          <Route path="templates" element={<TemplatesPage />} />
          <Route path="routes" element={<RoutesPage />} />
          <Route path="tokens" element={<TokensPage />} />
          <Route path="messages" element={<MessagesPage />} />
          <Route
            path="deliveries"
            element={<DeliveriesPage initialMode="all" />}
          />
          <Route
            path="dead-letters"
            element={<DeliveriesPage initialMode="dead" />}
          />
          <Route path="digests" element={<DigestsPage />} />
          <Route path="settings" element={<SettingsPage />} />
          <Route path="audit" element={<AuditPage />} />
          <Route path="*" element={<NotFoundPage />} />
        </Route>
      </Routes>
    </BrowserRouter>
  );
}

export function App() {
  return (
    <ThemeProvider>
      <TooltipProvider delayDuration={200}>
        <AuthProvider>
          <ConfirmProvider>
            <AppGate />
            <Toaster />
          </ConfirmProvider>
        </AuthProvider>
      </TooltipProvider>
    </ThemeProvider>
  );
}

export default App;
