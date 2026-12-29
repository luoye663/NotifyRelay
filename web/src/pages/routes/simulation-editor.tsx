import { groupLabel } from "./route-conditions";
import { useLocale, tr } from "@/i18n";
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
  get debug() {
    return tr("common.debug");
  },
  get info() {
    return tr("common.info");
  },
  get success() {
    return tr("common.success");
  },
  get warning() {
    return tr("common.warning");
  },
  get error() {
    return tr("routes.error");
  },
  get critical() {
    return tr("common.critical");
  },
};

const simulationFields = () =>
  [
    ["route_key", tr("common.routeKey"), tr("routes.routeByBusinessAreaOrUse")],
    ["level", tr("routes.messageLevel"), tr("routes.messageImportance")],
    [
      "source",
      tr("routes.messageSource"),
      tr("routes.systemGeneratingThisMessageEG"),
    ],
    ["tags", tr("messages.tags"), tr("routes.pressEnterOrCommaToAdd")],
    [
      "title",
      tr("routes.messageTitle"),
      tr("routes.notificationTitleForKeywordMatching"),
    ],
    [
      "content",
      tr("routes.messageBody"),
      tr("routes.notificationContentForTextMatching"),
    ],
  ] as const;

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
  useLocale();
  const [open, setOpen] = React.useState(false);
  if (!entries?.length) return null;
  return (
    <>
      <button
        type="button"
        className="ml-auto inline-flex cursor-pointer items-center gap-0.5 text-caption text-indigo-600 hover:underline dark:text-indigo-400"
        aria-label={tr("routes.referencedByRules", {
          value1: label,
          value2: entries.length,
        })}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {tr("routes.ruleReferences", { count: entries.length })}
        <ChevronDown className={open ? "size-3 rotate-180" : "size-3"} />
      </button>
      {open && (
        <ul className="max-h-40 w-full space-y-2 overflow-y-auto rounded-md bg-muted p-2 text-caption wrap-anywhere">
          {entries.map(({ name, conditions }, i) => (
            <li key={i}>
              <p className="font-medium">{name || tr("routes.untitledRule")}</p>
              {conditions.map((c, j) => (
                <p className="text-muted-foreground" key={j}>
                  {groupLabel(c.group)} · {conditionText(c)}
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
  useLocale();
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
            aria-label={tr("routes.removeTag", { value1: tag })}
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
        placeholder={tr("routes.addTag")}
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
  useLocale();
  const { rows } = draft;
  return (
    <div className="space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-label font-medium">
          {tr("routes.customMetadata")}
        </span>
        <code className="text-caption text-muted-foreground">metadata</code>
        <References label={tr("routes.customMetadata")} entries={entries} />
      </div>
      <details className="group space-y-2 text-caption">
        <summary className="flex cursor-pointer items-center gap-1 text-muted-foreground">
          <ChevronDown className="size-3.5 shrink-0 -rotate-90 group-open:rotate-0" />
          {tr("routes.addServiceNameRegionAndOther")}
          {rows && tr("routes.items", { value1: rows.length })}
        </summary>
        {paths.length > 0 && (
          <p className="max-h-24 overflow-y-auto wrap-anywhere text-muted-foreground">
            {tr("routes.pathsReferencedByRules")}{" "}
            {paths.join(tr("common.listSeparator"))}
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
                    aria-label={tr("routes.metadataPath2", { value1: i + 1 })}
                    className="h-8 px-2 font-mono text-xs"
                    placeholder="service.name"
                    value={path}
                    onChange={(e) => edit({ path: e.target.value, value })}
                  />
                  <Input
                    aria-label={tr("routes.metadataValue", { value1: i + 1 })}
                    className="h-8 px-2 text-xs read-only:bg-muted"
                    placeholder={tr("routes.eGApi")}
                    value={editable ? value : JSON.stringify(value)}
                    readOnly={!editable}
                    onChange={(e) => edit({ path, value: e.target.value })}
                  />
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={tr("routes.deleteMetadata", { value1: i + 1 })}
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
              <Plus /> {tr("routes.addMetadata")}
            </Button>
            <p className="text-muted-foreground">
              {tr("routes.separatePathSegmentsWithDotsE")}
            </p>
          </>
        ) : (
          <p>{tr("routes.keysContainDotsOrSpacesEdit")}</p>
        )}
      </details>
    </div>
  );
}

function Fields({ draft, change, rules }: FieldsProps & { rules: Route[] }) {
  useLocale();
  const prefix = React.useId();
  const { fields: refs, paths } = React.useMemo(
    () => fieldReferences(rules),
    [rules],
  );
  const { message } = draft;
  return (
    <div className="grid min-w-0 gap-3 @min-[32rem]/simulation:grid-cols-2">
      {simulationFields().map(([key, label, description]) => {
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
                <option value="">{tr("routes.notSet")}</option>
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
  useLocale();
  const confirm = useConfirm();
  const { busy, result, split } = simulation;
  const { message, error } = readMessage(draft);
  const json =
    draft.mode === "json" ? draft.text : JSON.stringify(message, null, 2);
  const sampleJSON = JSON.stringify(sample, null, 2);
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
        title: tr("routes.restoreSampleMessage"),
        description: tr("routes.theSampleWillReplaceTheCurrent"),
        confirmText: tr("routes.restoreSample"),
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
      aria-label={tr("routes.simulationMessage")}
      className="@container/simulation flex min-h-0 flex-1 flex-col gap-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-1">
        <div
          role="group"
          aria-label={tr("routes.simulationInputMode")}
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
              {mode === "form" ? tr("routes.form") : "JSON"}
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
          {tr("routes.restoreSample")}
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
            aria-label={tr("routes.simulationJson")}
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
          aria-label={tr("routes.simulationResults")}
          aria-live="polite"
          className="min-h-0 flex-1 space-y-2 overflow-y-auto overscroll-contain border-t pt-3"
        >
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold">
              {tr("routes.simulationResults")}
            </h3>
            <Button
              size="sm"
              variant="ghost"
              className="-my-1 -mr-2 h-7 px-2"
              disabled={busy}
              onClick={simulation.clear}
            >
              {result
                ? tr("routes.clearResults")
                : tr("routes.collapseResults")}
            </Button>
          </div>
          {result && message ? (
            results(result, message)
          ) : (
            <p className="text-label text-muted-foreground">
              {busy
                ? tr("routes.simulating")
                : tr("routes.messageChangedSimulateAgain")}
            </p>
          )}
          {validation}
        </section>
      )}
      <div className="shrink-0 space-y-2 border-t pt-3">
        {!split && validation}
        <div className="flex flex-wrap items-center justify-between gap-1">
          <span className="text-caption text-muted-foreground">
            {tr("routes.noNotificationsWillBeSent")}
          </span>
          <Button
            size="sm"
            disabled={!message || busy || disabled}
            onClick={() => {
              if (!message) return;
              void simulation.run(message);
            }}
          >
            {busy ? tr("routes.simulating2") : tr("routes.runSimulation")}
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
  useLocale();
  const expected = rule ? ruleConditions(rule) : [];
  return conditions?.map((condition, i) => {
    // 后端按全部、任一、均不满足的顺序返回判定。列表数据发生变化时避免拼上错误的期望值。
    const item = expected[i];
    const same = item?.field === condition.field && item.op === condition.op;
    return (
      <div key={i} className="space-y-0.5 py-1 text-caption wrap-anywhere">
        <p>
          {same
            ? groupLabel(item.group) + " · " + conditionText(item)
            : conditionText(condition)}
        </p>
        <p className="text-muted-foreground">
          {tr("routes.actualValue")} {messageValue(message, condition.field)} ·{" "}
          {condition.matched ? tr("routes.pass") : tr("routes.fail")}
        </p>
      </div>
    );
  });
}
