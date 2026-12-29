import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { FlaskConical, Redo2, Save, Undo2, X } from "lucide-react";
import type { Route, RouteTarget, RouteComparison } from "@/api/routes";
import type { ChannelSummary } from "@/api/channels";
import type { MessageTemplate } from "@/api/templates";
import { ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import type { RouteWorkspace } from "./use-route-set";
import { deliveryLabel, targetStatus, ruleStatus } from "./route-labels";
import { edgeID } from "./route-layout";
import {
  sample,
  toForm,
  type SimulationDraft,
  type SimulationMessage,
} from "./route-sample";
import { SimulationEditor, SimulationConditions } from "./simulation-editor";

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
  useLocale();
  const show = w.focus === "trial";
  return (
    <>
      <Button
        variant={show ? "secondary" : "outline"}
        aria-pressed={show}
        onClick={() => w.select(show ? undefined : "trial")}
      >
        <FlaskConical className="hidden sm:block" />
        {tr("routes.simulateRouting")}
      </Button>
      <Button onClick={() => void w.save()} disabled={!w.canSave}>
        <Save className="hidden sm:block" />
        {w.saving ? tr("routes.saving") : tr("routes.saveAndApply")}
      </Button>
    </>
  );
}

export function RouteWorkspaceHistory({
  workspace: w,
}: {
  workspace: RouteWorkspace;
}) {
  useLocale();
  return (
    <div className="flex items-center justify-end gap-1">
      <Button
        variant="ghost"
        size="sm"
        className="max-sm:w-8 max-sm:px-0"
        onClick={w.undo}
        title={tr("routes.undoCtrlZ")}
        disabled={!w.canUndo || w.saving}
      >
        <Undo2 />
        <span className="max-sm:sr-only">{tr("routes.undo")}</span>
      </Button>
      <Button
        variant="ghost"
        size="sm"
        className="max-sm:w-8 max-sm:px-0"
        onClick={w.redo}
        title={tr("routes.redoCtrlShiftZOrCtrl")}
        disabled={!w.canRedo || w.saving}
      >
        <Redo2 />
        <span className="max-sm:sr-only">{tr("routes.redo")}</span>
      </Button>
    </div>
  );
}

export function RouteWorkspacePanel(
  props: WorkspaceProps & { onReload: () => void },
) {
  useLocale();
  const { workspace: w, channelsById, templates, onReload } = props;
  const show = w.focus === "trial";
  const problem = w.pending >= 0 ? w.pending : w.invalidIndex;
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
          message={tr("routes.routingChangedYourDraftIsPreserved")}
          action={
            <Button size="sm" variant="outline" onClick={onReload}>
              {tr("auth.reload")}
            </Button>
          }
        />
      )}
      <ErrorAlert
        message={
          w.pending >= 0
            ? tr("routes.ruleHasIncompleteConnectionsChooseAn", {
                value1: w.pending + 1,
              })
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
              {w.pending >= 0
                ? tr("routes.configureConnection")
                : tr("routes.editRule")}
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
          <WorkspaceSimulation workspace={w} names={names} />
          <div
            inert={w.saving}
            className="relative h-[max(32rem,calc(100dvh-16rem))] min-w-0 bg-background"
          >
            <React.Suspense
              fallback={
                <p className="p-4 text-sm text-muted-foreground">
                  {tr("routes.loadingCanvas")}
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

type SimulationNames = {
  channels: Map<string, ChannelSummary>;
  templates: Map<string, string>;
};

function WorkspaceSimulation({
  workspace: w,
  names,
}: {
  workspace: RouteWorkspace;
  names: SimulationNames;
}) {
  useLocale();
  // 收起面板后仍保留消息和编辑模式，逐字编辑也无需重绘画布。
  const [draft, setDraft] = React.useState<SimulationDraft>(() =>
    toForm(sample),
  );
  if (w.focus !== "trial") return null;
  return (
    <aside
      aria-label={tr("routes.simulateRouting")}
      className="flex h-[max(28rem,66dvh)] min-w-0 flex-col gap-3 overflow-hidden border-b bg-card p-4 xl:order-2 xl:h-[max(32rem,calc(100dvh-16rem))] xl:border-b-0 xl:border-l"
    >
      <div className="shrink-0 space-y-1">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">
            {tr("routes.simulateRouting")}
          </h2>
          <Button
            size="icon-sm"
            aria-label={tr("routes.collapseSimulation")}
            variant="ghost"
            onClick={() => w.select()}
          >
            <X />
          </Button>
        </div>
        <p className="text-caption text-muted-foreground">
          {tr("routes.compareLiveRulesAndTheDraft")}
        </p>
      </div>
      <SimulationEditor
        rules={w.items}
        draft={draft}
        setDraft={setDraft}
        simulation={w.simulation}
        disabled={w.saving || w.conflict || w.pending >= 0}
        results={(result, message) => (
          <Results
            message={message}
            result={result}
            items={w.items}
            names={names}
          />
        )}
      />
    </aside>
  );
}

function Results({
  result,
  items,
  names,
  message,
}: {
  result: RouteComparison;
  items: Route[];
  names: SimulationNames;
  message: SimulationMessage;
}) {
  useLocale();
  const index = (targets: RouteTarget[]) =>
    new Map(targets.map((t) => [t.channel_id + "\u0000" + t.template_id, t]));
  const current = index(result.current.targets);
  const draft = index(result.draft.targets);
  const keys = [...new Set([...current.keys(), ...draft.keys()])];
  return (
    <div className="space-y-3 text-label">
      <p className="rounded-md bg-muted p-2 font-medium tabular-nums">
        {tr("routes.draftMatches")}{" "}
        {result.draft.rules.filter((r) => r.status === "matched").length}{" "}
        {tr("routes.rulesExpectedDeliveries")} {draft.size}{" "}
        {tr("routes.targets")}
      </p>
      <h3 className="font-semibold">{tr("routes.compareTargets")}</h3>
      <div className="grid grid-cols-[minmax(0,1fr)_5rem_5rem] gap-2 text-caption text-muted-foreground">
        <span>{tr("routes.channelTemplate")}</span>
        <span>
          {tr("routes.live")}
          {current.size})
        </span>
        <span>
          {tr("routes.draft")}
          {draft.size})
        </span>
        {keys.map((k) => {
          const before = current.get(k),
            after = draft.get(k),
            t = after ?? before!;
          return (
            <React.Fragment key={k}>
              <span className="wrap-anywhere text-foreground">
                {names.channels.get(t.channel_id)?.name ??
                  tr("routes.unknownChannel")}{" "}
                ·{" "}
                {names.templates.get(t.template_id) ??
                  tr("routes.unknownTemplate")}
              </span>
              <span>{before ? deliveryLabel(before) : tr("routes.none")}</span>
              <span
                className={cn(
                  !after
                    ? "text-destructive"
                    : (!before ||
                        deliveryLabel(before) !== deliveryLabel(after)) &&
                        "font-medium text-emerald-700 dark:text-emerald-400",
                )}
              >
                {after ? deliveryLabel(after) : tr("routes.removed")}
              </span>
            </React.Fragment>
          );
        })}
      </div>
      {!draft.size && (
        <p className="text-amber-700 dark:text-amber-400">
          {tr("routes.noDeliverableTargetsInThisDraft")}
        </p>
      )}
      <h3 className="border-t pt-3 font-semibold">
        {tr("routes.draftEvaluation")}
      </h3>
      {result.draft.rules.map((step, i) => {
        const r = items[i]!;
        return (
          <details key={i} className="text-caption">
            <summary className="cursor-pointer wrap-anywhere">
              {i + 1}. {r.name} · {ruleStatus(step)}
            </summary>
            <div className="mt-1 space-y-1 pl-3 wrap-anywhere text-muted-foreground">
              <SimulationConditions
                rule={r}
                conditions={step.conditions}
                message={message}
              />
              {step.targets?.map((t, j) => (
                <p key={j}>
                  {names.channels.get(r.targets?.[j]?.channel_id ?? "")?.name} ·{" "}
                  {targetStatus(t.status, t.first_rule)}
                </p>
              ))}
              {step.status === "matched" && !step.targets?.length && (
                <p>{tr("routes.noTargets")}</p>
              )}
            </div>
          </details>
        );
      })}
    </div>
  );
}
