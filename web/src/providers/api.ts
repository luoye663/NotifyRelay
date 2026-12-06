import type { ProviderDefinition } from "./types";
import { apiRequest } from "../api/client";

let cachedProviders: ProviderDefinition[] | null = null;
let inflightProviders: Promise<ProviderDefinition[]> | null = null;

export function clearProviderTypesCache() {
  cachedProviders = null;
  inflightProviders = null;
}

export async function listProviderTypes(): Promise<ProviderDefinition[]> {
  if (import.meta.env.MODE === "test") {
    const body = await apiRequest<{
      items: ProviderDefinition[];
    }>("/provider-types");
    return body.items;
  }
  if (cachedProviders) return cachedProviders;
  if (!inflightProviders) {
    inflightProviders = apiRequest<{
      items: ProviderDefinition[];
    }>("/provider-types")
      .then((body) => {
        cachedProviders = body.items;
        return body.items;
      })
      .finally(() => {
        inflightProviders = null;
      });
  }
  return inflightProviders;
}
