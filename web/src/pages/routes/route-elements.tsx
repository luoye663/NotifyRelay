import { useLocale, tr } from "@/i18n";
import { nodeHeight } from "./route-layout";
import {
  BaseEdge,
  EdgeLabelRenderer,
  Handle,
  Position,
  type EdgeProps,
  type NodeProps,
} from "@xyflow/react";
import { Clock3, Send, Zap } from "lucide-react";
import { cn } from "@/lib/utils";
import type { Card, Delivery } from "./route-graph";

export function CardNode({ data: d, selected }: NodeProps<Card>) {
  useLocale();
  const rule = d.index !== undefined;
  return (
    <div
      className={cn(
        "relative flex h-full flex-col justify-between rounded-xl border border-border bg-card px-3.5 py-3 text-foreground shadow-xs transition-colors hover:border-indigo-400",
        d.muted && "border-dashed bg-muted text-muted-foreground",
        d.active && "border-emerald-500 bg-emerald-50 dark:bg-emerald-950",
        selected && "border-indigo-500 ring-2 ring-indigo-500/20",
        d.invalid && "border-destructive",
      )}
    >
      <div className="flex items-center gap-2">
        {rule ? (
          <span className="shrink-0 rounded bg-indigo-50 px-1.5 text-xs leading-5 font-semibold text-indigo-700 tabular-nums dark:bg-indigo-500/20 dark:text-indigo-300">
            {String(d.index! + 1).padStart(2, "0")}
          </span>
        ) : (
          <Send className="size-4 shrink-0 text-teal-600 dark:text-teal-400" />
        )}
        <strong className="truncate text-sm font-semibold" title={d.title}>
          {d.title}
        </strong>
      </div>
      <p className="truncate text-xs text-muted-foreground" title={d.detail}>
        {d.detail}
      </p>
      <div className="flex items-center justify-between gap-2 text-caption text-muted-foreground">
        <span
          className={cn(
            "flex min-w-0 items-center gap-1.5",
            d.active && "text-emerald-700 dark:text-emerald-400",
          )}
        >
          <span
            className={cn(
              "size-1.5 shrink-0 rounded-full",
              d.muted ? "bg-muted-foreground/60" : "bg-emerald-500",
              d.invalid && "bg-destructive",
            )}
          />
          <span className="truncate">{d.status}</span>
        </span>
        <span className="shrink-0">{d.info}</span>
      </div>
      <Handle
        type={rule ? "source" : "target"}
        position={rule ? Position.Right : Position.Left}
        isConnectable={!d.archived}
        aria-label={
          rule
            ? tr("routes.from") + d.title + tr("routes.dragAConnection")
            : tr("routes.connectTo") + d.title
        }
        title={
          rule ? tr("routes.dragToThePortOnThe") : tr("routes.connectRule")
        }
        style={{
          width: 16,
          height: 16,
          background: rule ? "#6366f1" : "#0d9488",
          border: "3px solid var(--card)",
        }}
      />
    </div>
  );
}

export function DeliveryEdge({
  id,
  sourceX: x,
  sourceY: y,
  targetX: tx,
  targetY: ty,
  data,
}: EdgeProps<Delivery>) {
  useLocale();
  const d = data!;
  // 同一对节点的多个投递目标共用端口，中点错开以便逐条编辑。
  const midX = (x + tx) / 2;
  const reverse = tx - x < 60;
  const far = !reverse && Math.abs(ty - y) > 1000;
  const midY =
    (far
      ? y
      : reverse && Math.abs(ty - y) < nodeHeight + 40
        ? Math.max(y, ty) + nodeHeight / 2 + 38
        : (y + ty) / 2) + d.offset;
  const bend = reverse ? 70 : (tx - x) * 0.28;
  // 跨越多屏的连线在通道一侧汇合，标签留在对应的规则旁边。
  const path = far
    ? `M${x},${y} C${x + bend},${y} ${midX - 15},${midY} ${midX},${midY} H${tx - 26} V${ty} H${tx}`
    : `M${x},${y} C${x + bend},${y} ${midX + bend * (reverse ? 1 : -0.45)},${midY} ${midX},${midY} S${tx - bend},${ty} ${tx},${ty}`;
  const color = d.warning
    ? "#d97706"
    : d.active
      ? "#10b981"
      : d.focused
        ? "#6366f1"
        : "var(--muted-foreground)";
  const Icon = d.digest ? Clock3 : Zap;
  return (
    <>
      <BaseEdge
        id={id}
        path={path}
        interactionWidth={20}
        style={{
          stroke: color,
          strokeWidth: d.focused || d.active ? 2.5 : 1.6,
          strokeDasharray: d.muted ? "5 4" : undefined,
          opacity: d.muted ? 0.45 : d.focused || d.active ? 1 : 0.65,
        }}
      />

      <EdgeLabelRenderer>
        <button
          title={d.summary}
          aria-label={d.summary}
          onClick={d.open}
          style={{
            transform: `translate(-50%,-50%) translate(${midX}px,${midY}px)`,
          }}
          className={cn(
            "nodrag nopan pointer-events-auto absolute flex max-w-44 cursor-pointer items-center gap-1 rounded-full border bg-card px-2 py-1 text-caption text-muted-foreground shadow-xs hover:border-indigo-400 hover:text-foreground",
            d.active &&
              "border-emerald-400 text-emerald-700 dark:text-emerald-400",
            d.warning && "border-amber-400 text-amber-700 dark:text-amber-400",
            d.focused &&
              "z-10 border-indigo-500 text-indigo-600 ring-2 ring-indigo-500/15 dark:text-indigo-300",
          )}
        >
          <Icon className="size-3 shrink-0" />
          <span className="truncate">{d.label}</span>
        </button>
      </EdgeLabelRenderer>
    </>
  );
}
