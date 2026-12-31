import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { AlertCircle, CircleHelp, Inbox } from "lucide-react";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

export function PageHeader({
  title,
  description,
  actions,
  className,
}: {
  title: string;
  description?: string;
  actions?: React.ReactNode;
  className?: string;
}) {
  useLocale();
  return (
    <header
      className={cn(
        "flex flex-wrap items-center justify-between gap-3",
        className,
      )}
    >
      <div className="relative flex min-w-0 items-center gap-1">
        <h1 className="text-xl leading-[1.3] font-semibold text-foreground sm:text-2xl">
          {title}
        </h1>
        {description && (
          <details
            onBlur={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget))
                e.currentTarget.open = false;
            }}
            onKeyDown={(e) => {
              if (e.key === "Escape") e.currentTarget.open = false;
            }}
          >
            <summary
              aria-label={tr("common.pageHelp")}
              className="flex size-7 cursor-pointer list-none items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
            >
              <CircleHelp className="size-4" />
            </summary>
            <p className="absolute left-0 top-full z-20 mt-1 w-72 max-w-[calc(100vw-3rem)] rounded-lg border bg-popover p-3 text-sm text-popover-foreground shadow-md">
              {description}
            </p>
          </details>
        )}
      </div>
      {actions && (
        <div className="flex flex-wrap items-center gap-2">{actions}</div>
      )}
    </header>
  );
}

export function ErrorAlert({
  message,
  action,
  className,
}: {
  message?: string | null;
  action?: React.ReactNode;
  className?: string;
}) {
  if (!message) return null;
  return (
    <div
      role="alert"
      className={cn(
        "flex items-start justify-between gap-3 rounded-lg border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800 dark:border-rose-500/25 dark:bg-rose-500/10 dark:text-rose-300",
        className,
      )}
    >
      <div className="flex min-w-0 items-start gap-2.5 wrap-anywhere">
        <AlertCircle className="mt-0.5 size-4 shrink-0 text-red-600 dark:text-rose-400" />
        <span className="leading-relaxed">{message}</span>
      </div>
      {action}
    </div>
  );
}

// 只有成功读取的空列表才显示空状态。后台刷新失败时保留已读到的记录。
export function ListFeedback({
  loading,
  error,
  empty,
  onRetry,
  children,
}: {
  loading: boolean;
  error: string;
  empty: boolean;
  onRetry: () => Promise<void>;
  children: React.ReactNode;
}) {
  useLocale();
  if (loading && empty)
    return (
      <div role="status" className="space-y-2">
        <span className="sr-only">{tr("common.loading")}</span>
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-16 w-full rounded-lg" />
        ))}
      </div>
    );
  if (error)
    return (
      <ErrorAlert
        message={error}
        action={
          <Button
            size="sm"
            variant="outline"
            loading={loading}
            onClick={() => void onRetry()}
          >
            {tr("common.retry")}
          </Button>
        }
      />
    );
  return empty ? children : null;
}

export function EmptyState({
  title,
  description,
  action,
  icon,
  className,
}: {
  title: string;
  description?: string;
  action?: React.ReactNode;
  icon?: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center",
        className,
      )}
    >
      <div className="mb-3 flex size-10 items-center justify-center rounded-full border border-border bg-secondary text-slate-500 dark:text-muted-foreground">
        {icon ?? <Inbox className="size-4" />}
      </div>
      <p className="text-sm font-medium text-foreground">{title}</p>
      {description && (
        <p className="mt-1 max-w-sm text-xs text-muted-foreground">
          {description}
        </p>
      )}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}
