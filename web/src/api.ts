export type Unit = "percent" | "bytes" | "celsius" | "hertz" | "bool";

export type Tier = "live" | "history";

export interface SeriesMeta {
  key: string;
  label: string;
  unit: Unit;
}

/** A reading is null when the collector could not produce it for that sample. */
export type Reading = number | null;

export interface Snapshot extends Record<string, unknown> {
  tier: Tier;
  step_ms: number;
  t: number[];
  series: (SeriesMeta & { v: Reading[] })[];
}

/** One live sample: values are in the same order as the snapshot's series. */
export interface Frame {
  t: number;
  v: Reading[];
}

export class RequestError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { credentials: "same-origin", ...init });

  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new RequestError(response.status, body.error ?? response.statusText);
  }

  return response.json() as Promise<T>;
}

export function fetchSnapshot(tier: Tier): Promise<Snapshot> {
  return request<Snapshot>(`/api/history?tier=${tier}`);
}

export function isAuthenticated(): Promise<boolean> {
  return request<{ authenticated: boolean }>("/api/session").then(
    (body) => body.authenticated,
  );
}

export function login(token: string): Promise<void> {
  return request<unknown>("/api/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token }),
  }).then(() => undefined);
}

export function logout(): Promise<void> {
  return request<unknown>("/api/logout", { method: "POST" }).then(
    () => undefined,
  );
}
