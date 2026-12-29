import { Activity, ArchiveX, MessageSquareText } from "lucide-react";

export const trackingViews = [
  { path: "/messages", label: "消息记录", icon: MessageSquareText },
  { path: "/deliveries", label: "投递任务", icon: Activity },
  { path: "/dead-letters", label: "死信队列", icon: ArchiveX },
] as const;
