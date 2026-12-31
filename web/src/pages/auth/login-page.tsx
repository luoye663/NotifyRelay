import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import { Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ErrorAlert } from "@/components/shared/page-header";

type WidgetID = string | number;
interface TurnstileAPI {
  render(element: HTMLElement, options: Record<string, unknown>): WidgetID;
  reset(widget?: WidgetID): void;
  remove(widget: WidgetID): void;
}

declare global {
  interface Window {
    turnstile?: TurnstileAPI;
  }
}

let scriptPromise: Promise<TurnstileAPI> | undefined;

function loadTurnstile(): Promise<TurnstileAPI> {
  if (window.turnstile) return Promise.resolve(window.turnstile);
  if (scriptPromise) return scriptPromise;
  scriptPromise = new Promise((resolve, reject) => {
    const existing = document.querySelector<HTMLScriptElement>(
      'script[data-notifyrelay-turnstile="true"]',
    );
    const script = existing ?? document.createElement("script");
    script.dataset.notifyrelayTurnstile = "true";
    script.src =
      "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
    script.async = true;
    script.defer = true;
    script.addEventListener("load", () =>
      window.turnstile
        ? resolve(window.turnstile)
        : reject(new Error("Turnstile API unavailable")),
    );
    script.addEventListener("error", () => reject(new Error("load failed")));
    if (!existing) document.head.appendChild(script);
  });
  return scriptPromise;
}

export function LoginPage({
  siteTitle,
  busy,
  error,
  turnstileEnabled = false,
  turnstileSiteKey = "",
  onSubmit,
}: {
  siteTitle: string;
  busy: boolean;
  error: string;
  turnstileEnabled?: boolean;
  turnstileSiteKey?: string;
  onSubmit: (username: string, password: string, token: string) => void;
}) {
  const locale = useLocale();
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [turnstileToken, setTurnstileToken] = React.useState("");
  const [turnstileError, setTurnstileError] = React.useState("");
  const containerRef = React.useRef<HTMLDivElement>(null);
  const widgetRef = React.useRef<WidgetID | undefined>(undefined);

  const resetTurnstile = React.useCallback(() => {
    setTurnstileToken("");
    if (widgetRef.current !== undefined && window.turnstile) {
      window.turnstile.reset(widgetRef.current);
    }
  }, []);

  const renderTurnstile = React.useCallback(async () => {
    if (
      !turnstileEnabled ||
      !containerRef.current ||
      widgetRef.current !== undefined
    ) {
      return;
    }
    setTurnstileError("");
    try {
      const api = await loadTurnstile();
      if (
        !containerRef.current ||
        widgetRef.current !== undefined ||
        locale !== language()
      )
        return;
      widgetRef.current = api.render(containerRef.current, {
        sitekey: turnstileSiteKey,
        language: locale,
        action: "login",
        theme: "auto",
        size: "flexible",
        callback: (token: string) => {
          setTurnstileToken(token);
          setTurnstileError("");
        },
        "expired-callback": resetTurnstile,
        "error-callback": () => {
          setTurnstileError(tr("auth.verificationFailedToLoadTryAgain"));
          resetTurnstile();
        },
      });
    } catch {
      setTurnstileError(tr("auth.cannotLoadVerificationCheckYourNetwork"));
    }
  }, [turnstileEnabled, turnstileSiteKey, resetTurnstile, locale]);

  React.useEffect(() => {
    setTurnstileToken("");
    void renderTurnstile();
    return () => {
      if (widgetRef.current !== undefined && window.turnstile) {
        window.turnstile.remove(widgetRef.current);
        widgetRef.current = undefined;
      }
    };
  }, [renderTurnstile]);

  React.useEffect(() => {
    if (error && turnstileEnabled) resetTurnstile();
  }, [error, turnstileEnabled, resetTurnstile]);

  const retryTurnstile = async () => {
    setTurnstileError("");
    setTurnstileToken("");
    if (widgetRef.current !== undefined && window.turnstile) {
      window.turnstile.reset(widgetRef.current);
      return;
    }
    document
      .querySelector<HTMLScriptElement>(
        'script[data-notifyrelay-turnstile="true"]',
      )
      ?.remove();
    scriptPromise = undefined;
    await renderTurnstile();
  };

  return (
    <form
      aria-busy={busy}
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit(username.trim(), password, turnstileToken);
      }}
    >
      <div className="space-y-1">
        <p className="text-caption font-medium text-muted-foreground">
          {tr("auth.adminConsole")}
        </p>
        <h2 className="text-lg font-semibold wrap-anywhere">
          {tr("auth.signInToSite", { title: siteTitle })}
        </h2>
        <p className="text-xs text-muted-foreground">
          {tr("auth.continueWithYourAdministratorAccount")}
        </p>
      </div>

      <ErrorAlert message={error} />

      <div className="space-y-1.5">
        <Label htmlFor="login-username">{tr("auth.username")}</Label>
        <Input
          id="login-username"
          name="username"
          autoComplete="username"
          required
          maxLength={128}
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
      </div>

      <div className="space-y-1.5">
        <Label htmlFor="login-password">{tr("auth.password")}</Label>
        <Input
          id="login-password"
          name="password"
          type="password"
          autoComplete="current-password"
          required
          minLength={12}
          maxLength={128}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </div>

      {turnstileEnabled && (
        <div className="space-y-2">
          <div ref={containerRef} />
          {turnstileError && (
            <div className="flex items-center justify-between gap-2 text-xs text-rose-600 dark:text-rose-400">
              <span role="alert">{turnstileError}</span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void retryTurnstile()}
              >
                <RefreshCw className="size-3" />
                {tr("auth.reload")}
              </Button>
            </div>
          )}
        </div>
      )}

      <Button
        type="submit"
        className="w-full"
        disabled={busy || (turnstileEnabled && !turnstileToken)}
      >
        {busy && <Loader2 className="size-4 animate-spin" />}
        {busy ? tr("auth.signingIn") : tr("auth.signIn")}
      </Button>
    </form>
  );
}
