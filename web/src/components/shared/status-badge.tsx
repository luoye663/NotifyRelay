import {
  Archive,
  Ban,
  CheckCircle2,
  Clock3,
  PauseCircle,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { displayStatus, statusTone } from "@/lib/format";
import { cn } from "@/lib/utils";

export function StatusBadge({
  status,
  label,
  className,
}: {
  status: string;
  label?: string;
  className?: string;
}) {
  return (
    <Badge
      variant={statusTone(status)}
      className={cn("font-mono tabular-nums", className)}
    >
      {label ?? displayStatus(status)}
    </Badge>
  );
}

export type LifecycleState =
  | "enabled"
  | "disabled"
  | "archived"
  | "expired"
  | "revoked";

const lifecycleConfig: Record<
  LifecycleState,
  {
    icon: typeof CheckCircle2;
    variant: "success" | "warning" | "neutral" | "danger";
  }
> = {
  enabled: { icon: CheckCircle2, variant: "success" },
  disabled: { icon: PauseCircle, variant: "warning" },
  expired: { icon: Clock3, variant: "warning" },
  archived: { icon: Archive, variant: "neutral" },
  revoked: { icon: Ban, variant: "danger" },
};

export function LifecycleBadge({
  state,
  label,
  className,
}: {
  state: LifecycleState;
  label: string;
  className?: string;
}) {
  const { icon: Icon, variant } = lifecycleConfig[state];
  return (
    <Badge
      variant={variant}
      className={cn("font-mono text-[11px] font-medium", className)}
    >
      <Icon className="size-3 stroke-[2.2]" aria-hidden="true" />
      <span>{label}</span>
    </Badge>
  );
}

export function HealthDot({
  status,
  className,
}: {
  status: string;
  className?: string;
}) {
  const tone = statusTone(status);
  const dotColor = {
    success: "bg-emerald-500 ring-emerald-500/20",
    warning: "bg-amber-500 ring-amber-500/20",
    danger: "bg-rose-500 ring-rose-500/20",
    info: "bg-blue-500 ring-blue-500/20",
    neutral: "bg-zinc-400 ring-zinc-400/20 dark:bg-zinc-500",
  }[tone];

  return (
    <span
      className={cn(
        "inline-block size-2 shrink-0 rounded-full ring-4",
        dotColor,
        className,
      )}
      title={`健康状态：${displayStatus(status)}`}
      aria-hidden="true"
    />
  );
}
