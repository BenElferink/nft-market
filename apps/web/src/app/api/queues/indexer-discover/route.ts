import { handleCallback } from "@vercel/queue";

export const runtime = "nodejs";
export const maxDuration = 60;

/** Legacy v2 discover queue — ack and drop. Use chain-indexer-discover. */
export const POST = handleCallback(
  async (payload: unknown) => {
    const type =
      payload && typeof payload === "object" && "type" in payload
        ? String((payload as { type?: unknown }).type)
        : "unknown";
    console.info("[queues/indexer-discover] dropped stale message", { type });
  },
  { visibilityTimeoutSeconds: 30 },
);
