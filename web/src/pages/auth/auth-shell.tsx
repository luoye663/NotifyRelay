import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { ArrowRight, Monitor, Moon, Sun } from "lucide-react";
import { LanguagePicker } from "@/components/shared/language-picker";
import { useTheme } from "@/contexts/theme";
import { Button } from "@/components/ui/button";

export function AuthShell({ children }: { children: React.ReactNode }) {
  const locale = useLocale();
  React.useEffect(() => {
    document.title = tr("common.pageTitle");
  }, [locale]);
  const { mode, label, cycleMode } = useTheme();
  const ThemeIcon = mode === "light" ? Sun : mode === "dark" ? Moon : Monitor;

  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center overflow-hidden bg-background px-4 py-12">
      {/* Subtle architectural dot pattern & soft ambient glow */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 bg-[radial-gradient(color-mix(in_srgb,var(--border)_75%,transparent)_1px,transparent_1px)] [background-size:20px_20px] opacity-60"
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -top-32 left-1/2 h-72 w-[560px] -translate-x-1/2 rounded-full bg-blue-500/8 blur-3xl dark:bg-blue-500/12"
      />

      <div className="absolute top-4 right-4 z-10 flex gap-2">
        <LanguagePicker />
        <Button
          variant="outline"
          size="icon-sm"
          title={label}
          aria-label={label}
          onClick={cycleMode}
        >
          <ThemeIcon />
        </Button>
      </div>

      <div className="relative z-10 w-full max-w-[410px] space-y-6">
        <div className="flex flex-col items-center text-center">
          <div className="mb-3 flex size-12 items-center justify-center rounded-xl border border-border bg-card shadow-sm">
            <img src="/favicon.svg" alt="" className="size-6" />
          </div>
          <h1 className="text-lg font-semibold tracking-tight text-foreground">
            NotifyRelay
          </h1>
          <p className="mt-1 text-xs text-muted-foreground">
            {tr("auth.selfHostedNotificationRoutingAndDelivery")}
          </p>
          <div
            aria-hidden="true"
            className="mt-3 inline-flex items-center gap-1.5 rounded-full border border-border bg-card px-3 py-1 text-caption text-muted-foreground"
          >
            <span>{tr("auth.ingest")}</span>
            <ArrowRight className="size-3 text-muted-foreground/60" />
            <span>{tr("auth.route")}</span>
            <ArrowRight className="size-3 text-muted-foreground/60" />
            <span>{tr("agents.delivery")}</span>
          </div>
        </div>

        <div className="rounded-xl border border-border bg-card p-6 dark:shadow-md">
          {children}
        </div>
      </div>
    </div>
  );
}
