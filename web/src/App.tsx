import * as React from "react";
import { BrowserRouter, Route, Routes } from "react-router";
import { Loader2 } from "lucide-react";
import { AuthProvider, useAuth } from "@/contexts/auth";
import { ConfirmProvider } from "@/contexts/confirm";
import { ThemeProvider } from "@/contexts/theme";
import { TooltipProvider } from "@/components/ui/tooltip";
import { Toaster } from "@/components/ui/sonner";
import { AdminLayout } from "@/layouts/admin-layout";
import { AuthShell } from "@/pages/auth/auth-shell";
import { LoginPage } from "@/pages/auth/login-page";
import { SetupPage } from "@/pages/auth/setup-page";
import { NotFoundPage } from "@/pages/not-found-page";

const DashboardPage = React.lazy(() =>
  import("@/pages/dashboard/dashboard-page").then((m) => ({
    default: m.DashboardPage,
  })),
);
const ChannelsPage = React.lazy(() =>
  import("@/pages/channels/channels-page").then((m) => ({
    default: m.ChannelsPage,
  })),
);
const TemplatesPage = React.lazy(() =>
  import("@/pages/templates/templates-page").then((m) => ({
    default: m.TemplatesPage,
  })),
);
const RoutesPage = React.lazy(() =>
  import("@/pages/routes/routes-page").then((m) => ({
    default: m.RoutesPage,
  })),
);
const TokensPage = React.lazy(() =>
  import("@/pages/tokens/tokens-page").then((m) => ({
    default: m.TokensPage,
  })),
);
const MessagesPage = React.lazy(() =>
  import("@/pages/messages/messages-page").then((m) => ({
    default: m.MessagesPage,
  })),
);
const DeliveriesPage = React.lazy(() =>
  import("@/pages/deliveries/deliveries-page").then((m) => ({
    default: m.DeliveriesPage,
  })),
);
const DigestsPage = React.lazy(() =>
  import("@/pages/digests/digests-page").then((m) => ({
    default: m.DigestsPage,
  })),
);
const SettingsPage = React.lazy(() =>
  import("@/pages/settings/settings-page").then((m) => ({
    default: m.SettingsPage,
  })),
);
const AuditPage = React.lazy(() =>
  import("@/pages/audit/audit-page").then((m) => ({
    default: m.AuditPage,
  })),
);

function RouteFallback() {
  return (
    <div className="flex h-64 items-center justify-center text-xs text-muted-foreground">
      <Loader2 className="mr-2 size-4 animate-spin" />
      加载模块中...
    </div>
  );
}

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
            onSubmit={(u, p, t) => void runAuthAction(() => auth.setup(u, p, t))}
          />
        ) : (
          <LoginPage
            busy={busy}
            error={error}
            turnstileEnabled={auth.loginConfig.turnstile_enabled}
            turnstileSiteKey={auth.loginConfig.turnstile_site_key}
            onSubmit={(u, p, t) => void runAuthAction(() => auth.login(u, p, t))}
          />
        )}
      </AuthShell>
    );
  }

  return (
    <BrowserRouter>
      <React.Suspense fallback={<RouteFallback />}>
        <Routes>
          <Route element={<AdminLayout />}>
            <Route index element={<DashboardPage />} />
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
      </React.Suspense>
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
