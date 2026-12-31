import { tr } from "@/i18n";
import type { RouteCondition } from "@/api/routes";
export type MatchGroup = (typeof matchGroups)[number];

export interface ConditionDraft {
  field: string;
  op: string;
  value: string;
}

const fieldKeys = [
  ["route_key", "common.routeKey"],
  ["level", "common.level"],
  ["source", "common.source"],
  ["title", "routes.title"],
  ["content", "routes.content"],
  ["tags", "messages.tags"],
  ["metadata", "routes.metadataField"],
] as const;

const operationKeys = [
  ["eq", "routes.equals"],
  ["neq", "routes.doesNotEqual"],
  ["in", "routes.isOneOf"],
  ["not_in", "routes.isNotOneOf"],
  ["contains", "routes.contains"],
  ["prefix", "routes.startsWith"],
  ["suffix", "routes.endsWith"],
  ["glob", "routes.wildcard"],
  ["regex", "routes.regex"],
  ["exists", "routes.exists"],
] as const;

export const conditionFields = () =>
  fieldKeys.map(([value, key]) => [value, tr(key)] as const);
export const conditionOperations = () =>
  operationKeys.map(([value, key]) => [value, tr(key)] as const);
export const matchGroups = ["all", "any", "none"] as const;
export const groupLabel = (group: MatchGroup) =>
  tr(
    {
      all: "routes.matchAll",
      any: "routes.matchAny",
      none: "routes.matchNone",
    }[group],
  );
export const conditionGroups = (): Array<[MatchGroup, string, string]> => [
  ["all", groupLabel("all"), tr("routes.everyConditionInThisGroupMust")],
  ["any", groupLabel("any"), tr("routes.ifConditionsExistAtLeastOne")],
  [
    "none",
    groupLabel("none"),
    tr("routes.excludeMessagesThatMatchAnyCondition"),
  ],
];

export function conditionValue(value: RouteCondition["value"]) {
  return Array.isArray(value) ? value.join(", ") : (value ?? "");
}

export function conditionFromAPI(c: RouteCondition): ConditionDraft {
  return {
    field: c.field,
    op: c.op,
    value: conditionValue(c.value),
  };
}

export function conditionPayload(c: ConditionDraft): RouteCondition {
  const res: RouteCondition = { field: c.field.trim(), op: c.op };
  if (c.op === "exists") return res;
  res.value = ["in", "not_in"].includes(c.op)
    ? c.value
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean)
    : c.value;
  return res;
}

export function fieldLabel(field: string) {
  if (field.startsWith("metadata."))
    return tr("routes.metadata", { value1: field });
  const key = fieldKeys.find(([val]) => val === field)?.[1];
  return key ? tr(key) : field;
}

export function operationLabel(op: string) {
  const key = operationKeys.find(([val]) => val === op)?.[1];
  return key ? tr(key) : op;
}
