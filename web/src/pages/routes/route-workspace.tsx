import * as React from "react";
import {
  ArrowLeft,
  FlaskConical,
  List,
  Plus,
  Redo2,
  Save,
  Undo2,
  Workflow,
  X,
} from "lucide-react";
import type { Route, RouteTarget, RouteComparison } from "@/api/routes";
import type { Channel } from "@/api/channels";
import type { MessageTemplate } from "@/api/templates";
import { ErrorAlert, PageHeader } from "@/components/shared/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import type { RouteWorkspace } from "./use-route-set";
import { deliveryLabel, targetStatus, ruleStatus } from "./route-labels";
import { sample } from "./route-sample";

const Canvas = React.lazy(() => import("./route-canvas"));

export interface WorkspaceProps {
  workspace: RouteWorkspace;
  channels: Channel[];
  templates: MessageTemplate[];
  onEdit: (rule?: Route, target?: number, add?: RouteTarget) => void;
  onRemove: (rule: Route) => void;
}

export function RouteWorkspacePanel(
  props: WorkspaceProps & { onExit: () => void },
) {
  const { workspace: w, channels, templates, onEdit, onExit } = props;
  const [show, setShow] = React.useState(false);
  const [input, setInput] = React.useState(sample);
  const names = React.useMemo(
    () => ({
      channels: new Map(channels.map((c) => [c.id, c.name])),
      templates: new Map(templates.map((t) => [t.id, t.name])),
    }),
    [channels, templates],
  );
  const graph = w.view === "graph";
  return (
    <div className="space-y-4">
      <PageHeader
        title="通知编排"
        description="纵向排列规则，向右连接投递目标。整组保存后，后续消息按新配置匹配。"
        actions={
          <>
            <Button variant="ghost" onClick={onExit} disabled={w.saving}>
              <ArrowLeft />
              返回路由
            </Button>
            <Button
              variant="outline"
              onClick={() => onEdit()}
              disabled={w.saving}
            >
              <Plus />
              添加规则
            </Button>
            <Button
              variant={show ? "secondary" : "outline"}
              aria-pressed={show}
              onClick={() => setShow(!show)}
            >
              <FlaskConical />
              整组试算
            </Button>
            <Button
              onClick={() => void w.save()}
              disabled={!w.dirty || w.saving || w.conflict}
            >
              <Save />
              {w.saving ? "保存中…" : "保存并生效"}
            </Button>
          </>
        }
      />
      {w.conflict && (
        <ErrorAlert
          message="路由配置已变更，当前草稿已保留。请核对修改后返回路由，重新加载最新配置。"
          action={
            <Button size="sm" variant="outline" onClick={onExit}>
              重新加载
            </Button>
          }
        />
      )}
      <ErrorAlert
        message={w.error}
        action={
          w.invalidIndex !== undefined &&
          w.items[w.invalidIndex] && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => onEdit(w.items[w.invalidIndex!])}
            >
              编辑规则
            </Button>
          )
        }
      />
      <div className="overflow-hidden rounded-xl border bg-card dark:shadow-[var(--shadow-card)]">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b p-2.5">
          <div className="flex items-center gap-3">
            <div className="flex rounded-lg bg-muted p-0.5">
              {(["graph", "list"] as const).map((v) => (
                <Button
                  key={v}
                  variant="ghost"
                  size="sm"
                  aria-pressed={v === w.view}
                  onClick={() => w.setView(v)}
                  className={cn(
                    v === w.view && "bg-card text-foreground shadow-xs",
                  )}
                >
                  {v === "graph" ? (
                    <>
                      <Workflow />
                      画布
                    </>
                  ) : (
                    <>
                      <List />
                      列表
                    </>
                  )}
                </Button>
              ))}
            </div>
            <span className="text-label text-muted-foreground tabular-nums">
              {w.items.length} 条规则
            </span>
            {w.dirty && <Badge variant="warning">未保存</Badge>}
          </div>
          <div className="flex items-center gap-1">
            {w.result && (
              <Button size="sm" variant="ghost" onClick={w.clearTest}>
                清除试算
              </Button>
            )}
            <Button
              variant="ghost"
              size="sm"
              onClick={w.undo}
              disabled={!w.canUndo || w.saving}
            >
              <Undo2 />
              撤销
            </Button>
            <Button
              variant="ghost"
              size="sm"
              onClick={w.redo}
              disabled={!w.canRedo || w.saving}
            >
              <Redo2 />
              重做
            </Button>
          </div>
        </div>
        <div
          className={cn(
            "grid min-w-0",
            show && graph && "xl:grid-cols-[minmax(0,1fr)_22rem]",
          )}
        >
          {show && (
            <aside
              className={cn(
                "min-w-0 space-y-3 overflow-y-auto border-b bg-card p-4",
                "max-h-[55dvh]",
                graph &&
                  "xl:order-2 xl:max-h-[max(32rem,calc(100dvh-16rem))] xl:border-b-0 xl:border-l",
              )}
            >
              <div className="flex items-center justify-between">
                <label htmlFor="set-json" className="text-sm font-semibold">
                  测试消息
                </label>
                <Button
                  size="icon-sm"
                  aria-label="收起试算"
                  variant="ghost"
                  onClick={() => setShow(false)}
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
                  disabled={w.testing || w.saving || w.conflict}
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
          {graph && (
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
          )}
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
  names: { channels: Map<string, string>; templates: Map<string, string> };
}) {
  const index = (targets: RouteTarget[]) =>
    new Map(targets.map((t) => [t.channel_id + "\u0000" + t.template_id, t]));
  const current = index(result.current.targets);
  const draft = index(result.draft.targets);
  const keys = [...new Set([...current.keys(), ...draft.keys()])];
  return (
    <section aria-live="polite" className="space-y-3 border-t pt-3 text-label">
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
                {names.channels.get(t.channel_id) ?? "未知通道"} ·{" "}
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
                  {names.channels.get(r.targets?.[j]?.channel_id ?? "")} ·{" "}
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
