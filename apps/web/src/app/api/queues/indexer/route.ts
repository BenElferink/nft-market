import { handleCallback } from "@vercel/queue";

export const runtime = "nodejs";
export const maxDuration = 10;

/** Ack and drop. Do not scan Blockfrost or enqueue follow-up jobs. */
export const POST = handleCallback(async () => {
  console.info("[queues/indexer] halted");
});
