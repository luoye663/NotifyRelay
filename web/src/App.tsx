import { APIError } from "@/api/client";
import { useLocale, tr } from "@/i18n";
import * as React from "react";
import {
  createBrowserRouter,
  createRoutesFromElements,
  Route,
  RouterProvider,
} from "react-router";
import { Loader2 } from "lucide-react";
import { AuthProvider, useAuth } from "@/contexts/auth";
import { ConfirmProvider } from "@/contexts/confirm";
import { ThemeProvider } from "@/contexts/theme";
import { TooltipProvider } from "@/components/ui/tooltip";
import { Toaster } from "@/components/ui/sonner";
import { AdminLayout } from "@/layouts/admin-layout";
import { AuditPage } from "@/pages/audit/audit-page";
import { AccountPage } from "@/pages/auth/account-page";
import { AuthShell } from "@/pages/auth/auth-shell";
import { LoginPage } from "@/pages/auth/login-page";
import { SetupPage } from "@/pages/auth/setup-page";
import { DevicesPage } from "@/pages/channels/devices-page";
import { ChannelsPage } from "@/pages/channels/channels-page";
import { DashboardPage } from "@/pages/dashboard/dashboard-page";
import { DigestsPage } from "@/pages/digests/digests-page";
import { trackingViews } from "@/pages/messages/tracking-views";
import { NotFoundPage } from "@/pages/not-found-page";
import { RoutesPage } from "@/pages/routes/routes-page";
import { SettingsPage } from "@/pages/settings/settings-page";
import { TemplatesPage } from "@/pages/templates/templates-page";

function pageLoadFailure(cause: unknown): never {
  // 已打开的控制台可能仍引用旧版分块，交给路由错误页提示用户手动刷新。
  throw new Error(tr("common.pageResourcesFailedToLoadRefresh"), { cause });
}

const AgentsPage = React.lazy(async () => ({
  default: (await import("@/pages/agents/agents-page").catch(pageLoadFailure))
    .AgentsPage,
}));

const TokensPage = React.lazy(async () => ({
  default: (await import("@/pages/tokens/tokens-page").catch(pageLoadFailure))
    .TokensPage,
}));

const MessageTrackingPage = React.lazy(async () => ({
  default: (
    await import("@/pages/messages/message-tracking-page").catch(
      pageLoadFailure,
    )
  ).MessageTrackingPage,
}));

function AppGate() {
  useLocale();
  const auth = useAuth();
  const { siteTitle, loginConfig } = auth;
  const description = tr("auth.selfHostedNotificationRoutingAndDelivery");
  const metaDescription =
    loginConfig.site_description || `${siteTitle} ${description}`;
  const pageTitle = loginConfig.site_title || tr("common.pageTitle");
  React.useLayoutEffect(() => {
    const meta = document.querySelector<HTMLMetaElement>(
      'meta[name="description"]',
    );
    if (meta) meta.content = metaDescription;
  }, [metaDescription]);
  React.useLayoutEffect(() => {
    if (!auth.user) document.title = pageTitle;
  }, [auth.user, pageTitle]);
  const [busy, setBusy] = React.useState(false);
  const [failure, setError] = React.useState<Error | string>("");
  const error =
    failure instanceof APIError
      ? failure.localizedMessage()
      : failure instanceof Error
        ? failure.message
        : failure;

  const runAuthAction = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (reason) {
      setError(reason instanceof Error ? reason : tr("common.requestFailed"));
    } finally {
      setBusy(false);
    }
  };

  if (auth.loading) {
    return (
      <main
        aria-live="polite"
        className="flex min-h-screen items-center justify-center bg-background px-4 text-sm text-muted-foreground wrap-anywhere"
      >
        <Loader2 className="mr-2 size-4 shrink-0 animate-spin" />
        {tr("common.loadingSite", { title: siteTitle })}
      </main>
    );
  }

  if (!auth.user) {
    return (
      <AuthShell
        title={siteTitle}
        description={loginConfig.site_description || description}
      >
        {auth.setupAvailable ? (
          <SetupPage
            siteTitle={siteTitle}
            busy={busy}
            error={error}
            requiresToken={auth.setupRequiresToken}
            onSubmit={(u, p, t) =>
              void runAuthAction(() => auth.setup(u, p, t))
            }
          />
        ) : (
          <LoginPage
            siteTitle={siteTitle}
            busy={busy}
            error={error}
            turnstileEnabled={loginConfig.turnstile_enabled}
            turnstileSiteKey={loginConfig.turnstile_site_key}
            onSubmit={(u, p, t) =>
              void runAuthAction(() => auth.login(u, p, t))
            }
          />
        )}
      </AuthShell>
    );
  }

  return <RouterProvider router={router} useTransitions={false} />;
}

const router = createBrowserRouter(
  createRoutesFromElements(
    <Route element={<AdminLayout />}>
      <Route index element={<DashboardPage />} />
      <Route path="account" element={<AccountPage />} />
      <Route path="agents" element={<AgentsPage />} />
      <Route path="devices" element={<DevicesPage />} />
      <Route path="channels" element={<ChannelsPage />} />
      <Route path="templates" element={<TemplatesPage />} />
      <Route path="routes" element={<RoutesPage />} />
      <Route path="tokens" element={<TokensPage />} />
      {trackingViews.map(({ path }) => (
        <Route
          key={path}
          path={path}
          element={<MessageTrackingPage view={path} />}
        />
      ))}
      <Route path="digests" element={<DigestsPage />} />
      <Route path="settings" element={<SettingsPage />} />
      <Route path="audit" element={<AuditPage />} />
      <Route path="*" element={<NotFoundPage />} />
    </Route>,
  ),
);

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
