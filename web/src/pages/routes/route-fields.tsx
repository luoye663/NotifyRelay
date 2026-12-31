import { useLocale, tr } from "@/i18n";
import { Trash2 } from "lucide-react";
import type { ChannelSummary } from "@/api/channels";
import type { MessageTemplate } from "@/api/templates";
import type { RouteTarget } from "@/api/routes";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import { NativeSelect } from "@/components/ui/select";
import { cn } from "@/lib/utils";
import {
  conditionFields,
  conditionOperations,
  type ConditionDraft,
} from "./route-conditions";

export function ConditionInput({
  condition: c,
  onChange,
  onRemove,
}: {
  condition: ConditionDraft;
  onChange: (value: ConditionDraft) => void;
  onRemove: () => void;
}) {
  useLocale();
  const metadata = c.field.startsWith("metadata.");
  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="min-w-24 flex-1">
        <NativeSelect
          aria-label={tr("routes.field")}
          className="h-8 text-xs"
          value={metadata ? "metadata" : c.field}
          onChange={(e) =>
            onChange({
              ...c,
              field:
                e.target.value === "metadata" ? "metadata." : e.target.value,
            })
          }
        >
          {conditionFields().map(([val, label]) => (
            <option key={val} value={val}>
              {label}
            </option>
          ))}
        </NativeSelect>
      </div>
      <div className="min-w-24 flex-1">
        <NativeSelect
          aria-label={tr("routes.operator")}
          className="h-8 text-xs"
          value={c.op}
          onChange={(e) => onChange({ ...c, op: e.target.value })}
        >
          {conditionOperations().map(([val, label]) => (
            <option key={val} value={val}>
              {label}
            </option>
          ))}
        </NativeSelect>
      </div>
      {metadata && (
        <Input
          aria-label={tr("routes.metadataPath")}
          className="h-8 min-w-36 flex-1 font-mono text-xs"
          placeholder="metadata.service.name"
          value={c.field}
          onChange={(e) => onChange({ ...c, field: e.target.value })}
        />
      )}
      {c.op !== "exists" && (
        <Input
          aria-label={tr("routes.value")}
          className="h-8 min-w-32 flex-1 font-mono text-xs"
          placeholder={
            ["in", "not_in"].includes(c.op)
              ? tr("common.separateWithCommas")
              : tr("routes.value")
          }
          value={c.value}
          onChange={(e) => onChange({ ...c, value: e.target.value })}
        />
      )}
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={tr("routes.deleteCondition")}
        onClick={onRemove}
      >
        <Trash2 />
      </Button>
    </div>
  );
}

export function TargetFields({
  target,
  idx,
  channelsById,
  templates,
  locked,
  updateTarget,
}: {
  target: RouteTarget;
  idx: number;
  channelsById: Map<string, ChannelSummary>;
  templates: MessageTemplate[];
  locked?: boolean;
  updateTarget: (patch: Partial<RouteTarget>) => void;
}) {
  useLocale();
  const templatesFor = (target: RouteTarget) => {
    const ch = channelsById.get(target.channel_id);
    return templates.filter(
      (t) =>
        (!ch || t.provider_type === ch.provider_type) &&
        (!t.archived_at || t.id === target.template_id) &&
        (t.enabled || t.id === target.template_id),
    );
  };

  return (
    <>
      <div
        className={cn("grid grid-cols-1 gap-3", !locked && "sm:grid-cols-2")}
      >
        {!locked && (
          <div className="min-w-0 space-y-1">
            <Label htmlFor={`route-channel-${idx}`}>
              {tr("routes.channel")}
            </Label>
            <NativeSelect
              id={`route-channel-${idx}`}
              className="min-w-0"
              value={target.channel_id}
              onChange={(e) =>
                updateTarget({
                  channel_id: e.target.value,
                  unavailable_reason: undefined,
                  template_id:
                    templates.find((t) => t.id === target.template_id)
                      ?.provider_type ===
                    channelsById.get(e.target.value)?.provider_type
                      ? target.template_id
                      : "",
                })
              }
            >
              <option value="">{tr("routes.selectChannel")}</option>
              {Array.from(channelsById.values(), (ch) => (
                <option key={ch.id} value={ch.id}>
                  {ch.name}
                  {ch.short_id ? ` · ${ch.short_id}` : ""}
                  {ch.archived_at ? tr("routes.archived") : ""}
                </option>
              ))}
            </NativeSelect>
          </div>
        )}

        <div className="space-y-1">
          <Label htmlFor={`route-template-${idx}`}>
            {tr("routes.template")}
          </Label>
          <NativeSelect
            id={`route-template-${idx}`}
            value={target.template_id}
            onChange={(e) =>
              updateTarget({
                template_id: e.target.value,
                unavailable_reason: undefined,
              })
            }
          >
            <option value="">{tr("routes.chooseTemplate")}</option>
            {templatesFor(target).map((tpl) => (
              <option key={tpl.id} value={tpl.id}>
                {tpl.name}
              </option>
            ))}
          </NativeSelect>
        </div>

        <div className="space-y-1">
          <Label htmlFor={`route-delivery_mode-${idx}`}>
            {tr("routes.deliveryMode")}
          </Label>
          <NativeSelect
            id={`route-delivery_mode-${idx}`}
            value={target.delivery_mode}
            onChange={(e) => {
              const modeVal = e.target.value as "immediate" | "digest";
              updateTarget(
                modeVal === "digest"
                  ? {
                      delivery_mode: modeVal,
                      aggregate_window_ms: target.aggregate_window_ms ?? 60000,
                      aggregate_max_items: target.aggregate_max_items ?? 100,
                      aggregate_overflow:
                        target.aggregate_overflow ?? "count_only",
                    }
                  : { delivery_mode: modeVal },
              );
            }}
          >
            <option value="immediate">{tr("routes.immediateDelivery")}</option>
            <option value="digest">{tr("dashboard.digestDeliveries")}</option>
          </NativeSelect>
        </div>

        <div className="grid grid-cols-2 gap-2">
          <div className="space-y-1">
            <Label htmlFor={`route-delivery_priority-${idx}`}>
              {tr("routes.priority")}
            </Label>
            <Input
              id={`route-delivery_priority-${idx}`}
              type="number"
              className="tabular-nums"
              value={target.delivery_priority}
              onChange={(e) =>
                updateTarget({
                  delivery_priority: Number(e.target.value),
                })
              }
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor={`route-max_attempts_override-${idx}`}>
              {tr("routes.maxRetries")}
            </Label>
            <Input
              id={`route-max_attempts_override-${idx}`}
              type="number"
              min={1}
              max={32}
              placeholder={tr("routes.default")}
              className="tabular-nums"
              value={target.max_attempts_override ?? ""}
              onChange={(e) =>
                updateTarget({
                  max_attempts_override: e.target.value
                    ? Number(e.target.value)
                    : undefined,
                })
              }
            />
          </div>
        </div>
      </div>

      <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
        <Checkbox
          checked={target.enabled}
          onCheckedChange={(c) => updateTarget({ enabled: c === true })}
        />
        {tr("routes.enableTarget")}
      </label>

      {target.delivery_mode === "digest" && (
        <div
          className={cn(
            "grid grid-cols-1 gap-3 border-t border-border pt-3",
            !locked && "sm:grid-cols-2",
          )}
        >
          <div className="space-y-1">
            <Label htmlFor={`route-aggregate_window_ms-${idx}`}>
              {tr("routes.windowMs")}
            </Label>
            <Input
              id={`route-aggregate_window_ms-${idx}`}
              type="number"
              min={1000}
              max={3600000}
              className="tabular-nums"
              value={target.aggregate_window_ms ?? 60000}
              onChange={(e) =>
                updateTarget({
                  aggregate_window_ms: Number(e.target.value),
                })
              }
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor={`route-aggregate_max_items-${idx}`}>
              {tr("routes.maxItems")}
            </Label>
            <Input
              id={`route-aggregate_max_items-${idx}`}
              type="number"
              min={1}
              max={1000}
              className="tabular-nums"
              value={target.aggregate_max_items ?? 100}
              onChange={(e) =>
                updateTarget({
                  aggregate_max_items: Number(e.target.value),
                })
              }
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor={`route-aggregate_key_template-${idx}`}>
              {tr("routes.aggregationKeyTemplate")}
            </Label>
            <Input
              id={`route-aggregate_key_template-${idx}`}
              className="font-mono text-xs"
              placeholder="{{ .RouteKey }}"
              value={target.aggregate_key_template ?? ""}
              onChange={(e) =>
                updateTarget({
                  aggregate_key_template: e.target.value,
                })
              }
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor={`route-aggregate_overflow-${idx}`}>
              {tr("routes.overflowPolicy")}
            </Label>
            <NativeSelect
              id={`route-aggregate_overflow-${idx}`}
              value={target.aggregate_overflow ?? "count_only"}
              onChange={(e) =>
                updateTarget({
                  aggregate_overflow: e.target.value as
                    "count_only" | "drop_oldest_sample",
                })
              }
            >
              <option value="count_only">{tr("routes.countOnly")}</option>
              <option value="drop_oldest_sample">
                {tr("routes.dropOldestSample")}
              </option>
            </NativeSelect>
          </div>
        </div>
      )}
    </>
  );
}
