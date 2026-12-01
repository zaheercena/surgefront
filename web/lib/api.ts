export type Problem = { error?: { code?: string; message?: string } };

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

const storageKey = "sf_api_key";

export function readKey() {
  if (typeof window === "undefined") return "";
  return sessionStorage.getItem(storageKey) ?? "";
}

export function saveKey(value: string) {
  sessionStorage.setItem(storageKey, value.trim());
}

export function clearKey() {
  sessionStorage.removeItem(storageKey);
}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  const key = readKey();
  if (key) headers.set("Authorization", `Bearer ${key}`);
  if (init.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");
  const response = await fetch(path, { ...init, headers });
  if (response.status === 204) return undefined as T;
  const text = await response.text();
  const body = text ? (JSON.parse(text) as Problem & T) : ({} as Problem & T);
  if (!response.ok) {
    if (response.status === 401 && key) clearKey();
    throw new ApiError(response.status, body.error?.code || "error", body.error?.message || response.statusText);
  }
  return body;
}

export function idempotencyKey() {
  return crypto.randomUUID();
}

export async function readReady(): Promise<Ready> {
  const headers = new Headers();
  const key = readKey();
  if (key) headers.set("Authorization", `Bearer ${key}`);
  const response = await fetch("/api/v1/ready", { headers });
  const text = await response.text();
  const body = text ? (JSON.parse(text) as Ready) : { status: "not_ready", checks: [] };
  if (response.ok || response.status === 503) return body;
  if (response.status === 401) clearKey();
  throw new ApiError(response.status, "error", response.statusText);
}

export type Principal = {
  key_id: string;
  organization_id: string;
  name: string;
  prefix: string;
  scopes: string[];
};

export type Upstream = { id: string; name: string; url: string; health_path?: string; created_at: string };
export type Domain = { id: string; host: string; upstream_id: string; default_policy_id?: string; enabled: boolean };
export type Route = { id: string; path: string; match: string; methods: string[]; policy_id: string; stream: boolean; position: number };
export type Policy = {
  id: string;
  name: string;
  description: string;
  action: string;
  enabled: boolean;
  queue?: { capacity: number; admission_count: number; admission_window: string; max_admitted: number };
};
export type Campaign = { id: string; name: string; description: string; status: string; starts_at?: string; ends_at?: string };
export type QueueRow = { policy_id: string; name: string; waiting: number; admitted: number; configured: boolean };
export type Member = { id: string; email: string; display_name: string; role: string };
export type APIKey = { id: string; name: string; prefix: string; scopes: string[]; secret?: string; created_at: string };
export type AuditEvent = { id: string; action: string; resource_type: string; resource_id?: string; created_at: string; actor_key_id?: string };
export type Page<T> = { data: T[]; next_cursor?: string };
export type Ready = { status: string; checks: { name: string; status: string }[] };
export type Health = { status: string; version: string };
