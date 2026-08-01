import type { ProviderDefinition } from "./types";
import { apiRequest } from "../api/client";

export async function listProviderTypes(): Promise<ProviderDefinition[]> {
  const body = await apiRequest<{
    items: ProviderDefinition[];
  }>("/provider-types");
  return body.items;
}
