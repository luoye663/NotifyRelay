import { useLocale, tr, dateFormat } from "@/i18n";
import * as React from "react";
import type { RuntimeMetricSample } from "@/api/management";
import { cn } from "@/lib/utils";

interface ChartPoint {
  time: number;
  label: string;
  rssMiB: number;
  heapMiB: number;
  gcMs: number;
}

const shortTimeFmt = dateFormat({
  hour: "2-digit",
  minute: "2-digit",
});

export function RuntimeHistoryChart({
  samples,
}: {
  samples: RuntimeMetricSample[];
}) {
  const locale = useLocale();
  const timeFmt = React.useMemo(
    () =>
      new Intl.DateTimeFormat(locale, {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      }),
    [locale],
  );
  const [hoverIndex, setHoverIndex] = React.useState<number | null>(null);
  const [hidden, setHidden] = React.useState<Record<string, boolean>>({});
  const containerRef = React.useRef<HTMLDivElement>(null);
  const [{ width, charWidth }, setMetrics] = React.useState({
    width: 820,
    charWidth: 8,
  });
  const chartId = React.useId().replace(/:/g, "");
  const rssGradientId = `nr-rss-fill-${chartId}`;
  const heapGradientId = `nr-heap-fill-${chartId}`;

  const points: ChartPoint[] = React.useMemo(
    () =>
      samples.map((s) => ({
        time: new Date(s.sampled_at).getTime(),
        label: timeFmt.format(new Date(s.sampled_at)),
        rssMiB: Number((s.memory_rss_bytes / 1024 / 1024).toFixed(2)),
        heapMiB: Number((s.memory_heap_bytes / 1024 / 1024).toFixed(2)),
        gcMs: Number((s.gc_pause_ns / 1_000_000).toFixed(3)),
      })),
    [samples, timeFmt],
  );

  const hasPoints = points.length > 0;

  React.useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const updateMetrics = (nextWidth: number) => {
      if (nextWidth <= 0) return;
      const style = getComputedStyle(el);
      // 为等宽坐标轴预留字形和用户自定义字距，避免文字放大后左右刻度被裁掉。
      const fontSize = parseFloat(style.fontSize) || 12;
      const charWidth = Math.ceil(
        fontSize * 0.65 + (parseFloat(style.letterSpacing) || 0),
      );
      const width = Math.round(nextWidth);
      setMetrics((prev) =>
        prev.width === width && prev.charWidth === charWidth
          ? prev
          : { width, charWidth },
      );
    };

    updateMetrics(el.getBoundingClientRect().width);

    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) => {
      const entry = entries[0];
      if (entry) {
        updateMetrics(entry.contentRect.width);
      }
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [hasPoints]);

  let maxMemValue = 0;
  let maxGcValue = 0;
  for (const p of points) {
    if (!hidden.rss && p.rssMiB > maxMemValue) maxMemValue = p.rssMiB;
    if (!hidden.heap && p.heapMiB > maxMemValue) maxMemValue = p.heapMiB;
    if (p.gcMs > maxGcValue) maxGcValue = p.gcMs;
  }

  const maxMem = Math.max(10, Math.ceil((maxMemValue * 1.15) / 5) * 5);
  const maxGc = Math.max(1, Number((maxGcValue * 1.2).toFixed(2)));

  const height = 250;
  const leftLabelWidth = Math.max(3, String(maxMem).length) * charWidth;
  const rightLabelWidth = Math.max(3, maxGc.toFixed(1).length) * charWidth;
  const pad = {
    top: Math.max(16, charWidth),
    right: rightLabelWidth + 12,
    bottom: 2 * charWidth + 12,
    left: leftLabelWidth + 12,
  };
  const plotW = Math.max(1, width - pad.left - pad.right);
  const plotH = height - pad.top - pad.bottom;

  const minTime = points[0]?.time ?? 0;
  const maxTime = points[points.length - 1]?.time ?? 1;
  const timeSpan = Math.max(1, maxTime - minTime);

  const xFor = (i: number) => {
    if (points.length <= 1) return pad.left + plotW / 2;
    if (maxTime === minTime) {
      return pad.left + (i / (points.length - 1)) * plotW;
    }
    return pad.left + ((points[i]!.time - minTime) / timeSpan) * plotW;
  };
  const yMem = (val: number) => pad.top + plotH - (val / maxMem) * plotH;
  const yGc = (val: number) => pad.top + plotH - (val / maxGc) * plotH;

  const buildPath = (
    getter: (p: ChartPoint) => number,
    yFn: (v: number) => number,
  ) =>
    points
      .map(
        (p, i) =>
          `${i === 0 ? "M" : "L"}${xFor(i).toFixed(1)},${yFn(getter(p)).toFixed(1)}`,
      )
      .join(" ");

  const buildArea = (
    getter: (p: ChartPoint) => number,
    yFn: (v: number) => number,
  ) => {
    if (points.length < 2) return "";
    const line = buildPath(getter, yFn);
    const lastX = xFor(points.length - 1).toFixed(1);
    const firstX = xFor(0).toFixed(1);
    const baseY = (pad.top + plotH).toFixed(1);
    return `${line} L${lastX},${baseY} L${firstX},${baseY} Z`;
  };

  const toggleSeries = (key: string) =>
    setHidden((prev) => ({ ...prev, [key]: !prev[key] }));

  const validHoverIndex =
    hoverIndex !== null && hoverIndex < points.length ? hoverIndex : null;
  const hovered = validHoverIndex !== null ? points[validHoverIndex]! : null;
  const hoverX = validHoverIndex !== null ? xFor(validHoverIndex) : 0;
  const tooltipOnLeft = hoverX > pad.left + plotW * 0.5;
  const maxTooltipOffset = Math.max(0, width - 24 * charWidth);

  const yTicks = [0, 0.25, 0.5, 0.75, 1];
  const xTickIndices: number[] = [];
  if (points.length > 0) {
    // 优先保留最新时间。采样可能不均匀，按实际横坐标检查相邻标签间距。
    const last = points.length - 1;
    const label = shortTimeFmt.format(points[last].time);
    const gap = (label.length + 2) * charWidth;
    const intervals = Math.min(4, last, Math.floor(plotW / (gap + charWidth)));
    for (let i = 0; i < intervals; i++) {
      const index = Math.round((last * i) / intervals);
      const prev = xTickIndices.at(-1);
      if (prev !== undefined && xFor(index) - xFor(prev) < gap) continue;
      if (xFor(last) - xFor(index) >= gap) xTickIndices.push(index);
    }
    xTickIndices.push(last);
  }

  const handleMouseMove = (event: React.MouseEvent<SVGSVGElement>) => {
    if (points.length === 0) return;
    const rect = event.currentTarget.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;

    const scale = Math.min(rect.width / width, rect.height / height);
    if (scale <= 0) return;
    const offsetX = (rect.width - width * scale) / 2;
    const svgX = (event.clientX - rect.left - offsetX) / scale;

    const clamped = Math.max(pad.left, Math.min(pad.left + plotW, svgX));
    let best = 0;
    let bestDist = Infinity;
    for (let i = 0; i < points.length; i++) {
      const dist = Math.abs(xFor(i) - clamped);
      if (dist < bestDist) {
        bestDist = dist;
        best = i;
      }
    }
    setHoverIndex(best);
  };

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3 text-xs">
        {[
          {
            key: "rss",
            label: tr("common.rssMemoryMib"),
            dot: "bg-indigo-600 dark:bg-indigo-400",
          },
          {
            key: "heap",
            label: tr("common.goHeapMib"),
            dot: "bg-slate-500 dark:bg-sky-400",
          },
          {
            key: "gc",
            label: tr("common.gcPauseMs"),
            dot: "bg-amber-600 dark:bg-amber-400",
          },
        ].map((item) => (
          <button
            key={item.key}
            type="button"
            onClick={() => toggleSeries(item.key)}
            className={cn(
              "inline-flex cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-0.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground dark:border dark:border-border/70 dark:bg-muted/40 dark:px-2.5 dark:py-1",
              hidden[item.key] && "opacity-40 line-through",
            )}
          >
            <span className={cn("size-2 rounded-full", item.dot)} />
            <span>{item.label}</span>
          </button>
        ))}
      </div>

      {points.length === 0 ? (
        <div className="flex h-[250px] items-center justify-center rounded-lg border border-dashed border-border text-xs text-muted-foreground dark:bg-muted/25">
          {tr("common.noRuntimeSamplesYet")}
        </div>
      ) : (
        <div className="w-full overflow-hidden dark:rounded-lg dark:border dark:border-border/60 dark:bg-field/60 dark:p-2">
          <div
            ref={containerRef}
            className="@container/chart relative w-full text-xs"
          >
            <svg
              viewBox={`0 0 ${width} ${height}`}
              className="block h-[250px] w-full cursor-crosshair fill-muted-foreground font-mono select-none"
              role="img"
              aria-label={tr("common.memoryUsageAndGcPauseDuration")}
              onMouseLeave={() => setHoverIndex(null)}
              onMouseMove={handleMouseMove}
            >
              <defs>
                <linearGradient id={rssGradientId} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="#4f46e5" stopOpacity="0.16" />
                  <stop offset="100%" stopColor="#4f46e5" stopOpacity="0" />
                </linearGradient>
                <linearGradient id={heapGradientId} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="#0284c7" stopOpacity="0.14" />
                  <stop offset="100%" stopColor="#0284c7" stopOpacity="0" />
                </linearGradient>
              </defs>

              {yTicks.map((ratio) => {
                const y = pad.top + plotH * (1 - ratio);
                const memLabel = (maxMem * ratio).toFixed(0);
                const gcLabel = (maxGc * ratio).toFixed(1);
                return (
                  <g key={ratio}>
                    <line
                      x1={pad.left}
                      x2={pad.left + plotW}
                      y1={y}
                      y2={y}
                      className="stroke-border"
                      strokeDasharray={ratio === 0 ? undefined : "2 3"}
                      strokeWidth={1}
                    />
                    <text
                      x={pad.left - 8}
                      y={y}
                      dominantBaseline="central"
                      textAnchor="end"
                    >
                      {memLabel}
                    </text>
                    <text
                      x={pad.left + plotW + 8}
                      y={y}
                      dominantBaseline="central"
                      textAnchor="start"
                    >
                      {gcLabel}
                    </text>
                  </g>
                );
              })}

              {xTickIndices.map((idx) => (
                <text
                  key={idx}
                  x={xFor(idx)}
                  y={height - charWidth}
                  textAnchor={
                    xTickIndices.length === 1 && points.length > 1
                      ? "end"
                      : "middle"
                  }
                >
                  {shortTimeFmt.format(new Date(points[idx]!.time))}
                </text>
              ))}

              {!hidden.rss && (
                <g>
                  <path
                    d={buildArea((p) => p.rssMiB, yMem)}
                    fill={`url(#${rssGradientId})`}
                  />
                  <path
                    d={buildPath((p) => p.rssMiB, yMem)}
                    fill="none"
                    className="stroke-indigo-600 dark:stroke-indigo-400"
                    strokeWidth={2}
                    strokeLinejoin="round"
                  />
                </g>
              )}
              {!hidden.heap && (
                <g>
                  <path
                    d={buildArea((p) => p.heapMiB, yMem)}
                    fill={`url(#${heapGradientId})`}
                  />
                  <path
                    d={buildPath((p) => p.heapMiB, yMem)}
                    fill="none"
                    className="stroke-slate-500 dark:stroke-sky-400"
                    strokeWidth={1.75}
                    strokeLinejoin="round"
                  />
                </g>
              )}
              {!hidden.gc && (
                <path
                  d={buildPath((p) => p.gcMs, yGc)}
                  fill="none"
                  className="stroke-amber-600 dark:stroke-amber-400"
                  strokeWidth={1.5}
                  strokeDasharray="4 3"
                  strokeLinejoin="round"
                />
              )}

              {validHoverIndex !== null && hovered && (
                <g>
                  <line
                    x1={hoverX}
                    x2={hoverX}
                    y1={pad.top}
                    y2={pad.top + plotH}
                    className="stroke-blue-500/50"
                    strokeWidth={1}
                  />
                  {!hidden.rss && (
                    <circle
                      cx={hoverX}
                      cy={yMem(hovered.rssMiB)}
                      r={3.8}
                      className="fill-indigo-600 stroke-card dark:fill-indigo-400"
                      strokeWidth={1.5}
                    />
                  )}
                  {!hidden.heap && (
                    <circle
                      cx={hoverX}
                      cy={yMem(hovered.heapMiB)}
                      r={3.5}
                      className="fill-sky-600 stroke-card dark:fill-sky-400"
                      strokeWidth={1.5}
                    />
                  )}
                  {!hidden.gc && (
                    <circle
                      cx={hoverX}
                      cy={yGc(hovered.gcMs)}
                      r={3}
                      className="fill-amber-600 stroke-card dark:fill-amber-400"
                      strokeWidth={1.5}
                    />
                  )}
                </g>
              )}
            </svg>

            {hovered && validHoverIndex !== null && (
              <div
                className="pointer-events-none absolute top-3 z-10 max-w-full rounded-lg border border-border bg-popover/95 px-3 py-2 text-caption wrap-anywhere tabular-nums shadow-md backdrop-blur-xs @max-[12rem]/chart:static @max-[12rem]/chart:px-1.5"
                style={
                  tooltipOnLeft
                    ? {
                        right: `${Math.min(maxTooltipOffset, Math.max(8, Math.round(width - hoverX + 12)))}px`,
                      }
                    : {
                        left: `${Math.min(maxTooltipOffset, Math.max(8, Math.round(hoverX + 12)))}px`,
                      }
                }
              >
                <p className="mb-1.5 font-medium text-muted-foreground">
                  {hovered.label}
                </p>
                <div className="space-y-1 @max-[12rem]/chart:[&>div]:flex-wrap @max-[12rem]/chart:[&>div]:gap-1">
                  <div className="flex items-center justify-between gap-4">
                    <span className="flex items-center gap-1.5 text-muted-foreground">
                      <span className="size-1.5 rounded-full bg-indigo-600 dark:bg-indigo-400" />
                      RSS
                    </span>
                    <span className="font-semibold text-foreground">
                      {hovered.rssMiB.toFixed(2)} MiB
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-4">
                    <span className="flex items-center gap-1.5 text-muted-foreground">
                      <span className="size-1.5 rounded-full bg-sky-600 dark:bg-sky-400" />
                      {tr("common.goHeap")}
                    </span>
                    <span className="font-semibold text-foreground">
                      {hovered.heapMiB.toFixed(2)} MiB
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-4">
                    <span className="flex items-center gap-1.5 text-muted-foreground">
                      <span className="size-1.5 rounded-full bg-amber-600 dark:bg-amber-400" />
                      {tr("common.gcPause")}
                    </span>
                    <span className="font-semibold text-foreground">
                      {hovered.gcMs.toFixed(3)} ms
                    </span>
                  </div>
                </div>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
