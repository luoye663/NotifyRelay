import { apiRequest } from "./client";

export interface VariableDefinition {
  name: string;
  type: "text" | "number" | "boolean" | "json";
  required: boolean;
  has_default: boolean;
  default?: unknown;
}

export interface MessageTemplate {
  id: string;
  name: string;
  provider_type: string;
  format: string;
  subject_template: string;
  title_template: string;
  body_template: string;
  extra_template_fields: Record<string, string>;
  variable_definitions: VariableDefinition[];
  version: number;
  enabled: boolean;
  is_builtin: boolean;
  reference_count: number;
  deletion_reference_count: number;
  can_delete: boolean;
  created_at: string;
  updated_at: string;
  archived_at: string | null;
}

export interface TemplateDraft {
  name: string;
  provider_type: string;
  format: string;
  subject_template: string;
  title_template: string;
  body_template: string;
  extra_template_fields: Record<string, string>;
  variable_definitions: VariableDefinition[];
  enabled: boolean;
}

export interface PreviewResult {
  payload: unknown;
  character_length: number;
  byte_length: number;
  truncated: boolean;
  warning?: string;
  warning_limit?: number;
}

export const templateAPI = {
  list: (signal?: AbortSignal) =>
    apiRequest<{ items: MessageTemplate[] }>(
      "/templates",
      signal ? { signal } : undefined,
    ).then((r) => r.items),
  create: (draft: TemplateDraft) =>
    apiRequest<MessageTemplate>("/templates", {
      method: "POST",
      body: JSON.stringify(draft),
    }),
  update: (id: string, draft: TemplateDraft) =>
    apiRequest<MessageTemplate>(`/templates/${id}`, {
      method: "PUT",
      body: JSON.stringify(draft),
    }),
  action: (id: string, action: "clone" | "archive") =>
    apiRequest<MessageTemplate | { archived: boolean }>(
      `/templates/${id}/${action}`,
      { method: "POST", body: "{}" },
    ),
  remove: (id: string) =>
    apiRequest<{ deleted: boolean }>(`/templates/${id}`, { method: "DELETE" }),
  analyze: (
    draft: Pick<
      TemplateDraft,
      | "subject_template"
      | "title_template"
      | "body_template"
      | "extra_template_fields"
    >,
    signal?: AbortSignal,
  ) =>
    apiRequest<{ variables: string[] }>("/templates/analyze", {
      method: "POST",
      body: JSON.stringify(draft),
      ...(signal ? { signal } : {}),
    }),
  preview: (
    providerType: string,
    draft: TemplateDraft,
    message: Record<string, unknown>,
    signal?: AbortSignal,
  ) =>
    apiRequest<PreviewResult>("/templates/preview", {
      method: "POST",
      body: JSON.stringify({ provider_type: providerType, draft, message }),
      ...(signal ? { signal } : {}),
    }),
};
