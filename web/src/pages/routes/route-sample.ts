import { tr } from "@/i18n";
import type { Route, RouteCondition } from "@/api/routes";
import { matchGroups, type MatchGroup } from "./route-conditions";

const textFields = [
  "route_key",
  "level",
  "source",
  "title",
  "content",
  "url",
  "content_format",
] as const;
export type SimulationMessage = Partial<
  Record<(typeof textFields)[number], string>
> & {
  tags?: string[];
  metadata?: Record<string, unknown>;
};

export const sample: SimulationMessage = {
  get title() {
    return tr("routes.serviceAlert");
  },
  get content() {
    return tr("routes.requestLatencyExceededThreshold");
  },
  level: "warning",
  source: "monitor",
  route_key: "operations",
  tags: ["prod"],
  metadata: { region: "cn" },
};

export type MetadataRow = { path: string; value: unknown };
export type FormDraft = {
  mode: "form";
  message: SimulationMessage;
  rows: MetadataRow[] | null;
  tag: string;
};
export type SimulationDraft = FormDraft | { mode: "json"; text: string };

function object(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

export function toForm(message: SimulationMessage): FormDraft {
  const rows: MetadataRow[] = [];
  function visit(data: Record<string, unknown>, prefix = ""): boolean {
    for (const [key, value] of Object.entries(data)) {
      // 含点的原始键无法与分层路径区分，保留整个对象交给 JSON 模式编辑。
      if (!key || key.includes(".") || key.trim() !== key) return false;
      const path = prefix + key;
      if (object(value) && Object.keys(value).length) {
        if (!visit(value, path + ".")) return false;
      } else rows.push({ path, value });
    }
    return true;
  }
  return {
    mode: "form",
    message,
    tag: "",
    rows: visit(message.metadata ?? {}) ? rows : null,
  };
}

type Parsed =
  | { message: SimulationMessage; error?: never }
  | { message?: never; error: string };

function parseJSON(text: string): Parsed {
  let value: unknown;
  try {
    value = JSON.parse(text, (_, v: unknown) => {
      if (
        typeof v === "number" &&
        (!Number.isFinite(v) ||
          (Number.isInteger(v) && !Number.isSafeInteger(v)))
      )
        throw new RangeError();
      return v;
    });
  } catch (e) {
    return {
      error:
        e instanceof RangeError
          ? tr("routes.numberOutsideTheSafeRangeUse")
          : tr("routes.invalidJsonCheckQuotesCommasAnd"),
    };
  }
  if (!object(value))
    return { error: tr("routes.enterASingleJsonMessageObject") };
  for (const [key, field] of Object.entries(value)) {
    if (key === "tags") {
      if (
        !Array.isArray(field) ||
        !field.every((tag) => typeof tag === "string")
      )
        return {
          error: tr("routes.enterTagsAsAStringArray"),
        };
    } else if (key === "metadata") {
      if (!object(field))
        return { error: tr("routes.enterMetadataAsAJsonObject") };
    } else if (!textFields.some((name) => name === key)) {
      return {
        error: tr("routes.routeSimulationDoesNotSupportField", { value1: key }),
      };
    } else if (typeof field !== "string")
      return { error: tr("routes.fieldMustBeAString", { value1: key }) };
  }
  return { message: value };
}

export function readMessage(draft: SimulationDraft): Parsed {
  if (draft.mode === "json") return parseJSON(draft.text);
  const message = { ...draft.message };
  if (draft.tag.trim())
    message.tags = [...(message.tags ?? []), draft.tag.trim()];
  if (!draft.rows) return { message };

  // 路径来自用户输入。新建无原型对象，不沿继承属性写入，也不覆盖同名叶子或父路径。
  const metadata: Record<string, unknown> = Object.create(null);
  const leaves = new Set<string>();
  for (const { path, value } of draft.rows) {
    if (!path.trim() && value === "") continue;
    const parts = path.split(".").map((part) => part.trim());
    if (parts.some((part) => !part))
      return { error: tr("routes.enterACompleteMetadataPathE") };
    let current = metadata;
    let name = "";
    for (const [i, key] of parts.entries()) {
      name = name ? name + "." + key : key;
      if (
        leaves.has(name) ||
        (i === parts.length - 1 && Object.hasOwn(current, key))
      )
        return {
          error: tr("routes.pathIsDuplicatedOrConflictsWith", { value1: name }),
        };
      if (i === parts.length - 1) {
        current[key] = value;
        leaves.add(name);
      } else {
        current[key] ??= Object.create(null);
        current = current[key] as Record<string, unknown>;
      }
    }
  }
  if (leaves.size || message.metadata) message.metadata = metadata;
  return { message };
}

export function messageValue(message: SimulationMessage, field: string) {
  let value: unknown = message;
  for (const part of field.split(".")) {
    if (!object(value) || !Object.hasOwn(value, part))
      return tr("routes.notSet");
    value = value[part];
  }
  if (typeof value === "string") return value || tr("routes.emptyString");
  return JSON.stringify(value);
}

export function ruleConditions(rule: Route) {
  return matchGroups.flatMap((group) =>
    (rule.match[group] ?? []).map((condition) => ({
      ...condition,
      group,
    })),
  );
}

export type Reference = {
  name: string;
  conditions: (RouteCondition & { group: MatchGroup })[];
};
export function fieldReferences(rules: Route[]) {
  const fields = new Map<string, Reference[]>();
  const paths = new Set<string>();
  for (const rule of rules) {
    if (!rule.enabled) continue;
    // 一条规则在不同条件组里多次读取同一字段，只计一次引用，保留所有条件。
    const local = new Map<string, Reference>();
    for (const condition of ruleConditions(rule)) {
      const [field, ...path] = condition.field.split(".");
      if (field === "metadata" && path.length && path.every(Boolean))
        paths.add(path.join("."));
      let entry = local.get(field);
      if (!entry) {
        entry = { name: rule.name, conditions: [] };
        local.set(field, entry);
        if (!fields.has(field)) fields.set(field, []);
        fields.get(field)!.push(entry);
      }
      entry.conditions.push(condition);
    }
  }
  return { fields, paths: [...paths] };
}
