import type { RouteCondition } from "@/api/routes";
export type MatchGroup = "all" | "any" | "none";

export interface ConditionDraft {
  field: string;
  op: string;
  value: string;
}

export const CONDITION_FIELDS = [
  ["route_key", "路由键"],
  ["level", "级别"],
  ["source", "来源"],
  ["title", "标题"],
  ["content", "内容"],
  ["tags", "标签"],
  ["metadata", "元数据字段"],
] as const;

export const OPERATIONS = [
  ["eq", "等于"],
  ["neq", "不等于"],
  ["in", "属于任一值"],
  ["not_in", "不属于任一值"],
  ["contains", "包含"],
  ["prefix", "开头是"],
  ["suffix", "结尾是"],
  ["glob", "通配匹配"],
  ["regex", "正则匹配"],
  ["exists", "字段存在"],
] as const;

export const GROUPS: Array<[MatchGroup, string, string]> = [
  ["all", "全部满足", "这一组里的每个条件都必须匹配。"],
  ["any", "任一满足", "存在条件时，其中至少一个条件需要匹配。"],
  ["none", "均不满足", "这一组里的所有条件都不能匹配，可用于排除消息。"],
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
  if (field.startsWith("metadata.")) return `元数据 ${field}`;
  return CONDITION_FIELDS.find(([val]) => val === field)?.[1] ?? field;
}

export function operationLabel(op: string) {
  return OPERATIONS.find(([val]) => val === op)?.[1] ?? op;
}
