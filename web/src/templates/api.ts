export interface MessageTemplate {
  id: string;
  name: string;
  provider_type: string;
  format: string;
  subject_template: string;
  title_template: string;
  body_template: string;
  extra_template_fields: Record<string, string>;
  version: number;
  enabled: boolean;
  is_builtin: boolean;
  reference_count: number;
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
export function previewTemplate(
  providerType: string,
  draft: TemplateDraft,
  message: Record<string, unknown>,
) {
  return request<PreviewResult>("/preview", {
    method: "POST",
    body: JSON.stringify({ provider_type: providerType, draft, message }),
  });
}
import { apiRequest } from "../api/client";
