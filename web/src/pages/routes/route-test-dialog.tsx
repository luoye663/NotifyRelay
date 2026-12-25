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
import { Textarea } from "@/components/ui/textarea";

const sample = JSON.stringify(
  {
    title: "服务告警",
    content: "请求延迟超过阈值",
    level: "warning",
    source: "monitor",
    route_key: "operations",
    tags: ["prod"],
    metadata: { region: "cn" },
  },
  null,
  2,
);

export function RouteTestDialog({
  rules,
  channelName,
  templateName,
}: {
  rules: Route[];
  channelName: (id: string) => string;
  templateName: (id: string) => string;
}) {
  const [input, setInput] = React.useState(sample);
  const [result, setResult] = React.useState<RoutePreview>();
  const [error, setError] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const request = React.useRef<AbortController | null>(null);
  React.useEffect(() => () => request.current?.abort(), []);
  async function run() {
    setResult(undefined);
    setError("");
    let message;
    try {
      message = JSON.parse(input);
      if (!message || typeof message !== "object" || Array.isArray(message))
        throw new Error();
    } catch {
      setError("请填写有效的 JSON 消息对象");
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    try {
      const data = await routeAPI.testMatch(message, controller.signal);
      if (!controller.signal.aborted) setResult(data);
    } catch (reason) {
      if (!controller.signal.aborted)
        setError(reason instanceof Error ? reason.message : "试算失败");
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
          路由试算
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-2xl gap-4">
        <DialogHeader>
          <DialogTitle>路由试算</DialogTitle>
          <DialogDescription>
            按优先级检查已启用的规则，仅模拟路由，不发送通知。
          </DialogDescription>
        </DialogHeader>
        <Textarea
          className="min-h-48 font-mono text-xs"
          aria-label="测试消息 JSON"
          value={input}
          disabled={busy}
          onChange={(e) => {
            setInput(e.target.value);
            setResult(undefined);
            setError("");
          }}
        />
        <Button
          className="justify-self-end"
          onClick={() => void run()}
          disabled={busy}
        >
          {busy ? "试算中…" : "开始试算"}
        </Button>
        <ErrorAlert message={error} />
        {result && (
          <div aria-live="polite" className="space-y-3 text-sm">
            <h3 className="font-semibold">
              检查 {result.rules.length} 条规则，命中{" "}
              {result.matched_ids.length} 条
            </h3>
            {result.rules.length === 0 && <p>当前没有启用的规则</p>}
            <ol className="divide-y">
              {result.rules.map((rule, index) => (
                <li key={rule.rule_id} className="space-y-1 py-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span>
                      {index + 1}. {rule.name}
                    </span>
                    <Badge variant={rule.matched ? "success" : "neutral"}>
                      {rule.matched ? "已命中" : "未命中"}
                    </Badge>
                    {rule.matched &&
                      rules.find((r) => r.id === rule.rule_id)
                        ?.stop_on_match && (
                        <span className="text-xs">命中后停止匹配</span>
                      )}
                  </div>
                  {rule.conditions?.map((c, i) => (
                    <p key={i} className="text-xs text-muted-foreground">
                      {c.field} {c.op} · {c.matched ? "符合" : "不符合"}
                    </p>
                  ))}
                </li>
              ))}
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
        )}
      </DialogContent>
    </Dialog>
  );
}
