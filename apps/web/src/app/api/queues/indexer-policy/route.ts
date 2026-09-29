import { handleCallback } from "@vercel/queue";

export const runtime = "nodejs";
export const maxDuration = 60;

/** Legacy v2 policy queue — ack and drop. Use chain-indexer-policy. */
export const POST = handleCallback(
  async (payload: unknown) => {
    const type =
      payload && typeof payload === "object" && "type" in payload
        ? String((payload as { type?: unknown }).type)
        : "unknown";
    console.info("[queues/indexer-policy] dropped stale message", { type });
  },
  { visibilityTimeoutSeconds: 30 },
);
