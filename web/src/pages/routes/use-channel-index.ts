import * as React from "react";
import type { ChannelSummary } from "@/api/channels";
import { listProviderTypes } from "@/api/providers";

export function useChannelIndex(channels: Map<string, ChannelSummary>) {
  const [labels, setLabels] = React.useState(new Map<string, string>());
  React.useEffect(() => {
    let active = true;
    // 平台名称只用于展示和搜索，加载失败时仍可用平台类型查找。
    listProviderTypes()
      .then((items) => {
        if (active)
          setLabels(new Map(items.map((p) => [p.type, p.display_name])));
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, []);
  return React.useMemo(() => {
    const platforms = new Map<string, string>();
    const items = [];
    for (const ch of channels.values()) {
      if (ch.archived_at) continue;
      const platform = labels.get(ch.provider_type) || ch.provider_type;
      platforms.set(ch.provider_type, platform);
      const text = [ch.name, ch.short_id, ch.provider_type, platform]
        .join(" ")
        .toLowerCase();
      items.push({ ...ch, platform, text });
    }
    return { platforms, items };
  }, [channels, labels]);
}

export type ChannelIndex = ReturnType<typeof useChannelIndex>;
