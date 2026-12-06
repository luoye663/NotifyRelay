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

export interface VariableDefinition {
  name: string;
  type: "text" | "number" | "boolean" | "json";
  required: boolean;
  has_default: boolean;
  default?: unknown;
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
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return apiRequest<T>(`/templates${path}`, init);
}

export function listTemplates() {
  return request<{ items: MessageTemplate[] }>("").then((value) => value.items);
}
export function createTemplate(draft: TemplateDraft) {
  return request<MessageTemplate>("", {
    method: "POST",
    body: JSON.stringify(draft),
  });
}
export function updateTemplate(id: string, draft: TemplateDraft) {
  return request<MessageTemplate>(`/${id}`, {
    method: "PUT",
    body: JSON.stringify(draft),
  });
}
export function templateAction(id: string, action: "clone" | "archive") {
  return request<MessageTemplate | { archived: boolean }>(`/${id}/${action}`, {
    method: "POST",
    body: "{}",
  });
}
export function deleteTemplate(id: string) {
  return request<{ deleted: boolean }>(`/${id}`, { method: "DELETE" });
}
export function analyzeTemplate(draft: TemplateDraft, signal?: AbortSignal) {
  return request<{ variables: string[] }>("/analyze", {
    method: "POST",
    body: JSON.stringify(draft),
    ...(signal ? { signal } : {}),
  });
}
export function previewTemplate(
  providerType: string,
  draft: TemplateDraft,
  message: Record<string, unknown>,
  signal?: AbortSignal,
) {
  return request<PreviewResult>("/preview", {
    method: "POST",
    body: JSON.stringify({ provider_type: providerType, draft, message }),
    ...(signal ? { signal } : {}),
  });
}
import { apiRequest } from "../api/client";
