import { ParseError } from "@/lib/parse";

export class ApiError extends Error {
  readonly status: number;

  constructor(message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export type LoginFailure = "rejected" | "limited" | "unreachable" | "unconfirmed" | "failed";
export type SessionState = "authenticated" | "anonymous" | "unreachable";
export type SignOutResult = "gone" | "still-active" | "unreachable";

function assertApiPath(path: string): void {
  if (!path.startsWith("/api/") || path.startsWith("//") || path.includes("\\") || path.includes("://") || path.includes("..")) {
    throw new ApiError("Refusing a non-console API path", 0);
  }
}

async function consoleFetch(path: string, init: RequestInit): Promise<Response> {
  assertApiPath(path);
  return fetch(path, {
    ...init,
    credentials: "include",
    cache: "no-store",
    headers: {
      Accept: "application/json",
      ...init.headers,
    },
  });
}

async function discard(response: Response): Promise<void> {
  await response.text();
}

export async function readSession(): Promise<SessionState> {
  try {
    const response = await consoleFetch("/api/session", { method: "GET" });
    await discard(response);
    if (response.status === 401) return "anonymous";
    if (!response.ok) return "unreachable";
    return "authenticated";
  } catch (error) {
    if (error instanceof ApiError) return "unreachable";
    return "unreachable";
  }
}

export async function createSession(password: string): Promise<LoginFailure | null> {
  try {
    const response = await consoleFetch("/api/session", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ password }),
    });
    await discard(response);
    if (response.status === 401) return "rejected";
    if (response.status === 429) return "limited";
    if (!response.ok) return "failed";
  } catch {
    return "unreachable";
  }
  const session = await readSession();
  if (session === "authenticated") return null;
  if (session === "anonymous") return "unconfirmed";
  return "unconfirmed";
}

export async function deleteSession(): Promise<SignOutResult> {
  try {
    const deleted = await consoleFetch("/api/session", { method: "DELETE" });
    await discard(deleted);
    if (deleted.status === 401) return "gone";
    const session = await readSession();
    if (session === "authenticated") return "still-active";
    if (session === "anonymous") return "gone";
    return "unreachable";
  } catch {
    return "unreachable";
  }
}

export async function apiGet<T>(path: string, parse: (value: unknown) => T, signal?: AbortSignal): Promise<T> {
  let response: Response;
  try {
    response = await consoleFetch(path, { method: "GET", signal });
  } catch (error) {
    if (error instanceof ApiError) throw error;
    if (error instanceof Error && error.name === "AbortError") throw error;
    throw new ApiError("Could not reach the console.", 0);
  }
  if (response.status === 401) {
    await discard(response);
    throw new ApiError("unauthorized", 401);
  }
  if (!response.ok) {
    await discard(response);
    throw new ApiError(`Request failed (${response.status})`, response.status);
  }
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    throw new ApiError("Response was not JSON", response.status);
  }
  try {
    return parse(body);
  } catch (error) {
    if (error instanceof ParseError) throw new ApiError("Response did not match the console API", response.status);
    throw new ApiError("Response did not match the console API", response.status);
  }
}
