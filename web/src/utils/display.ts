const statusLabels: Record<string, string> = {
  accepted: "已接收",
  aggregated: "已汇总",
  cancelled: "已取消",
  completed: "已完成",
  critical: "严重",
  dead: "死信",
  debug: "调试",
  degraded: "降级",
  error: "异常",
  failed: "失败",
  flushed: "已输出",
  healthy: "正常",
  info: "信息",
  no_route: "未匹配路由",
  open: "开放",
  partial: "部分完成",
  pending: "等待中",
  processing: "处理中",
  retry: "等待重试",
  routed: "已路由",
  skipped: "已跳过",
  succeeded: "成功",
  success: "成功",
  unknown: "未知",
  warning: "警告",
};

export function displayStatus(value: string) {
  return statusLabels[value] ?? value;
}
