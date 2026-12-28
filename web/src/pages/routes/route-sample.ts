export const sample = JSON.stringify(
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
