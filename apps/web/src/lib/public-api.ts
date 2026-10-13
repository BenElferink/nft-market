import { createAPIClient } from "@aggro/api";

/** The storefront's entire remote boundary uses the generated OpenAPI client. */
export const publicAPI = createAPIClient(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro");
export const PUBLIC_API_ORIGIN = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin;
