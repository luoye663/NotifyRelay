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

type DialogProps = {
  rules: Route[];
  channelName: (id: string) => string;
  templateName: (id: string) => string;
};

export function RouteTestDialog(props: DialogProps) {
  const { rules } = props;
  const [draft, setDraft] = React.useState<SimulationDraft>(() =>
    toForm(sample),
  );
  const [result, setResult] = React.useState<RoutePreview>();
  const [error, setError] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const request = React.useRef<AbortController | null>(null);
  React.useEffect(() => {
    setResult(undefined);
    setError("");
    return () => request.current?.abort();
  }, [rules]);
  function clear() {
    request.current?.abort();
    setBusy(false);
    setResult(undefined);
    setError("");
  }
  async function run(message: SimulationMessage) {
    clear();
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    try {
      const data = await routeAPI.testMatch(message, controller.signal);
      if (!controller.signal.aborted) setResult(data);
    } catch (reason) {
      if (!controller.signal.aborted)
        setError(reason instanceof Error ? reason.message : "模拟失败");
    } finally {
      if (request.current === controller) setBusy(false);
    }
  }
  return (
    <Dialog
      onOpenChange={(open) => {
        if (!open) request.current?.abort();
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline">
          <FlaskConical />
          模拟路由
        </Button>
      </DialogTrigger>
      <DialogContent className="flex max-w-2xl flex-col gap-4 overflow-hidden">
        <DialogHeader>
          <DialogTitle>模拟路由</DialogTitle>
          <DialogDescription>
            用模拟消息按优先级检查已生效的规则。
          </DialogDescription>
        </DialogHeader>
        <ErrorAlert message={error} />
        <SimulationEditor
          rules={rules}
          draft={draft}
          setDraft={setDraft}
          clear={clear}
          busy={busy}
          submit={run}
          results={
            result &&
            ((message) => (
              <ListResults {...props} message={message} result={result} />
            ))
          }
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
  const byId = new Map(rules.map((r) => [r.id, r]));
  return (
    <div className="space-y-3 text-sm">
      <p className="rounded-md bg-muted p-2 font-medium tabular-nums">
        命中 {result.matched_ids.length} 条规则 · 预计投递{" "}
        {result.targets?.length ?? 0} 个目标
      </p>
      {result.rules.length === 0 && <p>当前没有启用的规则</p>}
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
                  {rule.matched ? "已命中" : "未命中"}
                </Badge>
                {rule.matched && source?.stop_on_match && (
                  <span className="text-xs">命中后停止匹配</span>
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
      <h3 className="font-semibold">最终投递目标（已去重）</h3>
      {result.targets?.length ? (
        result.targets.map((t) => (
          <p key={t.channel_id + ":" + t.template_id}>
            {channelName(t.channel_id)} · {templateName(t.template_id)} ·{" "}
            {t.delivery_mode === "digest" ? "摘要" : "即时"}
          </p>
        ))
      ) : (
        <p>没有可用的投递目标</p>
      )}
    </div>
  );
}
