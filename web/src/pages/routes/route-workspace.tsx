import * as React from "react";
import { FlaskConical, Redo2, Save, Undo2, X } from "lucide-react";
import type { Route, RouteTarget, RouteComparison } from "@/api/routes";
import type { ChannelSummary } from "@/api/channels";
import type { MessageTemplate } from "@/api/templates";
import { ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import type { RouteWorkspace } from "./use-route-set";
import { deliveryLabel, targetStatus, ruleStatus } from "./route-labels";
import { edgeID } from "./route-layout";
import { sample } from "./route-sample";

const Canvas = React.lazy(() => import("./route-canvas"));

export interface WorkspaceProps {
  workspace: RouteWorkspace;
  channelsById: Map<string, ChannelSummary>;
  templates: MessageTemplate[];
  onRefresh: () => Promise<void>;
  scope: React.RefObject<HTMLElement | null>;
}

export function RouteWorkspaceActions({
  workspace: w,
}: {
  workspace: RouteWorkspace;
}) {
  const show = w.focus === "trial";
  return (
    <>
      <Button
        variant={show ? "secondary" : "outline"}
        aria-pressed={show}
        onClick={() => w.select(show ? undefined : "trial")}
      >
        <FlaskConical className="hidden sm:block" />
        整组试算
      </Button>
      <Button onClick={() => void w.save()} disabled={!w.canSave}>
        <Save className="hidden sm:block" />
        {w.saving ? "保存中…" : "保存并生效"}
      </Button>
    </>
  );
}

export function RouteWorkspaceHistory({
  workspace: w,
}: {
  workspace: RouteWorkspace;
}) {
  return (
    <div className="flex items-center gap-1">
      {w.result && (
        <Button size="sm" variant="ghost" onClick={w.clearTest}>
          清除试算
        </Button>
      )}
      <Button
        variant="ghost"
        size="sm"
        className="max-sm:w-8 max-sm:px-0"
        onClick={w.undo}
        title="撤销 (Ctrl/⌘+Z)"
        disabled={!w.canUndo || w.saving}
      >
        <Undo2 />
        <span className="max-sm:sr-only">撤销</span>
      </Button>
      <Button
        variant="ghost"
        size="sm"
        className="max-sm:w-8 max-sm:px-0"
        onClick={w.redo}
        title="重做 (Ctrl/⌘+Shift+Z 或 Ctrl+Y)"
        disabled={!w.canRedo || w.saving}
      >
        <Redo2 />
        <span className="max-sm:sr-only">重做</span>
      </Button>
    </div>
  );
}

export function RouteWorkspacePanel(
  props: WorkspaceProps & { onReload: () => void },
) {
  const { workspace: w, channelsById, templates, onReload } = props;
  const show = w.focus === "trial";
  const problem = w.pending >= 0 ? w.pending : w.invalidIndex;
  const [input, setInput] = React.useState(sample);
  const names = React.useMemo(
    () => ({
      channels: channelsById,
      templates: new Map(templates.map((t) => [t.id, t.name])),
    }),
    [channelsById, templates],
  );
  return (
    <div className="space-y-4">
      {w.conflict && (
        <ErrorAlert
          message="路由配置已变更，当前草稿已保留。重新加载将替换当前草稿。"
          action={
            <Button size="sm" variant="outline" onClick={onReload}>
              重新加载
            </Button>
          }
        />
      )}
      <ErrorAlert
        message={
          w.pending >= 0
            ? `第 ${w.pending + 1} 条规则有待配置的连线，请选择可用模板。`
            : w.error
        }
        action={
          problem !== undefined &&
          w.items[problem] && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                const r = w.items[problem];
                const j = r.targets?.findIndex((t) => !t.template_id) ?? -1;
                w.select(j >= 0 ? edgeID(r.targets![j]) : r.id);
              }}
            >
              {w.pending >= 0 ? "配置连线" : "编辑规则"}
            </Button>
          )
        }
      />
      <div className="overflow-hidden rounded-xl border bg-card dark:shadow-[var(--shadow-card)]">
        <div
          className={cn(
            "grid min-w-0",
            show && "xl:grid-cols-[minmax(0,1fr)_22rem]",
          )}
        >
          {show && (
            <aside className="max-h-[55dvh] min-w-0 space-y-3 overflow-y-auto border-b bg-card p-4 xl:order-2 xl:max-h-[max(32rem,calc(100dvh-16rem))] xl:border-b-0 xl:border-l">
              <div className="flex items-center justify-between">
                <label htmlFor="set-json" className="text-sm font-semibold">
                  测试消息
                </label>
                <Button
                  size="icon-sm"
                  aria-label="收起试算"
                  variant="ghost"
                  onClick={() => w.select(undefined)}
                >
                  <X />
                </Button>
              </div>
              <Textarea
                id="set-json"
                spellCheck={false}
                className="min-h-44 font-mono text-xs"
                value={input}
                onChange={(e) => {
                  setInput(e.target.value);
                  w.clearTest();
                }}
              />
              <div className="flex flex-wrap items-center justify-between gap-1 text-caption text-muted-foreground">
                仅匹配路由，不发送通知
                <Button
                  size="sm"
                  disabled={
                    w.testing || w.saving || w.conflict || w.pending >= 0
                  }
                  onClick={() => void w.test(input)}
                >
                  {w.testing ? "试算中…" : "开始试算"}
                </Button>
              </div>
              {w.result && (
                <Results result={w.result} items={w.items} names={names} />
              )}
            </aside>
          )}
          <div
            inert={w.saving}
            className="relative h-[max(32rem,calc(100dvh-16rem))] min-w-0 bg-background"
          >
            <React.Suspense
              fallback={
                <p className="p-4 text-sm text-muted-foreground">
                  正在加载画布…
                </p>
              }
            >
              <Canvas {...props} />
            </React.Suspense>
          </div>
        </div>
      </div>
    </div>
  );
}

function Results({
  result,
  items,
  names,
}: {
  result: RouteComparison;
  items: Route[];
  names: {
    channels: Map<string, ChannelSummary>;
    templates: Map<string, string>;
  };
}) {
  const index = (targets: RouteTarget[]) =>
    new Map(targets.map((t) => [t.channel_id + "\u0000" + t.template_id, t]));
  const current = index(result.current.targets);
  const draft = index(result.draft.targets);
  const keys = [...new Set([...current.keys(), ...draft.keys()])];
  return (
    <section
      aria-label="整组试算结果"
      aria-live="polite"
      className="space-y-3 border-t pt-3 text-label"
    >
      <h3 className="font-semibold">投递目标对比</h3>
      <div className="grid grid-cols-[minmax(0,1fr)_5rem_5rem] gap-2 text-caption text-muted-foreground">
        <span>通道 · 模板</span>
        <span>当前 ({current.size})</span>
        <span>草稿 ({draft.size})</span>
        {keys.map((k) => {
          const before = current.get(k),
            after = draft.get(k),
            t = after ?? before!;
          return (
            <React.Fragment key={k}>
              <span className="wrap-anywhere text-foreground">
                {names.channels.get(t.channel_id)?.name ?? "未知通道"} ·{" "}
                {names.templates.get(t.template_id) ?? "未知模板"}
              </span>
              <span>{before ? deliveryLabel(before) : "无"}</span>
              <span
                className={cn(
                  !after
                    ? "text-destructive"
                    : (!before ||
                        deliveryLabel(before) !== deliveryLabel(after)) &&
                        "font-medium text-emerald-700 dark:text-emerald-400",
                )}
              >
                {after ? deliveryLabel(after) : "已移除"}
              </span>
            </React.Fragment>
          );
        })}
      </div>
      {!draft.size && (
        <p className="text-amber-700 dark:text-amber-400">草稿没有可投递目标</p>
      )}
      <h3 className="border-t pt-3 font-semibold">草稿匹配过程</h3>
      {result.draft.rules.map((step, i) => {
        const r = items[i]!;
        const conditions = [
          ...(r.match.all ?? []),
          ...(r.match.any ?? []),
          ...(r.match.none ?? []),
        ];
        return (
          <details key={i} className="text-caption">
            <summary className="cursor-pointer wrap-anywhere">
              {i + 1}. {r.name} · {ruleStatus(step)}
            </summary>
            <div className="mt-1 space-y-1 pl-3 wrap-anywhere text-muted-foreground">
              {step.conditions?.map((c, j) => (
                <p key={j}>
                  {c.field} {c.op} {String(conditions[j]?.value ?? "")} ·{" "}
                  {c.matched ? "符合" : "不符合"}
                </p>
              ))}
              {step.targets?.map((t, j) => (
                <p key={j}>
                  {names.channels.get(r.targets?.[j]?.channel_id ?? "")?.name} ·{" "}
                  {targetStatus(t.status, t.first_rule)}
                </p>
              ))}
              {step.status === "matched" && !step.targets?.length && (
                <p>无投递目标</p>
              )}
            </div>
          </details>
        );
      })}
    </section>
  );
}
