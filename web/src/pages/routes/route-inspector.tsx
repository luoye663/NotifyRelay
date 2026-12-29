import { useLocale, tr } from "@/i18n";
import {
  ArrowRight,
  Copy,
  Split,
  ExternalLink,
  Plus,
  Trash2,
  Unlink,
  X,
} from "lucide-react";
import type { Route, RouteCondition, RouteTarget } from "@/api/routes";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { ConditionInput, TargetFields } from "./route-fields";
import { conditionFromAPI, conditionGroups } from "./route-conditions";
import { edgeID, reconnect } from "./route-layout";
import { deliveryLabel, targetStatus } from "./route-labels";
import type { WorkspaceProps } from "./route-workspace";

function RuleFields({
  rule,
  update,
}: {
  rule: Route;
  update: (patch: Partial<Route>) => void;
}) {
  useLocale();
  return (
    <>
      <div className="space-y-1.5">
        <Label htmlFor="canvas-rule-name">{tr("routes.ruleName")}</Label>
        <Input
          id="canvas-rule-name"
          maxLength={128}
          value={rule.name}
          onChange={(e) => update({ name: e.target.value })}
        />
      </div>
      <label className="flex items-center justify-between">
        {tr("routes.enableRule")}
        <Switch
          checked={rule.enabled}
          onCheckedChange={(enabled) => update({ enabled })}
        />
      </label>
      <label className="flex items-center justify-between">
        {tr("routes.stopAfterMatch")}
        <Switch
          checked={rule.stop_on_match}
          onCheckedChange={(stop_on_match) => update({ stop_on_match })}
        />
      </label>
      <div className="space-y-2 border-t pt-4">
        <h4 className="font-semibold">{tr("routes.conditions")}</h4>
        {!conditionGroups().some(([key]) => rule.match[key]?.length) && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            {tr("routes.noConditionsMatchesAllMessagesWhen")}
          </p>
        )}
        {conditionGroups().map(([key, title, desc]) => {
          const conditions = rule.match[key] ?? [];
          const change = (next: RouteCondition[]) =>
            update({ match: { ...rule.match, [key]: next } });
          return (
            <div key={key} className="space-y-2">
              <div className="flex items-center justify-between">
                <span title={desc}>{title}</span>
                <Button
                  size="sm"
                  variant="ghost"
                  aria-label={tr("routes.addCondition") + title}
                  onClick={() =>
                    change([
                      ...conditions,
                      { field: "route_key", op: "eq", value: "" },
                    ])
                  }
                >
                  <Plus />
                  {tr("routes.condition")}
                </Button>
              </div>
              {conditions.map((c, i) => (
                <div key={i} className="rounded-md border bg-muted/40 p-2">
                  <ConditionInput
                    condition={conditionFromAPI(c)}
                    onChange={(value) =>
                      change(
                        conditions.map((old, j) =>
                          i === j
                            ? value.op === "exists"
                              ? { field: value.field, op: value.op }
                              : value
                            : old,
                        ),
                      )
                    }
                    onRemove={() =>
                      change(conditions.filter((_, j) => i !== j))
                    }
                  />
                </div>
              ))}
            </div>
          );
        })}
      </div>
    </>
  );
}

export function Inspector({
  workspace: w,
  channelsById,
  locate,
  templates,
  onRemove,
  copy,
  split,
}: WorkspaceProps & {
  onRemove: () => void;
  locate: (id: string) => void;
  copy: (id: string) => void;
  split: (id: string) => void;
}) {
  useLocale();
  const focused = w.focus ?? "";
  const channel = channelsById.get(w.instances[focused]);
  const ruleIndex = w.items.findIndex(
    (r) => r.id === w.focus || r.targets?.some((t) => edgeID(t) === w.focus),
  );
  const rule = w.items[ruleIndex];
  const index = rule?.targets?.findIndex((t) => edgeID(t) === w.focus) ?? -1;
  const target = rule?.targets?.[index];
  const destinationNode = target ? w.bindings[target.id!] : focused;
  const siblings = w.groups.get(target?.channel_id ?? channel?.id ?? "") ?? [];
  const destination = target && channelsById.get(target.channel_id);
  if (!rule && !channel) return null;
  const update = (patch: Partial<Route>) =>
    w.edit(ruleIndex, { ...rule, ...patch });
  const links = w.items.flatMap((r) =>
    (r.targets ?? []).flatMap((t) =>
      (channel ? w.bindings[t.id!] === focused : r === rule) ? [{ r, t }] : [],
    ),
  );
  const shared = new Set(links.map(({ r }) => r.id)).size > 1;
  return (
    <aside
      key={w.focus}
      aria-label={tr("routes.propertiesPanel")}
      className="min-h-0 shrink-0 space-y-4 overflow-y-auto border-t bg-card p-4 text-label @min-[46rem]/editor:w-72 @min-[46rem]/editor:border-t-0 @min-[46rem]/editor:border-l @max-[46rem]/editor:max-h-[45%]"
    >
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold">
          {target
            ? tr("routes.deliverySettings")
            : channel
              ? tr("routes.channelProperties")
              : tr("routes.ruleProperties")}
        </h3>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={tr("routes.closeProperties")}
          onClick={() => w.select(undefined)}
        >
          <X />
        </Button>
      </div>
      {target ? (
        <>
          <div className="flex items-center gap-2 rounded-md bg-muted p-2 text-xs font-medium">
            <button
              className="min-w-0 cursor-pointer truncate hover:underline"
              onClick={() => locate(rule.id!)}
            >
              {rule.name}
            </button>
            <ArrowRight className="size-3.5 shrink-0" />
            <button
              className="min-w-0 cursor-pointer truncate hover:underline"
              onClick={() => locate(destinationNode)}
            >
              {destination?.name ?? tr("routes.unknownChannel")}
            </button>
          </div>
          {siblings.length > 1 && (
            <div className="space-y-1.5">
              <Label htmlFor="route-instance">
                {tr("routes.connectToNode")}
              </Label>
              <NativeSelect
                id="route-instance"
                value={destinationNode}
                onChange={(e) =>
                  w.commit(reconnect(w.draft, target, e.target.value))
                }
              >
                {siblings.map((id) => (
                  <option key={id} value={id}>
                    {w.nodeTitle(
                      id,
                      destination?.name ?? tr("routes.unknownChannel"),
                    )}
                  </option>
                ))}
              </NativeSelect>
              <p className="text-caption text-muted-foreground">
                {tr("routes.dragTheEndOfAConnection")}
              </p>
            </div>
          )}
          {!target.template_id && (
            <p className="text-xs text-amber-700 dark:text-amber-400">
              {tr("routes.chooseAnEnabledTemplateOfThe")}{" "}
              <a
                className="underline"
                href="/templates"
                target="_blank"
                rel="noreferrer"
              >
                {tr("common.templates")}
              </a>{" "}
              {tr("routes.thenRefreshTheLibrary")}
            </p>
          )}
          {target.unavailable_reason && (
            <p>{targetStatus(target.unavailable_reason)}</p>
          )}
          <TargetFields
            target={target}
            idx={index}
            channelsById={channelsById}
            templates={templates}
            locked
            updateTarget={(patch: Partial<RouteTarget>) =>
              update({
                targets: rule.targets?.map((t, i) =>
                  index === i ? { ...t, ...patch } : t,
                ),
              })
            }
          />
          <Button
            className="flex"
            size="sm"
            variant="destructive-outline"
            title={tr("routes.deleteConnectionDel")}
            onClick={onRemove}
          >
            <Unlink />
            {tr("routes.deleteConnection")}
          </Button>
        </>
      ) : (
        <>
          {channel ? (
            <div className="space-y-2">
              <p className="font-medium wrap-anywhere">
                {channel.name}
                {siblings.length > 1 && (
                  <span className="ml-2 text-xs text-muted-foreground">
                    {w.nodeLabels.get(focused)} / {siblings.length}
                  </span>
                )}
              </p>
              <p className="text-xs text-muted-foreground">
                {channel.provider_type} ·{" "}
                {channel.archived_at
                  ? tr("channels.archived")
                  : channel.enabled
                    ? tr("channels.enabled")
                    : tr("agents.disabled")}
              </p>
              {siblings.length > 1 && (
                <div className="space-y-1.5">
                  <Label htmlFor="locate-instance">
                    {tr("routes.locateNode")}
                  </Label>
                  <NativeSelect
                    id="locate-instance"
                    value={focused}
                    onChange={(e) => locate(e.target.value)}
                  >
                    {siblings.map((id) => (
                      <option key={id} value={id}>
                        {w.nodeLabels.get(id)}
                      </option>
                    ))}
                  </NativeSelect>
                </div>
              )}
              <div className="flex flex-wrap gap-2">
                {!channel.archived_at && (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => copy(focused)}
                  >
                    <Copy />
                    {tr("routes.duplicateNode")}
                  </Button>
                )}
                <Button asChild variant="outline" size="sm">
                  <a
                    target="_blank"
                    rel="noopener noreferrer"
                    href={`/channels?${channel.archived_at ? "detail" : "edit"}=${encodeURIComponent(channel.id)}`}
                  >
                    {channel.archived_at
                      ? tr("routes.viewDetails")
                      : tr("routes.configureChannel")}
                    <ExternalLink />
                  </a>
                </Button>
              </div>
              {shared && (
                <Button
                  className="w-full"
                  size="sm"
                  variant="secondary"
                  onClick={() => split(focused)}
                >
                  <Split />
                  {tr("routes.splitByRule")}
                </Button>
              )}
            </div>
          ) : (
            <RuleFields rule={rule} update={update} />
          )}
          <div className="space-y-1 border-t pt-4">
            <h4 className="mb-2 font-semibold">
              {channel ? tr("routes.relatedRules") : tr("routes.deliveryLinks")}
            </h4>
            {links.length === 0 && (
              <p className="text-xs text-muted-foreground">
                {tr("routes.dragFromTheRightPortOf")}
              </p>
            )}
            {links.map(({ r, t }) => (
              <button
                key={edgeID(t)}
                onClick={() => w.select(edgeID(t))}
                className="block w-full cursor-pointer rounded-md p-2 text-left text-xs hover:bg-accent"
              >
                <span className="block truncate font-medium">
                  {channel
                    ? r.name
                    : w.nodeTitle(
                        w.bindings[t.id!],
                        channelsById.get(t.channel_id)?.name ??
                          tr("routes.unknownChannel"),
                      )}{" "}
                  · {deliveryLabel(t)}
                </span>
                <span className="block truncate text-muted-foreground">
                  {templates.find((tpl) => tpl.id === t.template_id)?.name ??
                    tr("routes.needsSetup")}
                </span>
              </button>
            ))}
          </div>
          <Button
            size="sm"
            variant="destructive-outline"
            title={
              channel
                ? tr("routes.removeFromCanvasDel")
                : tr("routes.deleteRuleDel")
            }
            onClick={onRemove}
          >
            <Trash2 />
            {channel ? tr("routes.removeFromCanvas") : tr("routes.deleteRule")}
          </Button>
        </>
      )}
    </aside>
  );
}
