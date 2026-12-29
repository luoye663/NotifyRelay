import * as React from "react";
import { agentAPI, type AgentGroup } from "@/api/agents";
import { NativeSelect } from "@/components/ui/select";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";

export function GroupPicker({
  multiple,
  value,
  change,
}: {
  multiple: boolean;
  value: string[];
  change: (v: string[]) => void;
}) {
  const [groups, setGroups] = React.useState<AgentGroup[]>([]);
  const [error, setError] = React.useState("");
  React.useEffect(() => {
    const c = new AbortController();
    agentAPI
      .list(c.signal)
      .then((v) => setGroups(v.groups))
      .catch((e) => {
        if (!c.signal.aborted) setError(e.message);
      });
    return () => c.abort();
  }, []);
  if (error)
    return (
      <p role="alert" className="text-destructive text-sm">
        {error}
      </p>
    );
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">
        {multiple ? "授权推送节点组" : "执行节点组"}
      </legend>
      {multiple ? (
        <div className="flex flex-wrap gap-4">
          {groups.map((g) => (
            <Label key={g.id} className="flex items-center gap-2">
              <Checkbox
                checked={value.includes(g.id)}
                disabled={value.length === 1 && value.includes(g.id)}
                onCheckedChange={(checked) =>
                  change(
                    checked
                      ? [...value, g.id]
                      : value.filter((v) => v !== g.id),
                  )
                }
              />
              {g.name}
            </Label>
          ))}
        </div>
      ) : (
        <NativeSelect
          aria-label="执行节点组"
          value={value[0]}
          onChange={(e) => change([e.target.value])}
        >
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </NativeSelect>
      )}
      <p className="text-xs text-muted-foreground">
        {multiple
          ? "客户端只能连接已授权组内的推送节点。"
          : "组内节点全部离线时，任务将等待节点恢复或消息过期。"}
      </p>
    </fieldset>
  );
}
