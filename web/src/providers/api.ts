import type { ProviderDefinition } from "./types";

interface Envelope<T> {
  data: T;
  request_id: string;
  error?: { message?: string };
}

export async function listProviderTypes(): Promise<ProviderDefinition[]> {
  const response = await fetch("/api/admin/v1/provider-types", {
    credentials: "same-origin",
  });
  const body = (await response.json()) as Envelope<{
    items: ProviderDefinition[];
  }>;
  if (!response.ok) {
    throw new Error(body.error?.message ?? "无法加载 Provider 类型");
  }
  return body.data.items;
}
