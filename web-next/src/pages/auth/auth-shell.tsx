import * as React from "react";
import { ArrowRight, Monitor, Moon, Sun } from "lucide-react";
import { useTheme } from "@/contexts/theme";
import { Button } from "@/components/ui/button";

export function AuthShell({ children }: { children: React.ReactNode }) {
  const { mode, label, cycleMode } = useTheme();
  const ThemeIcon = mode === "light" ? Sun : mode === "dark" ? Moon : Monitor;

  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center bg-background px-4 py-12">
      <div className="absolute top-4 right-4">
        <Button
          variant="ghost"
          size="icon-sm"
          title={label}
          aria-label={label}
          onClick={cycleMode}
        >
          <ThemeIcon />
        </Button>
      </div>

      <div className="w-full max-w-[400px] space-y-6">
        <div className="flex flex-col items-center text-center">
          <div className="mb-3 flex size-11 items-center justify-center rounded-xl border border-border bg-card shadow-xs">
            <img src="/favicon.svg" alt="" className="size-6" />
          </div>
          <h1 className="text-lg font-semibold tracking-tight text-foreground">
            NotifyRelay
          </h1>
          <p className="mt-1 text-xs text-muted-foreground">
            自托管通知编排与投递控制台
          </p>
          <div
            aria-hidden="true"
            className="mt-3 inline-flex items-center gap-1.5 rounded-full border border-border bg-card px-3 py-1 font-mono text-[11px] text-muted-foreground"
          >
            <span>接入</span>
            <ArrowRight className="size-3 text-muted-foreground/60" />
            <span>路由</span>
            <ArrowRight className="size-3 text-muted-foreground/60" />
            <span>投递</span>
          </div>
        </div>

        <div className="rounded-xl border border-border bg-card p-6 shadow-xs">
          {children}
        </div>
      </div>
    </div>
  );
}
