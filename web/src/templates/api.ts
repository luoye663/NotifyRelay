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

interface Envelope<T> {
  data: T;
  error?: { message?: string };
}

function csrfFromCookie() {
  const prefix = "notifyrelay_csrf=";
  const item = document.cookie
    .split("; ")
    .find((value) => value.startsWith(prefix));
  return item ? decodeURIComponent(item.slice(prefix.length)) : "";
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api/admin/v1/templates${path}`, {
    credentials: "same-origin",
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.method && init.method !== "GET"
        ? { "X-CSRF-Token": csrfFromCookie() }
        : {}),
      ...init?.headers,
    },
  });
  const body = (await response.json()) as Envelope<T>;
  if (!response.ok) throw new Error(body.error?.message ?? "模板请求失败");
  return body.data;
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
