import * as React from "react";
import { useSearchParams } from "react-router";

const fields = {
  messages: ["q", "status", "level", "source", "route_key", "origin"],
  deliveries: ["status", "message_id", "channel", "provider"],
  dead: ["message_id", "channel", "provider"],
  audit: ["actor", "action", "resource"],
};
export type RecordKind = keyof typeof fields;

export function useRecordQuery(kind: RecordKind) {
  const [params, setParams] = useSearchParams();
  const [previous, setPrevious] = React.useState<string[]>([]);
  // 仅提交的筛选条件参与翻页。详情弹窗和草稿均不改变列表查询。
  const applied = new URLSearchParams();
  for (const key of [...fields[kind], "from_ms", "to_ms", "cursor"]) {
    const value = params.get(key);
    if (value) applied.set(key, value);
  }
  const query = applied.toString();
  const activeFilters = React.useMemo(
    () => Object.fromEntries(new URLSearchParams(query)),
    [query],
  );

  const apply = (filters: Record<string, string>) => {
    setPrevious([]);
    const next = new URLSearchParams();
    for (const [key, value] of Object.entries(filters)) {
      if (key !== "cursor" && value) next.set(key, value);
    }
    setParams(next, { replace: true });
  };

  const turn = (cursor?: string) => {
    const next = new URLSearchParams(activeFilters);
    if (cursor === undefined) {
      cursor = previous.at(-1) ?? "";
      setPrevious(previous.slice(0, -1));
    } else {
      setPrevious([...previous, activeFilters.cursor ?? ""]);
    }
    if (cursor) next.set("cursor", cursor);
    else next.delete("cursor");
    setParams(next, { replace: true });
  };

  return {
    kind,
    activeFilters,
    query,
    apply,
    turn,
    canGoBack: !!activeFilters.cursor,
    firstOnly: previous.length === 0,
  };
}
