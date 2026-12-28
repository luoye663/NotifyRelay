import * as React from "react";
import { ChevronDown, Plus, RotateCcw, X } from "lucide-react";
import type { Route, RouteCondition, RoutePreview } from "@/api/routes";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/contexts/confirm";
import { conditionValue, fieldLabel, operationLabel } from "./route-conditions";
import type { useRouteSimulation } from "./use-route-simulation";
import {
  fieldReferences,
  messageValue,
  readMessage,
  ruleConditions,
  sample,
  toForm,
  type FormDraft,
  type MetadataRow,
  type Reference,
  type SimulationDraft,
  type SimulationMessage,
} from "./route-sample";

const levels = {
  debug: "调试",
  info: "信息",
  success: "成功",
  warning: "警告",
  error: "错误",
  critical: "严重",
};

const fields = [
  ["route_key", "路由键", "按业务或通知场景分流，例如 operations。"],
  ["level", "消息级别", "表示消息的重要程度。"],
  ["source", "消息来源", "产生消息的系统，例如 monitor 或 CI。"],
  ["tags", "标签", "用回车或逗号添加。「包含」会匹配完整标签。"],
  ["title", "消息标题", "通知标题，可用于匹配关键词。"],
  ["content", "消息正文", "通知的具体内容，可用于匹配文本。"],
] as const;
const sampleJSON = JSON.stringify(sample, null, 2);

function conditionText(c: RouteCondition) {
  return [fieldLabel(c.field), operationLabel(c.op), conditionValue(c.value)]
    .filter(Boolean)
    .join(" ");
}

function References({
  label,
  entries,
}: {
  label: string;
  entries?: Reference[];
}) {
  const [open, setOpen] = React.useState(false);
  if (!entries?.length) return null;
  return (
    <>
      <button
        type="button"
        className="ml-auto inline-flex cursor-pointer items-center gap-0.5 text-caption text-indigo-600 hover:underline dark:text-indigo-400"
        aria-label={`${label}，${entries.length} 条规则引用`}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {entries.length} 条规则引用
        <ChevronDown className={open ? "size-3 rotate-180" : "size-3"} />
      </button>
      {open && (
        <ul className="max-h-40 w-full space-y-2 overflow-y-auto rounded-md bg-muted p-2 text-caption wrap-anywhere">
          {entries.map(({ name, conditions }, i) => (
            <li key={i}>
              <p className="font-medium">{name}</p>
              {conditions.map((c, j) => (
                <p className="text-muted-foreground" key={j}>
                  {c.group} · {conditionText(c)}
                </p>
              ))}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

type FieldsProps = { draft: FormDraft; change: (value: FormDraft) => void };

function Tags({ draft, change, id }: FieldsProps & { id: string }) {
  const tags = draft.message.tags ?? [];
  function update(next: string[], tag = "") {
    change({ ...draft, tag, message: { ...draft.message, tags: next } });
  }
  function add(text: string) {
    const parts = text.split(/[,，]/);
    const tag = parts.pop()!;
    update([...tags, ...parts.map((s) => s.trim()).filter(Boolean)], tag);
  }
  return (
    <div className="flex flex-wrap items-center gap-1 rounded-md border border-input bg-field p-1 shadow-2xs focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/15">
      {tags.map((tag, i) => (
        <span
          key={i}
          className="inline-flex max-w-full items-center gap-1 rounded bg-muted px-1.5 py-0.5 text-xs"
        >
          <span className="truncate" title={tag}>
            {tag}
          </span>
          <button
            type="button"
            className="cursor-pointer text-muted-foreground hover:text-foreground"
            aria-label={`移除标签 ${tag}`}
            onClick={() =>
              update(
                tags.filter((_, j) => j !== i),
                draft.tag,
              )
            }
          >
            <X className="size-3.5" />
          </button>
        </span>
      ))}
      <input
        id={id}
        aria-describedby={id + "-hint"}
        className="h-6 w-20 min-w-0 flex-1 px-1.5 text-label outline-none"
        placeholder="添加标签"
        value={draft.tag}
        onChange={(e) => {
          const value = e.target.value;
          if ((e.nativeEvent as InputEvent).isComposing || !/[,，]/.test(value))
            change({ ...draft, tag: value });
          else add(value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            add(draft.tag + ",");
          }
        }}
        onBlur={() => {
          if (draft.tag.trim()) add(draft.tag + ",");
        }}
      />
    </div>
  );
}

function Metadata({
  draft,
  change,
  paths,
  entries,
}: FieldsProps & { paths: string[]; entries?: Reference[] }) {
  const { rows } = draft;
  return (
    <div className="space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-label font-medium">自定义元数据</span>
        <code className="text-caption text-muted-foreground">metadata</code>
        <References label="自定义元数据" entries={entries} />
      </div>
      <details className="group space-y-2 text-caption">
        <summary className="flex cursor-pointer items-center gap-1 text-muted-foreground">
          <ChevronDown className="size-3.5 shrink-0 -rotate-90 group-open:rotate-0" />
          补充服务名称、区域等信息{rows && `（${rows.length} 项）`}
        </summary>
        {paths.length > 0 && (
          <p className="max-h-24 overflow-y-auto wrap-anywhere text-muted-foreground">
            规则引用的路径有 {paths.join("、")}
          </p>
        )}
        {rows ? (
          <>
            {rows.map(({ path, value }, i) => {
              const editable = typeof value === "string";
              const edit = (row: MetadataRow) => {
                change({
                  ...draft,
                  rows: rows.map((item, j) => (i === j ? row : item)),
                });
              };
              return (
                <div
                  key={i}
                  className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-center gap-1"
                >
                  <Input
                    aria-label={`元数据路径 ${i + 1}`}
                    className="h-8 px-2 font-mono text-xs"
                    placeholder="service.name"
                    value={path}
                    onChange={(e) => edit({ path: e.target.value, value })}
                  />
                  <Input
                    aria-label={`元数据值 ${i + 1}`}
                    className="h-8 px-2 text-xs read-only:bg-muted"
                    placeholder="例如 api"
                    value={editable ? value : JSON.stringify(value)}
                    readOnly={!editable}
                    onChange={(e) => edit({ path, value: e.target.value })}
                  />
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`删除元数据 ${i + 1}`}
                    onClick={() =>
                      change({ ...draft, rows: rows.filter((_, j) => j !== i) })
                    }
                  >
                    <X />
                  </Button>
                </div>
              );
            })}
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                change({ ...draft, rows: [...rows, { path: "", value: "" }] })
              }
            >
              <Plus /> 添加元数据
            </Button>
            <p className="text-muted-foreground">
              用点分隔路径，例如 service.name。数值、数组等请在 JSON 中编辑。
            </p>
          </>
        ) : (
          <p>当前键名含有点或空格，请在 JSON 中编辑元数据。</p>
        )}
      </details>
    </div>
  );
}

function Fields({ draft, change, rules }: FieldsProps & { rules: Route[] }) {
  const prefix = React.useId();
  const { fields: refs, paths } = React.useMemo(
    () => fieldReferences(rules),
    [rules],
  );
  const { message } = draft;
  return (
    <div className="grid min-w-0 gap-3 @min-[32rem]/simulation:grid-cols-2">
      {fields.map(([key, label, description]) => {
        const id = prefix + key;
        const attrs = {
          id,
          "aria-describedby": id + "-hint",
          value: message[key] ?? "",
          onChange: (
            e: React.ChangeEvent<
              HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement
            >,
          ) =>
            change({
              ...draft,
              message: { ...message, [key]: e.target.value },
            }),
        };
        return (
          <div className="min-w-0 space-y-1" key={key}>
            <div className="flex flex-wrap items-center gap-1.5">
              <label htmlFor={id} className="text-label font-medium">
                {label}
              </label>
              <code className="text-caption text-muted-foreground">{key}</code>
              <References entries={refs.get(key)} label={label} />
            </div>
            {key === "level" ? (
              <NativeSelect {...attrs} className="h-8 text-label">
                <option value="">未填写</option>
                {message.level && !Object.hasOwn(levels, message.level) && (
                  <option>{message.level}</option>
                )}
                {Object.entries(levels).map(([level, name]) => (
                  <option key={level} value={level}>
                    {level} · {name}
                  </option>
                ))}
              </NativeSelect>
            ) : key === "tags" ? (
              <Tags draft={draft} change={change} id={id} />
            ) : key === "content" ? (
              <Textarea {...attrs} className="min-h-16 text-label" />
            ) : (
              <Input {...attrs} className="h-8 text-label" />
            )}
            <p id={id + "-hint"} className="text-caption text-muted-foreground">
              {description}
            </p>
          </div>
        );
      })}
      <div className="col-span-full min-w-0">
        <Metadata
          draft={draft}
          change={change}
          entries={refs.get("metadata")}
          paths={paths}
        />
      </div>
    </div>
  );
}

export function SimulationEditor<T>({
  rules,
  draft,
  setDraft,
  simulation,
  disabled,
  results,
}: {
  rules: Route[];
  draft: SimulationDraft;
  setDraft: (draft: SimulationDraft) => void;
  simulation: ReturnType<typeof useRouteSimulation<T>>;
  disabled?: boolean;
  results: (result: T, message: SimulationMessage) => React.ReactNode;
}) {
  const confirm = useConfirm();
  const { busy, result, split } = simulation;
  const { message, error } = React.useMemo(() => readMessage(draft), [draft]);
  const json =
    draft.mode === "json" ? draft.text : JSON.stringify(message, null, 2);
  const modified =
    json !== sampleJSON ||
    (draft.mode === "form" && draft.rows?.some((row) => !row.path));
  const validation = error && (
    <p
      role="alert"
      className="max-h-16 overflow-y-auto text-xs wrap-anywhere text-destructive"
    >
      {error}
    </p>
  );
  function change(value: SimulationDraft) {
    setDraft(value);
    simulation.invalidate();
  }
  async function restore() {
    if (
      await confirm({
        title: "恢复示例消息？",
        description: "当前模拟消息将被示例覆盖，模拟结果会一并清除。",
        confirmText: "恢复示例",
      })
    ) {
      change(
        draft.mode === "form"
          ? toForm(sample)
          : { mode: "json", text: sampleJSON },
      );
    }
  }
  return (
    <section
      aria-label="模拟消息"
      className="@container/simulation flex min-h-0 flex-1 flex-col gap-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-1">
        <div
          role="group"
          aria-label="模拟消息输入方式"
          className="inline-flex rounded-lg border bg-muted/70 p-0.5"
        >
          {(["form", "json"] as const).map((mode) => (
            <button
              type="button"
              key={mode}
              aria-pressed={draft.mode === mode}
              className="cursor-pointer rounded-md px-3 py-1 text-xs font-medium text-muted-foreground hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50 aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-xs"
              disabled={!message && draft.mode !== mode}
              onClick={() => {
                if (message && mode !== draft.mode)
                  setDraft(
                    mode === "form"
                      ? toForm(message)
                      : { mode: "json", text: json },
                  );
              }}
            >
              {mode === "form" ? "表单" : "JSON"}
            </button>
          ))}
        </div>
        <Button
          variant="ghost"
          size="sm"
          disabled={!modified}
          onClick={restore}
        >
          <RotateCcw />
          恢复示例
        </Button>
      </div>
      <div
        className="-m-1 min-h-0 flex-1 overflow-y-auto overscroll-contain p-1"
        key={draft.mode}
      >
        {draft.mode === "form" ? (
          <Fields rules={rules} draft={draft} change={change} />
        ) : (
          <Textarea
            aria-label="模拟消息 JSON"
            aria-invalid={!!error}
            className="h-full min-h-0 resize-none overscroll-contain font-mono text-xs"
            spellCheck={false}
            value={draft.text}
            onChange={(e) => change({ mode: "json", text: e.target.value })}
          />
        )}
      </div>
      {split && (
        <section
          aria-label="模拟结果"
          aria-live="polite"
          className="min-h-0 flex-1 space-y-2 overflow-y-auto overscroll-contain border-t pt-3"
        >
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold">模拟结果</h3>
            <Button
              size="sm"
              variant="ghost"
              className="-my-1 -mr-2 h-7 px-2"
              disabled={busy}
              onClick={simulation.clear}
            >
              {result ? "清除结果" : "收起结果"}
            </Button>
          </div>
          {result && message ? (
            results(result, message)
          ) : (
            <p className="text-label text-muted-foreground">
              {busy ? "正在模拟…" : "消息已修改，请重新模拟"}
            </p>
          )}
          {validation}
        </section>
      )}
      <div className="shrink-0 space-y-2 border-t pt-3">
        {!split && validation}
        <div className="flex flex-wrap items-center justify-between gap-1">
          <span className="text-caption text-muted-foreground">
            不会发送真实通知
          </span>
          <Button
            size="sm"
            disabled={!message || busy || disabled}
            onClick={() => {
              if (!message) return;
              void simulation.run(message);
            }}
          >
            {busy ? "模拟中…" : "开始模拟"}
          </Button>
        </div>
      </div>
    </section>
  );
}

export function SimulationConditions({
  rule,
  conditions,
  message,
}: {
  rule?: Route;
  conditions?: RoutePreview["rules"][number]["conditions"];
  message: SimulationMessage;
}) {
  const expected = rule ? ruleConditions(rule) : [];
  return conditions?.map((condition, i) => {
    // 后端按全部、任一、均不满足的顺序返回判定。列表数据发生变化时避免拼上错误的期望值。
    const item = expected[i];
    const same = item?.field === condition.field && item.op === condition.op;
    return (
      <div key={i} className="space-y-0.5 py-1 text-caption wrap-anywhere">
        <p>
          {same
            ? item.group + " · " + conditionText(item)
            : conditionText(condition)}
        </p>
        <p className="text-muted-foreground">
          实际值 {messageValue(message, condition.field)} ·{" "}
          {condition.matched ? "符合" : "不符合"}
        </p>
      </div>
    );
  });
}
