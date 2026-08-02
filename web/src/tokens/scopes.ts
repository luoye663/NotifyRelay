import type { TokenScope } from "./api";

export const TOKEN_SCOPES: Array<{
  value: TokenScope;
  name: string;
  description: string;
}> = [
  {
    value: "messages:send",
    name: "发送消息",
    description: "提交消息并通过路由规则选择投递目标。",
  },
  {
    value: "messages:read:self",
    name: "查询消息状态",
    description: "只可查询由此令牌创建的消息及处理状态。",
  },
  {
    value: "messages:send:direct",
    name: "直接投递",
    description: "绕过路由，直接投递到下方允许的通知通道。",
  },
  {
    value: "messages:send:routes-and-direct",
    name: "直接投递并应用路由",
    description: "直接投递时还可同时匹配路由规则，需要发送与直接投递权限。",
  },
];

export function scopeName(scope: TokenScope) {
  return TOKEN_SCOPES.find((item) => item.value === scope)?.name ?? scope;
}
