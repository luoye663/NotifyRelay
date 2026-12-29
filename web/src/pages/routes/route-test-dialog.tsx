import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { FlaskConical } from "lucide-react";
import { routeAPI, type Route, type RoutePreview } from "@/api/routes";
import { ErrorAlert } from "@/components/shared/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";

import {
  sample,
  toForm,
  type SimulationDraft,
  type SimulationMessage,
} from "./route-sample";
import { SimulationEditor, SimulationConditions } from "./simulation-editor";
import { useRouteSimulation } from "./use-route-simulation";

type DialogProps = {
  rules: Route[];
  channelName: (id: string) => string;
  templateName: (id: string) => string;
};

export function RouteTestDialog(props: DialogProps) {
  useLocale();
  const { rules } = props;
  const [draft, setDraft] = React.useState<SimulationDraft>(() =>
    toForm(sample),
  );
  const simulation = useRouteSimulation(routeAPI.testMatch);
  const { clear } = simulation;
  React.useEffect(clear, [rules, clear]);
  return (
    <Dialog
      onOpenChange={(open) => {
        if (!open) clear();
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline">
          <FlaskConical />
          {tr("routes.simulateRouting")}
        </Button>
      </DialogTrigger>
      <DialogContent className="flex h-[min(90dvh,48rem)] max-w-2xl flex-col gap-4 overflow-hidden">
        <DialogHeader>
          <DialogTitle>{tr("routes.simulateRouting")}</DialogTitle>
          <DialogDescription>
            {tr("routes.checkActiveRulesByPriorityWith")}
          </DialogDescription>
        </DialogHeader>
        <ErrorAlert message={simulation.error?.message} />
        <SimulationEditor
          rules={rules}
          draft={draft}
          setDraft={setDraft}
          simulation={simulation}
          results={(result, message) => (
            <ListResults {...props} message={message} result={result} />
          )}
        />
      </DialogContent>
    </Dialog>
  );
}

function ListResults({
  rules,
  channelName,
  templateName,
  message,
  result,
}: DialogProps & {
  message: SimulationMessage;
  result: RoutePreview;
}) {
  useLocale();
  const byId = new Map(rules.map((r) => [r.id, r]));
  return (
    <div className="space-y-3 text-sm">
      <p className="rounded-md bg-muted p-2 font-medium tabular-nums">
        {tr("routes.matches")} {result.matched_ids.length}{" "}
        {tr("routes.rulesExpectedDeliveries")} {result.targets?.length ?? 0}{" "}
        {tr("routes.targets")}
      </p>
      {result.rules.length === 0 && <p>{tr("routes.noEnabledRules")}</p>}
      <ol className="divide-y">
        {result.rules.map((rule, index) => {
          const source = byId.get(rule.rule_id);
          return (
            <li key={rule.rule_id} className="space-y-1 py-2">
              <div className="flex flex-wrap items-center gap-2">
                <span>
                  {index + 1}. {rule.name}
                </span>
                <Badge variant={rule.matched ? "success" : "neutral"}>
                  {rule.matched ? tr("routes.matched") : tr("routes.unmatched")}
                </Badge>
                {rule.matched && source?.stop_on_match && (
                  <span className="text-xs">{tr("routes.stopAfterMatch")}</span>
                )}
              </div>
              <SimulationConditions
                rule={source}
                conditions={rule.conditions}
                message={message}
              />
            </li>
          );
        })}
      </ol>
      <h3 className="font-semibold">
        {tr("routes.finalDeliveryTargetsDeduplicated")}
      </h3>
      {result.targets?.length ? (
        result.targets.map((t) => (
          <p key={t.channel_id + ":" + t.template_id}>
            {channelName(t.channel_id)} · {templateName(t.template_id)} ·{" "}
            {t.delivery_mode === "digest"
              ? tr("audit.summary")
              : tr("routes.immediate")}
          </p>
        ))
      ) : (
        <p>{tr("routes.noAvailableDeliveryTargets")}</p>
      )}
    </div>
  );
}
