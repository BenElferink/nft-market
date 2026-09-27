import { handleCallback } from "@vercel/queue";

export const runtime = "nodejs";
export const maxDuration = 60;

/** Old single-topic messages ack and stop. They must not restart a full catalog walk. */
export const POST = handleCallback(
  async (payload: unknown) => {
    const type =
      payload && typeof payload === "object" && "type" in payload
        ? String((payload as { type?: unknown }).type)
        : "unknown";
    console.info("[queues/indexer] dropped stale message", { type });
  },
  { visibilityTimeoutSeconds: 30 },
);
