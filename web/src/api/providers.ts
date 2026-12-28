import { apiRequest } from "./client";

export type FieldType =
  | "text"
  | "secret"
  | "url"
  | "email"
  | "email_list"
  | "number"
  | "switch"
  | "select"
  | "multi_select"
  | "textarea"
  | "tags"
  | "key_value"
  | "json"
  | "template";

export interface FormOption {
  label: string;
  value: unknown;
}

export interface FieldValidation {
  min_length?: number;
  max_length?: number;
  min?: number;
  max?: number;
  pattern?: string;
  allowed_schemes?: string[];
  items_min?: number;
  items_max?: number;
  enum?: unknown[];
}

export interface VisibilityRule {
  field: string;
  op: "equals" | "not_equals" | "in";
  value: unknown;
}

export interface FormField {
  key: string;
  label: string;
  type: FieldType;
  required: boolean;
  secret: boolean;
  write_only: boolean;
  default?: unknown;
  placeholder?: string;
  help?: string;
  options?: FormOption[];
  validation?: FieldValidation;
  visible_when?: VisibilityRule;
  advanced?: boolean;
}

export interface FormSchema {
  version: number;
  sections: Array<{
    key: string;
    title: string;
    description?: string;
    fields: FormField[];
  }>;
}

export interface ProviderDefinition {
  category?: string;
  type: string;
  display_name: string;
  description: string;
  schema_version: number;
  form: FormSchema;
  capabilities: {
    supports_title: boolean;
    supports_html: boolean;
    supports_markdown: boolean;
  };
  default_rate_limit: {
    rate_per_second: number;
    burst: number;
    max_concurrency: number;
  };
  default_timeout_ms: number;
  default_max_attempts: number;
  supported_formats: string[];
}

let cachedProviders: ProviderDefinition[] | null = null;
let inflightProviders: Promise<ProviderDefinition[]> | null = null;

export function clearProviderTypesCache() {
  cachedProviders = null;
  inflightProviders = null;
}

export async function listProviderTypes(): Promise<ProviderDefinition[]> {
  if (import.meta.env.MODE === "test") {
    const body = await apiRequest<{ items: ProviderDefinition[] }>(
      "/provider-types",
    );
    return body.items;
  }
  if (cachedProviders) return cachedProviders;
  if (!inflightProviders) {
    inflightProviders = apiRequest<{ items: ProviderDefinition[] }>(
      "/provider-types",
    )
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
