import { QueryClient } from "@tanstack/react-query";
import type { paths } from "./schema";

export class APIError extends Error {
  constructor(
    public status: number,
    message: string,
    public retryAfter = 0,
  ) {
    super(message);
  }
}
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: false,
      staleTime: 10_000,
      gcTime: 60_000,
      refetchOnWindowFocus: true,
    },
  },
});
export type GetPath = {
  [P in keyof paths]: paths[P] extends { get: unknown } ? P : never;
}[keyof paths];
type JSONResponse<T> = T extends {
  responses: { 200: { content: { "application/json": infer R } } };
}
  ? R
  : never;
export type ResponseFor<P extends GetPath> = JSONResponse<
  paths[P] extends { get: infer G } ? G : never
>;
let expireSession = () => {};
export function onSessionExpired(callback: () => void) {
  expireSession = callback;
  return () => {
    expireSession = () => {};
  };
}
export async function request<T>(
  url: string,
  init: RequestInit = {},
): Promise<T> {
  const response = await fetch(url, {
    ...init,
    credentials: "same-origin",
    cache: "no-store",
    headers: { Accept: "application/json", ...init.headers },
  });
  if (response.status === 401) {
    void queryClient.cancelQueries();
    queryClient.clear();
    expireSession();
    throw new APIError(401, "Your session has expired. Sign in to continue.");
  }
  if (!response.ok) {
    const raw = Number(response.headers.get("Retry-After") ?? Number.NaN);
    const retryAfter =
      Number.isFinite(raw) && raw > 0 ? Math.min(3600, Math.max(1, raw)) : 60;
    throw new APIError(
      response.status,
      response.status === 429
        ? "Too many attempts. Please wait before trying again."
        : response.status === 403
          ? "Access denied. Check the console origin and credentials."
          : "The console could not load this source. The next collection may recover it.",
      response.status === 429 ? retryAfter : 0,
    );
  }
  return response.status === 204
    ? (undefined as T)
    : (response.json() as Promise<T>);
}
export function get<P extends GetPath>(
  path: P,
  signal?: AbortSignal,
  query?: URLSearchParams,
): Promise<ResponseFor<P>> {
  return request<ResponseFor<P>>(
    String(path) + (query?.size ? `?${query}` : ""),
    { signal },
  );
}
