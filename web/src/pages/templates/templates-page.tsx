import { useCurrentView } from "@/hooks/use-current-view";
import { useDebouncedPreview } from "@/hooks/use-debounced-preview";
import { useProviders, useTemplates } from "@/i18n/metadata";
import { useLocale, tr } from "@/i18n";
import { useUnsavedChanges } from "@/hooks/use-unsaved-changes";
import * as React from "react";
import { useSearchParams } from "react-router";
import {
  Archive,
  ArrowLeft,
  Copy,
  Eye,
  FileText,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Save,
  Search,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { APIError } from "@/api/client";
import { listProviderTypes, type ProviderDefinition } from "@/api/providers";
import {
  templateAPI,
  type MessageTemplate,
  type TemplateDraft,
  type VariableDefinition,
} from "@/api/templates";
import { useConfirm } from "@/contexts/confirm";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ProviderOptions } from "@/components/shared/provider-options";
import { NativeSelect } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import {
  EmptyState,
  ListFeedback,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { LifecycleBadge } from "@/components/shared/status-badge";

type SampleMessage = {
  id: string;
  title: string;
  content: string;
  content_format: string;
  level: string;
  source: string;
  route_key: string;
  url: string;
  tags: string[];
  metadata: Record<string, unknown>;
  created_at: string;
  scheduled_at: string;
};

type TemplateSource = "custom" | "builtin";

const FORMAT_NAMES: Record<string, string> = {
  get text() {
    return tr("templates.plainText");
  },
  html: "HTML",
  markdown: "Markdown",
  markdown_v2: "MarkdownV2",
  json: "JSON",
  get post() {
    return tr("templates.feishuRichText");
  },
  get card() {
    return tr("templates.feishuCard");
  },
  get digest() {
    return tr("audit.summary");
  },
};

const LEVELS = ["debug", "info", "success", "warning", "error", "critical"];

function defaultSample(): SampleMessage {
  return {
    id: "preview-message",
    title: tr("templates.highDatabaseLatency"),
    content: tr("templates.pLatencyExceededMs"),
    content_format: "text",
    level: "warning",
    source: "monitoring",
    route_key: "ops",
    url: "https://example.invalid/incidents/42",
    tags: ["env:prod", "service:api"],
    metadata: { server: { name: "api-01" } },
    created_at: "2026-08-01T00:00:00Z",
    scheduled_at: "2026-08-01T00:00:00Z",
  };
}

function emptyDraft(providerType = "fake"): TemplateDraft {
  return {
    name: "",
    provider_type: providerType,
    format: "text",
    subject_template: "",
    title_template: "{{ .Title }}",
    body_template: "{{ .Content }}",
    extra_template_fields: {},
    variable_definitions: [],
    enabled: true,
  };
}

function zeroValue(type: VariableDefinition["type"]): unknown {
  if (type === "number") return 0;
  if (type === "boolean") return false;
  if (type === "json") return null;
  return "";
}

export function TemplatesPage() {
  useLocale();
  const [searchParams, setSearchParams] = useSearchParams();
  const isCurrent = useCurrentView();
  const confirm = useConfirm();

  const [templateData, setItems] = React.useState<MessageTemplate[]>([]);
  const items = useTemplates(templateData);
  const [providerData, setProviders] = React.useState<ProviderDefinition[]>([]);
  const providers = useProviders(providerData);
  const [providerFilter, setProviderFilter] = React.useState("");
  const [statusFilter, setStatusFilter] = React.useState<
    "active" | "archived" | "all"
  >("active");
  const [searchText, setSearchText] = React.useState("");
  const source: TemplateSource =
    searchParams.get("source") === "builtin" ? "builtin" : "custom";

  const [mode, setMode] = React.useState<"list" | "edit" | "builtin-preview">(
    "list",
  );
  const [mobilePane, setMobilePane] = React.useState<"edit" | "preview">(
    "edit",
  );
  const [editing, setEditing] = React.useState<MessageTemplate | null>(null);
  const [draft, setDraft] = React.useState<TemplateDraft>(emptyDraft());
  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");

  const [analysisRevision, retryAnalysis] = React.useReducer((v) => v + 1, 0);
  const [analyzeError, setAnalyzeError] = React.useState("");
  const [analyzing, setAnalyzing] = React.useState(false);
  const [sampleMode, setSampleMode] = React.useState<"form" | "json">("form");
  const [sample, setSample] = React.useState<SampleMessage>(defaultSample);
  const [sampleText, setSampleText] = React.useState(() =>
    JSON.stringify(defaultSample(), null, 2),
  );
  const [customJSONValues, setCustomJSONValues] = React.useState<
    Record<string, string>
  >({});
  const [defaultJSONValues, setDefaultJSONValues] = React.useState<
    Record<string, string>
  >({});

  const isBuiltinPreview = mode === "builtin-preview";
  const isWorkspace = mode !== "list";

  const providerTypes = React.useMemo(
    () =>
      providers.length
        ? providers
        : [...new Set(items.map((item) => item.provider_type))].map(
            (type) => ({ type, display_name: type }) as ProviderDefinition,
          ),
    [providers, items],
  );

  const supportedFormats = React.useMemo(() => {
    if (draft.provider_type === "digest") return ["digest"];
    const selectedProvider = providers.find(
      (item) => item.type === draft.provider_type,
    );
    const formats = selectedProvider?.supported_formats ?? ["text"];
    if (draft.provider_type === "feishu_robot") {
      return [...new Set([...formats, "post", "card"])];
    }
    if (draft.provider_type === "telegram" && formats.includes("markdown")) {
      return [...new Set([...formats, "markdown_v2"])];
    }
    return formats;
  }, [providers, draft.provider_type]);

  const loadControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const load = React.useCallback(async (background = false) => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    if (!background) setLoading(true);
    try {
      const [providerList, templateList] = await Promise.all([
        listProviderTypes(),
        templateAPI.list(controller.signal),
      ]);
      if (controller.signal.aborted) return;
      setLoadError("");
      setProviders(providerList);
      setItems(templateList);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setLoadError(
        reason instanceof Error
          ? reason.message
          : tr("templates.cannotLoadTemplates"),
      );
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  React.useEffect(() => {
    void load();
    return () => {
      loadControllerRef.current?.abort();
    };
  }, [load]);

  const setSource = (next: TemplateSource) => {
    const nextParams = new URLSearchParams(searchParams);
    nextParams.set("source", next);
    setSearchParams(nextParams, { replace: true });
  };

  const providerName = (type: string) =>
    providers.find((item) => item.type === type)?.display_name ?? type;

  const formatName = (format: string) => FORMAT_NAMES[format] ?? format;

  const visibleItems = React.useMemo(() => {
    const query = searchText.trim().toLowerCase();
    return items.filter((item) => {
      const sourceMatches =
        source === "builtin" ? item.is_builtin : !item.is_builtin;
      const statusMatches =
        source === "builtin" ||
        statusFilter === "all" ||
        (statusFilter === "archived" ? !!item.archived_at : !item.archived_at);
      return (
        sourceMatches &&
        statusMatches &&
        (!providerFilter || item.provider_type === providerFilter) &&
        (!query ||
          item.name.toLowerCase().includes(query) ||
          item.provider_type.toLowerCase().includes(query))
      );
    });
  }, [items, source, statusFilter, providerFilter, searchText]);

  const syncVariableValues = React.useCallback(
    (
      defs: VariableDefinition[],
      baseSample: SampleMessage,
      prevDefaultJSON: Record<string, string>,
    ) => {
      const nextMeta = { ...baseSample.metadata };
      const nextCustomJSON: Record<string, string> = {};
      const nextDefaultJSON = { ...prevDefaultJSON };
      for (const def of defs) {
        if (!(def.name in nextMeta)) {
          nextMeta[def.name] = def.has_default
            ? def.default
            : zeroValue(def.type);
        }
        if (def.type === "json") {
          // 切回表单时以刚刚编辑的样本为准，默认值仍属于模板。
          nextCustomJSON[def.name] = JSON.stringify(
            nextMeta[def.name] ?? null,
            null,
            2,
          );
          if (!(def.name in nextDefaultJSON)) {
            nextDefaultJSON[def.name] = JSON.stringify(
              def.default ?? null,
              null,
              2,
            );
          }
        }
      }
      return {
        nextSample: { ...baseSample, metadata: nextMeta },
        nextCustomJSON,
        nextDefaultJSON,
      };
    },
    [],
  );

  const { canDiscard } = useUnsavedChanges(mode === "edit", [
    draft,
    defaultJSONValues,
  ]);

  const openEditor = (
    item?: MessageTemplate,
    nextMode: "edit" | "builtin-preview" = "edit",
  ) => {
    setEditing(item ?? null);
    const defaultProvider = providers[0]?.type ?? "fake";
    const initialDraft: TemplateDraft = item
      ? {
          name: item.name,
          provider_type: item.provider_type,
          format: item.format,
          subject_template: item.subject_template,
          title_template: item.title_template,
          body_template: item.body_template,
          extra_template_fields: { ...item.extra_template_fields },
          variable_definitions: item.variable_definitions.map((v) => ({
            ...v,
          })),
          enabled: item.enabled,
        }
      : (() => {
          const d = emptyDraft(defaultProvider);
          const p = providers.find((x) => x.type === defaultProvider);
          if (p?.supported_formats?.[0]) d.format = p.supported_formats[0];
          return d;
        })();

    const freshSample = defaultSample();
    const { nextSample, nextCustomJSON, nextDefaultJSON } = syncVariableValues(
      initialDraft.variable_definitions,
      freshSample,
      {},
    );

    setDraft(initialDraft);
    setSample(nextSample);
    setSampleText(JSON.stringify(nextSample, null, 2));
    setCustomJSONValues(nextCustomJSON);
    setDefaultJSONValues(nextDefaultJSON);
    setSampleMode("form");
    setAnalyzeError("");
    setError("");
    setMobilePane("edit");
    setMode(nextMode);
  };

  // 只有模板源码参与变量识别，更新变量类型、样本或默认值不应触发重新分析。
  const {
    subject_template,
    title_template,
    body_template,
    extra_template_fields,
  } = draft;
  React.useLayoutEffect(() => {
    if (mode !== "edit") {
      setAnalyzing(false);
      setAnalyzeError("");
      return;
    }
    const controller = new AbortController();
    const { signal } = controller;
    setAnalyzing(true);
    setAnalyzeError("");
    const timer = window.setTimeout(async () => {
      try {
        const { variables } = await templateAPI.analyze(
          {
            subject_template,
            title_template,
            body_template,
            extra_template_fields,
          },
          signal,
        );
        if (signal.aborted) return;
        setDraft((prev) => {
          const current = new Map(
            prev.variable_definitions.map((v) => [v.name, v]),
          );
          const defs: VariableDefinition[] = variables.map(
            (name) =>
              current.get(name) ?? {
                name,
                type: "text",
                required: true,
                has_default: false,
              },
          );
          return { ...prev, variable_definitions: defs };
        });
        setSample((prev) => {
          const metadata = { ...prev.metadata };
          for (const name of variables) {
            if (!(name in metadata)) metadata[name] = "";
          }
          return { ...prev, metadata };
        });
      } catch (reason) {
        if (signal.aborted) return;
        setAnalyzeError(
          reason instanceof APIError && reason.status === 405
            ? tr("templates.restartNotifyrelayToLoadTheTemplate")
            : reason instanceof Error
              ? reason.message
              : tr("templates.cannotInspectTemplateVariables"),
        );
      } finally {
        if (!signal.aborted) setAnalyzing(false);
      }
    }, 280);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [
    mode,
    subject_template,
    title_template,
    body_template,
    extra_template_fields,
    analysisRevision,
  ]);

  const buildNormalizedPayload = React.useCallback((): {
    normalizedDraft: TemplateDraft;
    message: SampleMessage;
  } => {
    const nextMeta = { ...sample.metadata };
    const nextDefs = draft.variable_definitions.map((def) => {
      const copy = { ...def };
      if (copy.type === "json") {
        nextMeta[copy.name] = JSON.parse(
          customJSONValues[copy.name] || "null",
        ) as unknown;
        if (copy.has_default) {
          copy.default = JSON.parse(
            defaultJSONValues[copy.name] || "null",
          ) as unknown;
        }
      }
      if (!copy.has_default) delete copy.default;
      return copy;
    });

    let message: SampleMessage = { ...sample, metadata: nextMeta };
    if (sampleMode === "json") {
      const parsed = JSON.parse(sampleText) as SampleMessage;
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        throw new Error(tr("templates.sampleMessageMustBeAJson"));
      }
      if (!parsed.metadata || typeof parsed.metadata !== "object") {
        parsed.metadata = {};
      }
      message = parsed;
    }

    return {
      normalizedDraft: { ...draft, variable_definitions: nextDefs },
      message,
    };
  }, [
    draft,
    sample,
    sampleMode,
    sampleText,
    customJSONValues,
    defaultJSONValues,
  ]);

  const requestPreview = React.useCallback(
    (signal: AbortSignal) => {
      const { normalizedDraft, message } = buildNormalizedPayload();
      return templateAPI.preview(
        normalizedDraft.provider_type,
        normalizedDraft,
        message as unknown as Record<string, unknown>,
        signal,
      );
    },
    [buildNormalizedPayload],
  );

  const { preview, previewError, setPreviewError, previewLoading, refresh } =
    useDebouncedPreview(
      isWorkspace && !analyzing && !analyzeError ? requestPreview : null,
      450,
    );

  const switchSampleMode = (next: "form" | "json") => {
    if (next === sampleMode) return;
    if (next === "json") {
      try {
        const { message } = buildNormalizedPayload();
        setSampleText(JSON.stringify(message, null, 2));
        setPreviewError("");
      } catch {
        setPreviewError(tr("templates.invalidCustomJsonVariable"));
        return;
      }
    } else {
      try {
        const parsed = JSON.parse(sampleText) as SampleMessage;
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
          throw new Error(tr("templates.sampleMessageMustBeAJson"));
        }
        if (!parsed.metadata || typeof parsed.metadata !== "object") {
          parsed.metadata = {};
        }
        const { nextSample, nextCustomJSON, nextDefaultJSON } =
          syncVariableValues(
            draft.variable_definitions,
            parsed,
            defaultJSONValues,
          );
        setSample(nextSample);
        setCustomJSONValues(nextCustomJSON);
        setDefaultJSONValues(nextDefaultJSON);
        setPreviewError("");
      } catch (reason) {
        setPreviewError(
          reason instanceof Error
            ? reason.message
            : tr("templates.invalidSampleMessageJson"),
        );
        return;
      }
    }
    setSampleMode(next);
  };

  const handleSave = async () => {
    if (busy || analyzing) return;
    if (!draft.name.trim() || !draft.body_template) {
      setError(tr("templates.nameAndBodyTemplateAreRequired"));
      return;
    }
    if (analyzeError) {
      setError(tr("templates.fixVariableOrSyntaxErrorsFirst"));
      return;
    }
    let normalizedDraft: TemplateDraft;
    try {
      normalizedDraft = buildNormalizedPayload().normalizedDraft;
    } catch (reason) {
      setError(
        reason instanceof Error
          ? reason.message
          : tr("templates.invalidDefaultValue"),
      );
      return;
    }
    setBusy(true);
    setError("");
    try {
      if (editing) await templateAPI.update(editing.id, normalizedDraft);
      else await templateAPI.create(normalizedDraft);
      toast.success(
        editing
          ? tr("templates.templateUpdated")
          : tr("templates.templateCreated"),
      );
      setMode("list");
      await load(true);
    } catch (reason) {
      const msg =
        reason instanceof Error ? reason.message : tr("channels.saveFailed");
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const handleAction = async (
    item: MessageTemplate,
    name: "clone" | "archive",
  ) => {
    if (name === "archive") {
      const ok = await confirm({
        title: tr("templates.archiveTemplate"),
        description: tr("templates.archiveItWillNoLongerBe", {
          value1: item.name,
        }),
        confirmText: tr("channels.archive"),
        destructive: true,
      });
      if (!ok) return;
    }
    setBusy(true);
    setError("");
    try {
      const result = await templateAPI.action(item.id, name);
      toast.success(
        name === "clone"
          ? tr("templates.templateClonedYouCanEditThe")
          : tr("templates.templateArchived"),
      );
      if (name === "archive") setStatusFilter("archived");
      await load(true);
      if (name === "clone" && "id" in result && isCurrent()) {
        setSource("custom");
        openEditor(result, "edit");
      }
    } catch (reason) {
      const msg =
        reason instanceof Error
          ? reason.message
          : tr("channels.operationFailed");
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (item: MessageTemplate) => {
    if (!item.can_delete) return;
    const ok = await confirm({
      title: tr("templates.permanentlyDeleteTemplate"),
      description: tr("templates.permanentlyDeleteThisCannotBeUndone", {
        value1: item.name,
      }),
      confirmText: tr("templates.deletePermanently"),
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    setError("");
    try {
      await templateAPI.remove(item.id);
      toast.success(tr("templates.templateDeletedPermanently"));
      await load(true);
    } catch (reason) {
      const msg =
        reason instanceof Error ? reason.message : tr("routes.deleteFailed");
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const updateVariableDef = (
    name: string,
    updater: (def: VariableDefinition) => VariableDefinition,
  ) => {
    setDraft((prev) => ({
      ...prev,
      variable_definitions: prev.variable_definitions.map((d) =>
        d.name === name ? updater(d) : d,
      ),
    }));
  };

  const customCount = items.filter((i) => !i.is_builtin).length;
  const builtinCount = items.filter((i) => i.is_builtin).length;
  const noCustomTemplates = source === "custom" && customCount === 0;

  return (
    <section className="space-y-6">
      <PageHeader
        title={
          mode === "list"
            ? tr("common.templates")
            : mode === "builtin-preview"
              ? tr("templates.previewBuiltInTemplate")
              : editing
                ? tr("templates.editTemplate")
                : tr("templates.newTemplate")
        }
        description={
          mode === "list"
            ? tr("templates.templatesDefineTheTitleBodyAnd")
            : mode === "builtin-preview"
              ? tr("templates.reviewBuiltInTemplatesAndCheck")
              : tr("templates.editTheTemplateAndPreviewRendered")
        }
        actions={
          <>
            {mode !== "list" && (
              <Button
                variant="outline"
                disabled={busy}
                onClick={async () => {
                  if (!(await canDiscard())) return;
                  setMode("list");
                  setEditing(null);
                  setError("");
                  setPreviewError("");
                }}
              >
                <ArrowLeft />
                {tr("channels.backToList")}
              </Button>
            )}
            {mode === "edit" && (
              <Button
                disabled={analyzing || !!analyzeError}
                loading={busy}
                onClick={() => void handleSave()}
              >
                {!busy && <Save />}
                {busy ? tr("channels.saving") : tr("templates.saveTemplate")}
              </Button>
            )}
            {mode === "builtin-preview" && editing && (
              <Button
                disabled={busy}
                onClick={() => void handleAction(editing, "clone")}
              >
                <Copy />
                {tr("templates.cloneAndEdit")}
              </Button>
            )}
            {mode === "list" && (
              <Button
                disabled={busy}
                onClick={() => openEditor(undefined, "edit")}
              >
                <Plus />
                {tr("templates.newTemplate")}
              </Button>
            )}
          </>
        }
      />

      <ErrorAlert message={error} />

      {mode === "list" ? (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Tabs
              value={source}
              onValueChange={(v) => setSource(v as TemplateSource)}
            >
              <TabsList>
                <TabsTrigger value="custom">
                  {tr("templates.customTemplates")}
                  <span className="ml-1 text-caption tabular-nums">
                    {customCount}
                  </span>
                </TabsTrigger>
                <TabsTrigger value="builtin">
                  {tr("templates.builtInTemplates")}
                  <span className="ml-1 text-caption tabular-nums">
                    {builtinCount}
                  </span>
                </TabsTrigger>
              </TabsList>
            </Tabs>

            {source === "custom" && (
              <div className="inline-flex flex-wrap rounded-md border border-border bg-muted/60 p-0.5 text-xs">
                {(
                  [
                    ["active", tr("templates.unarchived")],
                    ["archived", tr("channels.archived")],
                    ["all", tr("common.all")],
                  ] as const
                ).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    aria-pressed={statusFilter === val}
                    onClick={() => setStatusFilter(val)}
                    className={cn(
                      "cursor-pointer rounded px-2.5 py-1 font-medium transition-colors",
                      statusFilter === val
                        ? "bg-card text-foreground shadow-2xs"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {label}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-card p-3">
            <div className="relative min-w-[220px] flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={searchText}
                placeholder={tr("templates.searchTemplateOrProvider")}
                className="pl-8"
                onChange={(e) => setSearchText(e.target.value)}
              />
            </div>
            <div className="w-48">
              <NativeSelect
                aria-label={tr("templates.filterProviders")}
                value={providerFilter}
                onChange={(e) => setProviderFilter(e.target.value)}
              >
                <option value="">{tr("templates.allProviders")}</option>
                <ProviderOptions providers={providerTypes} />
              </NativeSelect>
            </div>
            <span className="ml-auto text-xs text-muted-foreground tabular-nums">
              {tr("templates.templates", { count: visibleItems.length })}
            </span>
          </div>

          <ListFeedback
            loading={loading}
            error={loadError}
            empty={visibleItems.length === 0}
            onRetry={load}
          >
            <EmptyState
              icon={<FileText className="size-4" />}
              title={
                noCustomTemplates
                  ? tr("templates.noCustomTemplatesYet")
                  : tr("templates.noMatchingTemplates")
              }
              description={
                noCustomTemplates
                  ? tr("templates.createATemplateOrCloneAnd")
                  : tr("templates.tryClearingFilters")
              }
              action={
                noCustomTemplates ? (
                  <Button
                    size="sm"
                    disabled={busy}
                    onClick={() => openEditor(undefined, "edit")}
                  >
                    <Plus />
                    {tr("templates.newTemplate")}
                  </Button>
                ) : (
                  (searchText ||
                    providerFilter ||
                    (source === "custom" && statusFilter !== "all")) && (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        setProviderFilter("");
                        setSearchText("");
                        if (source === "custom") setStatusFilter("all");
                      }}
                    >
                      {tr("channels.clearFilters")}
                    </Button>
                  )
                )
              }
            />
          </ListFeedback>
          {visibleItems.length > 0 && (
            <div className="nr-list">
              <table className="w-full text-left text-sm">
                <thead>
                  <tr>
                    <th
                      data-cell="headline"
                      className="px-4 py-2.5 font-medium"
                    >
                      {tr("templates.template")}
                    </th>
                    <th
                      data-cell="provider"
                      className="px-4 py-2.5 font-medium"
                    >
                      {tr("templates.provider")}
                    </th>
                    <th data-cell="state" className="px-4 py-2.5 font-medium">
                      {tr("agents.status")}
                    </th>
                    <th
                      data-cell="refs"
                      className="px-4 py-2.5 text-right font-medium"
                    >
                      {tr("templates.references")}
                    </th>
                    <th
                      data-cell="actions"
                      className="px-4 py-2.5 text-right font-medium"
                    >
                      {tr("common.action")}
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {visibleItems.map((item) => {
                    const archived = Boolean(item.archived_at);
                    return (
                      <tr
                        key={item.id}
                        className={cn(
                          "transition-colors hover:bg-gray-50 dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045]",
                          archived && "bg-muted/40",
                        )}
                      >
                        <td data-cell="headline" className="px-4 py-3">
                          <p className="font-medium text-foreground">
                            {item.name}
                          </p>
                          <p className="mt-0.5 text-xs text-muted-foreground tabular-nums">
                            v{item.version} · {formatName(item.format)}
                          </p>
                        </td>
                        <td data-cell="provider" className="px-4 py-3">
                          <p className="text-xs font-medium text-foreground">
                            {providerName(item.provider_type)}
                          </p>
                          <p className="font-mono text-caption text-muted-foreground">
                            {item.provider_type}
                          </p>
                        </td>
                        <td data-cell="state" className="px-4 py-3">
                          <LifecycleBadge
                            state={
                              archived
                                ? "archived"
                                : item.enabled
                                  ? "enabled"
                                  : "disabled"
                            }
                            label={
                              archived
                                ? tr("channels.archived")
                                : item.enabled
                                  ? tr("channels.enabled")
                                  : tr("agents.disabled")
                            }
                          />
                        </td>
                        <td
                          data-cell="refs"
                          data-label={tr("templates.references")}
                          className="px-4 py-3 text-right text-xs text-muted-foreground tabular-nums"
                        >
                          {item.reference_count}
                        </td>
                        <td data-cell="actions" className="px-4 py-3">
                          <div className="flex items-center justify-end gap-1">
                            {item.is_builtin && (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                title={tr("templates.previewTemplate")}
                                aria-label={tr("templates.previewTemplate")}
                                disabled={busy}
                                onClick={() =>
                                  openEditor(item, "builtin-preview")
                                }
                              >
                                <Eye />
                              </Button>
                            )}
                            {!item.is_builtin && !archived && (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                title={tr("templates.editTemplate")}
                                aria-label={tr("templates.editTemplate")}
                                disabled={busy}
                                onClick={() => openEditor(item, "edit")}
                              >
                                <Pencil />
                              </Button>
                            )}
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title={tr("templates.cloneTemplate")}
                              aria-label={tr("templates.cloneTemplate")}
                              disabled={busy || archived}
                              onClick={() => void handleAction(item, "clone")}
                            >
                              <Copy />
                            </Button>
                            {!item.is_builtin && !archived && (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                title={tr("templates.archiveTemplate")}
                                aria-label={tr("templates.archiveTemplate")}
                                disabled={busy}
                                onClick={() =>
                                  void handleAction(item, "archive")
                                }
                              >
                                <Archive />
                              </Button>
                            )}
                            {!item.is_builtin && archived && (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="hover:text-rose-600 dark:hover:text-rose-400"
                                title={
                                  item.can_delete
                                    ? tr("templates.permanentlyDeleteTemplate")
                                    : tr(
                                        "templates.cannotDeleteReferencedByRoutesOr",
                                        {
                                          value1: item.deletion_reference_count,
                                        },
                                      )
                                }
                                aria-label={tr(
                                  "templates.permanentlyDeleteTemplate",
                                )}
                                disabled={busy || !item.can_delete}
                                onClick={() => void handleDelete(item)}
                              >
                                <Trash2 />
                              </Button>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          {/* Mobile pane toggle */}
          <div className="flex rounded-md border border-border bg-muted/60 p-0.5 text-xs lg:hidden">
            <button
              type="button"
              onClick={() => setMobilePane("edit")}
              className={cn(
                "flex-1 cursor-pointer rounded py-1.5 font-medium",
                mobilePane === "edit"
                  ? "bg-card text-foreground shadow-2xs"
                  : "text-muted-foreground",
              )}
            >
              {isBuiltinPreview
                ? tr("templates.templateDefinition")
                : tr("templates.editTemplate")}
            </button>
            <button
              type="button"
              onClick={() => setMobilePane("preview")}
              className={cn(
                "flex-1 cursor-pointer rounded py-1.5 font-medium",
                mobilePane === "preview"
                  ? "bg-card text-foreground shadow-2xs"
                  : "text-muted-foreground",
              )}
            >
              {tr("templates.livePreview")}
            </button>
          </div>

          <div
            inert={busy}
            aria-busy={busy}
            className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)]"
          >
            {/* Left pane: template form */}
            <div
              className={cn(
                "space-y-4",
                mobilePane !== "edit" && "hidden lg:block",
              )}
            >
              <Card>
                <CardHeader>
                  <CardTitle>{tr("templates.basics")}</CardTitle>
                  <CardDescription>
                    {tr("templates.providerAndFormatDetermineTheStructure")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <div className="space-y-1.5 sm:col-span-2">
                    <Label htmlFor="tpl-name">
                      {tr("templates.templateName")}
                    </Label>
                    <Input
                      id="tpl-name"
                      readOnly={isBuiltinPreview}
                      maxLength={128}
                      placeholder={tr("templates.eGProductionLatencyAlert")}
                      value={
                        isBuiltinPreview
                          ? (items.find((item) => item.id === editing?.id)
                              ?.name ?? draft.name)
                          : draft.name
                      }
                      onChange={(e) =>
                        setDraft((p) => ({ ...p, name: e.target.value }))
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="tpl-provider">
                      {tr("common.provider")}
                    </Label>
                    <NativeSelect
                      id="tpl-provider"
                      disabled={Boolean(editing) || isBuiltinPreview}
                      value={draft.provider_type}
                      onChange={(e) => {
                        const nextProvider = e.target.value;
                        const p = providers.find(
                          (x) => x.type === nextProvider,
                        );
                        const nextFormats =
                          nextProvider === "digest"
                            ? ["digest"]
                            : (p?.supported_formats ?? ["text"]);
                        setDraft((prev) => ({
                          ...prev,
                          provider_type: nextProvider,
                          extra_template_fields: {},
                          format: nextFormats.includes(prev.format)
                            ? prev.format
                            : (nextFormats[0] ?? "text"),
                        }));
                      }}
                    >
                      <ProviderOptions providers={providerTypes} />
                    </NativeSelect>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="tpl-format">
                      {tr("templates.messageFormat")}
                    </Label>
                    <NativeSelect
                      id="tpl-format"
                      disabled={Boolean(editing) || isBuiltinPreview}
                      value={draft.format}
                      onChange={(e) =>
                        setDraft((p) => ({ ...p, format: e.target.value }))
                      }
                    >
                      {supportedFormats.map((f) => (
                        <option key={f} value={f}>
                          {formatName(f)}
                        </option>
                      ))}
                    </NativeSelect>
                  </div>
                  <div className="flex items-center justify-between rounded-md border border-border bg-muted/30 px-3 py-2.5 sm:col-span-2">
                    <div>
                      <p className="text-xs font-medium text-foreground">
                        {tr("templates.enabled")}
                      </p>
                      <p className="text-caption text-muted-foreground">
                        {draft.enabled
                          ? tr("templates.availableForDeliveryAfterSaving")
                          : tr("templates.unavailableForDelivery")}
                      </p>
                    </div>
                    <Switch
                      checked={draft.enabled}
                      disabled={isBuiltinPreview}
                      onCheckedChange={(checked) =>
                        setDraft((p) => ({ ...p, enabled: checked }))
                      }
                    />
                  </div>
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle>{tr("templates.templateContent")}</CardTitle>
                  <CardDescription>
                    {tr("templates.useGoTemplatesToCombineMessage")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="space-y-1.5">
                    <Label htmlFor="tpl-subject">
                      {tr("templates.subjectTemplate")}{" "}
                      <span className="font-normal text-muted-foreground">
                        {tr("templates.optionalMainlyUsedForEmail")}
                      </span>
                    </Label>
                    <Input
                      id="tpl-subject"
                      readOnly={isBuiltinPreview}
                      className="font-mono text-xs"
                      placeholder="{{ .Title }}"
                      value={draft.subject_template}
                      onChange={(e) =>
                        setDraft((p) => ({
                          ...p,
                          subject_template: e.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="tpl-title">
                      {tr("templates.titleTemplate")}{" "}
                      <span className="font-normal text-muted-foreground">
                        {tr("templates.forProvidersThatSupportTitles")}
                      </span>
                    </Label>
                    <Input
                      id="tpl-title"
                      readOnly={isBuiltinPreview}
                      className="font-mono text-xs"
                      placeholder="{{ .Title }}"
                      value={draft.title_template}
                      onChange={(e) =>
                        setDraft((p) => ({
                          ...p,
                          title_template: e.target.value,
                        }))
                      }
                    />
                  </div>
                  {draft.provider_type === "notifyrelay" && (
                    <>
                      <div className="space-y-1.5">
                        <Label htmlFor="push-action">
                          {tr("templates.onNotificationClick")}
                        </Label>
                        <NativeSelect
                          id="push-action"
                          disabled={isBuiltinPreview}
                          value={draft.extra_template_fields.action || "detail"}
                          onChange={(e) => {
                            const action = e.target.value;
                            setDraft((p) => ({
                              ...p,
                              extra_template_fields: {
                                action,
                                target: action === "url" ? "{{ .URL }}" : "",
                              },
                            }));
                          }}
                        >
                          <option value="detail">
                            {tr("messages.viewMessageDetails")}
                          </option>
                          <option value="url">
                            {tr("templates.openLink")}
                          </option>
                          <option value="app">
                            {tr("templates.launchApp")}
                          </option>
                        </NativeSelect>
                      </div>
                      {["url", "app"].includes(
                        draft.extra_template_fields.action,
                      ) && (
                        <div className="space-y-1.5">
                          <Label htmlFor="push-target">
                            {draft.extra_template_fields.action === "app"
                              ? tr("templates.androidPackageName")
                              : tr("templates.httpHttpsLinkTemplate")}
                          </Label>
                          <Input
                            id="push-target"
                            readOnly={isBuiltinPreview}
                            required
                            placeholder={
                              draft.extra_template_fields.action === "app"
                                ? "com.example.app"
                                : "{{ .URL }}"
                            }
                            value={draft.extra_template_fields.target ?? ""}
                            onChange={(e) =>
                              setDraft((p) => ({
                                ...p,
                                extra_template_fields: {
                                  ...p.extra_template_fields,
                                  target: e.target.value,
                                },
                              }))
                            }
                          />
                          <p className="text-xs text-muted-foreground">
                            {tr("templates.clientsShowMessageDetailsIfThe")}
                          </p>
                        </div>
                      )}
                    </>
                  )}
                  <div className="space-y-1.5">
                    <Label htmlFor="tpl-body">
                      {tr("templates.bodyTemplate")}
                    </Label>
                    <Textarea
                      id="tpl-body"
                      readOnly={isBuiltinPreview}
                      spellCheck={false}
                      className="min-h-[220px] font-mono text-xs leading-relaxed"
                      value={draft.body_template}
                      onChange={(e) =>
                        setDraft((p) => ({
                          ...p,
                          body_template: e.target.value,
                        }))
                      }
                    />
                  </div>
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle>{tr("templates.customVariables")}</CardTitle>
                  <CardDescription>
                    {tr("templates.enter")}{" "}
                    <code className="rounded bg-muted px-1 py-0.5 text-caption">
                      {"{{ .Content1 }}"}
                    </code>{" "}
                    {tr("templates.inTheTemplateToGenerateVariable")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-3">
                  <ErrorAlert
                    message={analyzeError}
                    action={
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={retryAnalysis}
                      >
                        {tr("common.retry")}
                      </Button>
                    }
                  />
                  {analyzing && (
                    <p
                      role="status"
                      className="flex items-center gap-2 text-xs text-muted-foreground"
                    >
                      <Loader2
                        aria-hidden
                        className="size-3.5 motion-safe:animate-spin"
                      />
                      {tr("templates.analyzingVariables")}
                    </p>
                  )}
                  {!analyzing &&
                  !analyzeError &&
                  draft.variable_definitions.length === 0 ? (
                    <p className="text-xs text-muted-foreground">
                      {tr("templates.thisTemplateUsesOnlyBuiltIn")}
                    </p>
                  ) : (
                    <div className="space-y-3">
                      {draft.variable_definitions.map((def) => (
                        <div
                          key={def.name}
                          className="space-y-3 rounded-lg border border-border bg-muted/20 p-3"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div>
                              <code className="text-xs font-semibold text-foreground">
                                .{def.name}
                              </code>
                              <p className="font-mono text-caption text-muted-foreground">
                                metadata.{def.name}
                              </p>
                            </div>
                            <div className="flex flex-wrap items-center gap-3">
                              <div className="w-28">
                                <NativeSelect
                                  disabled={isBuiltinPreview}
                                  value={def.type}
                                  className="h-8 text-xs"
                                  onChange={(e) => {
                                    const nextType = e.target
                                      .value as VariableDefinition["type"];
                                    const z = zeroValue(nextType);
                                    updateVariableDef(def.name, (d) => ({
                                      ...d,
                                      type: nextType,
                                      default: d.has_default ? z : undefined,
                                    }));
                                    setSample((s) => ({
                                      ...s,
                                      metadata: {
                                        ...s.metadata,
                                        [def.name]: z,
                                      },
                                    }));
                                    if (nextType === "json") {
                                      setCustomJSONValues((p) => ({
                                        ...p,
                                        [def.name]: "null",
                                      }));
                                      setDefaultJSONValues((p) => ({
                                        ...p,
                                        [def.name]: "null",
                                      }));
                                    }
                                  }}
                                >
                                  <option value="text">
                                    {tr("templates.text")}
                                  </option>
                                  <option value="number">
                                    {tr("templates.number")}
                                  </option>
                                  <option value="boolean">
                                    {tr("templates.boolean")}
                                  </option>
                                  <option value="json">JSON</option>
                                </NativeSelect>
                              </div>
                              <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs">
                                <Checkbox
                                  checked={def.required}
                                  disabled={isBuiltinPreview}
                                  onCheckedChange={(checked) =>
                                    updateVariableDef(def.name, (d) => ({
                                      ...d,
                                      required: checked === true,
                                    }))
                                  }
                                />
                                {tr("templates.required")}
                              </label>
                              <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs">
                                <Checkbox
                                  checked={def.has_default}
                                  disabled={isBuiltinPreview}
                                  onCheckedChange={(checked) => {
                                    const has = checked === true;
                                    updateVariableDef(def.name, (d) => ({
                                      ...d,
                                      has_default: has,
                                      default: has
                                        ? zeroValue(d.type)
                                        : undefined,
                                    }));
                                    if (has && def.type === "json") {
                                      setDefaultJSONValues((p) => ({
                                        ...p,
                                        [def.name]: "null",
                                      }));
                                    }
                                  }}
                                />
                                {tr("templates.defaultValue")}
                              </label>
                            </div>
                          </div>

                          {def.has_default && (
                            <div className="space-y-1">
                              <Label className="text-muted-foreground">
                                {tr("templates.useIfMissing")}
                              </Label>
                              {def.type === "json" ? (
                                <Textarea
                                  readOnly={isBuiltinPreview}
                                  className="min-h-[68px] font-mono text-xs"
                                  value={defaultJSONValues[def.name] ?? "null"}
                                  onChange={(e) =>
                                    setDefaultJSONValues((p) => ({
                                      ...p,
                                      [def.name]: e.target.value,
                                    }))
                                  }
                                />
                              ) : def.type === "boolean" ? (
                                <NativeSelect
                                  disabled={isBuiltinPreview}
                                  value={String(Boolean(def.default))}
                                  onChange={(e) =>
                                    updateVariableDef(def.name, (d) => ({
                                      ...d,
                                      default: e.target.value === "true",
                                    }))
                                  }
                                >
                                  <option value="true">true</option>
                                  <option value="false">false</option>
                                </NativeSelect>
                              ) : (
                                <Input
                                  type={
                                    def.type === "number" ? "number" : "text"
                                  }
                                  readOnly={isBuiltinPreview}
                                  value={String(def.default ?? "")}
                                  onChange={(e) =>
                                    updateVariableDef(def.name, (d) => ({
                                      ...d,
                                      default:
                                        def.type === "number"
                                          ? Number(e.target.value)
                                          : e.target.value,
                                    }))
                                  }
                                />
                              )}
                            </div>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                </CardContent>
              </Card>
            </div>

            {/* Right pane: live preview */}
            <aside
              className={cn(
                "space-y-4",
                mobilePane !== "preview" && "hidden lg:block",
              )}
            >
              <Card className="sticky top-18">
                <CardHeader className="flex flex-row items-start justify-between gap-2">
                  <div>
                    <CardTitle>{tr("templates.livePreview")}</CardTitle>
                    <CardDescription className="tabular-nums">
                      {preview
                        ? tr("templates.charactersBytes", {
                            value1: preview.character_length,
                            value2: preview.byte_length,
                          })
                        : tr("templates.updatesWhenTheTemplateOrSample")}
                    </CardDescription>
                  </div>
                  <Button
                    variant="outline"
                    size="icon-sm"
                    title={tr("templates.refreshPreview")}
                    aria-label={tr("templates.refreshPreview")}
                    disabled={analyzing}
                    aria-busy={analyzing || previewLoading}
                    onClick={analyzeError ? retryAnalysis : refresh}
                  >
                    <RefreshCw
                      className={cn(
                        (analyzing || previewLoading) &&
                          "motion-safe:animate-spin",
                      )}
                    />
                  </Button>
                </CardHeader>

                <CardContent className="space-y-4">
                  <details className="rounded-md border border-border bg-muted/30 px-3 py-2 text-xs">
                    <summary className="cursor-pointer font-medium text-foreground">
                      {tr("templates.builtInTemplateVariables")}
                    </summary>
                    <div className="mt-2 space-y-1.5 text-muted-foreground">
                      <p>
                        <code>.Title</code> {tr("templates.title")}{" "}
                        <code>.Content</code> {tr("templates.body")}{" "}
                        <code>.Level</code> {tr("templates.level")}{" "}
                        <code>.Source</code> {tr("templates.source")}{" "}
                        <code>.RouteKey</code> {tr("templates.routeKey")}{" "}
                        <code>.URL</code> {tr("templates.link")}
                      </p>
                      <p>
                        {tr("templates.customVariables")} <code>.Content1</code>{" "}
                        {tr("templates.strictLookup")}{" "}
                        <code>metadata.Content1</code>
                        {tr("templates.forJsonTemplatesUse")}{" "}
                        <code>{"{{ json .Content1 }}"}</code>
                        {tr("common.period")}
                      </p>
                    </div>
                  </details>

                  {/* Sample message editor */}
                  <div className="space-y-3">
                    <div className="flex items-center justify-between">
                      <h4 className="text-xs font-semibold text-foreground">
                        {tr("templates.sampleMessage")}
                      </h4>
                      <div className="inline-flex rounded-md border border-border bg-muted/60 p-0.5 text-caption">
                        <button
                          type="button"
                          onClick={() => switchSampleMode("form")}
                          className={cn(
                            "cursor-pointer rounded px-2 py-0.5 font-medium",
                            sampleMode === "form"
                              ? "bg-card text-foreground shadow-2xs"
                              : "text-muted-foreground",
                          )}
                        >
                          {tr("routes.form")}
                        </button>
                        <button
                          type="button"
                          onClick={() => switchSampleMode("json")}
                          className={cn(
                            "cursor-pointer rounded px-2 py-0.5 font-medium",
                            sampleMode === "json"
                              ? "bg-card text-foreground shadow-2xs"
                              : "text-muted-foreground",
                          )}
                        >
                          JSON
                        </button>
                      </div>
                    </div>

                    {sampleMode === "form" ? (
                      <div className="space-y-2.5">
                        <div className="space-y-1">
                          <Label>
                            {tr("routes.title")}{" "}
                            <code className="text-muted-foreground">
                              .Title
                            </code>
                          </Label>
                          <Input
                            className="h-8 text-xs"
                            value={sample.title}
                            onChange={(e) =>
                              setSample((s) => ({
                                ...s,
                                title: e.target.value,
                              }))
                            }
                          />
                        </div>
                        <div className="space-y-1">
                          <Label>
                            {tr("templates.body2")}{" "}
                            <code className="text-muted-foreground">
                              .Content
                            </code>
                          </Label>
                          <Textarea
                            className="min-h-[64px] text-xs"
                            value={sample.content}
                            onChange={(e) =>
                              setSample((s) => ({
                                ...s,
                                content: e.target.value,
                              }))
                            }
                          />
                        </div>
                        <div className="grid grid-cols-2 gap-2">
                          <div className="space-y-1">
                            <Label>{tr("common.level")}</Label>
                            <NativeSelect
                              className="h-8 text-xs"
                              value={sample.level}
                              onChange={(e) =>
                                setSample((s) => ({
                                  ...s,
                                  level: e.target.value,
                                }))
                              }
                            >
                              {LEVELS.map((l) => (
                                <option key={l} value={l}>
                                  {l}
                                </option>
                              ))}
                            </NativeSelect>
                          </div>
                          <div className="space-y-1">
                            <Label>{tr("common.source")}</Label>
                            <Input
                              className="h-8 text-xs"
                              value={sample.source}
                              onChange={(e) =>
                                setSample((s) => ({
                                  ...s,
                                  source: e.target.value,
                                }))
                              }
                            />
                          </div>
                        </div>
                        <div className="space-y-1">
                          <Label>{tr("common.routeKey")}</Label>
                          <Input
                            className="h-8 font-mono text-xs"
                            value={sample.route_key}
                            onChange={(e) =>
                              setSample((s) => ({
                                ...s,
                                route_key: e.target.value,
                              }))
                            }
                          />
                        </div>

                        {draft.variable_definitions.length > 0 && (
                          <div className="space-y-2 border-t border-border pt-2.5">
                            <p className="text-caption font-semibold text-muted-foreground">
                              {tr("templates.customVariableValues")}
                            </p>
                            {draft.variable_definitions.map((def) => (
                              <div key={def.name} className="space-y-1">
                                <Label className="font-mono">
                                  metadata.{def.name}
                                </Label>
                                {def.type === "json" ? (
                                  <Textarea
                                    className="min-h-[60px] font-mono text-xs"
                                    value={customJSONValues[def.name] ?? "null"}
                                    onChange={(e) =>
                                      setCustomJSONValues((p) => ({
                                        ...p,
                                        [def.name]: e.target.value,
                                      }))
                                    }
                                  />
                                ) : def.type === "boolean" ? (
                                  <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
                                    <Checkbox
                                      checked={Boolean(
                                        sample.metadata[def.name],
                                      )}
                                      onCheckedChange={(checked) =>
                                        setSample((s) => ({
                                          ...s,
                                          metadata: {
                                            ...s.metadata,
                                            [def.name]: checked === true,
                                          },
                                        }))
                                      }
                                    />
                                    <code className="text-xs">
                                      {sample.metadata[def.name]
                                        ? "true"
                                        : "false"}
                                    </code>
                                  </label>
                                ) : (
                                  <Input
                                    className="h-8 text-xs"
                                    type={
                                      def.type === "number" ? "number" : "text"
                                    }
                                    value={String(
                                      sample.metadata[def.name] ?? "",
                                    )}
                                    onChange={(e) =>
                                      setSample((s) => ({
                                        ...s,
                                        metadata: {
                                          ...s.metadata,
                                          [def.name]:
                                            def.type === "number"
                                              ? Number(e.target.value)
                                              : e.target.value,
                                        },
                                      }))
                                    }
                                  />
                                )}
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    ) : (
                      <Textarea
                        spellCheck={false}
                        className="min-h-[180px] font-mono text-xs"
                        value={sampleText}
                        onChange={(e) => setSampleText(e.target.value)}
                      />
                    )}
                  </div>

                  <ErrorAlert
                    message={
                      previewError ||
                      (mobilePane === "preview" ? analyzeError : "")
                    }
                  />

                  {draft.provider_type === "notifyrelay" && preview && (
                    <ActionPreview payload={preview.payload} />
                  )}
                  {preview?.warning && (
                    <Badge
                      variant="warning"
                      className="w-full justify-start py-1.5 whitespace-normal"
                    >
                      {preview.warning_limit
                        ? tr("templates.payloadWarning", {
                            limit: preview.warning_limit,
                          })
                        : preview.warning}
                    </Badge>
                  )}

                  <div className="space-y-1.5 border-t border-border pt-3">
                    <h4 className="text-xs font-semibold text-foreground">
                      {tr("templates.output")}
                    </h4>
                    {analyzing || previewLoading ? (
                      <div role="status" className="space-y-2">
                        <span className="sr-only">{tr("routes.updating")}</span>
                        <Skeleton className="h-14 w-full" />
                      </div>
                    ) : preview ? (
                      <pre className="nr-page-enter max-h-[300px] overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-xs leading-relaxed text-zinc-100">
                        {JSON.stringify(preview.payload, null, 2)}
                      </pre>
                    ) : (
                      <p className="rounded-lg border border-dashed border-border p-4 text-center text-xs text-muted-foreground">
                        {tr("templates.enterASampleMessageToPreview")}
                      </p>
                    )}
                  </div>
                </CardContent>
              </Card>
            </aside>
          </div>
        </div>
      )}
    </section>
  );
}

function ActionPreview({ payload }: { payload: unknown }) {
  useLocale();
  const action = (payload as { action?: { kind?: number; target?: string } })
    ?.action;
  return (
    <p className="rounded-md bg-muted p-3 text-xs break-all">
      {tr("templates.clickingTheNotificationWill")}
      {action?.kind === 1
        ? tr("templates.openLink2") + action.target
        : action?.kind === 2
          ? tr("templates.launchApp2") + action.target
          : tr("messages.viewMessageDetails")}
    </p>
  );
}
