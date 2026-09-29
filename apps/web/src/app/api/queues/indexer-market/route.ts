import { handleCallback } from "@vercel/queue";

export const runtime = "nodejs";
export const maxDuration = 60;

/** Legacy v2 market queue — ack and drop. Use market-indexer. */
export const POST = handleCallback(
  async (payload: unknown) => {
    const type =
      payload && typeof payload === "object" && "type" in payload
        ? String((payload as { type?: unknown }).type)
        : "unknown";
    console.info("[queues/indexer-market] dropped stale message", { type });
  },
  { visibilityTimeoutSeconds: 30 },
);
