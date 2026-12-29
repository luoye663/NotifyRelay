import { useLocale, tr } from "@/i18n";
import { groupLabel } from "@/i18n/metadata";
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
  useLocale();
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
        {multiple
          ? tr("agents.authorizedPushGroups")
          : tr("agents.deliveryGroup")}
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
              {groupLabel(g)}
            </Label>
          ))}
        </div>
      ) : (
        <NativeSelect
          aria-label={tr("agents.deliveryGroup")}
          value={value[0]}
          onChange={(e) => change([e.target.value])}
        >
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              {groupLabel(g)}
            </option>
          ))}
        </NativeSelect>
      )}
      <p className="text-xs text-muted-foreground">
        {multiple
          ? tr("agents.clientsCanOnlyConnectToPush")
          : tr("agents.ifAllAgentsAreOfflineJobs")}
      </p>
    </fieldset>
  );
}
