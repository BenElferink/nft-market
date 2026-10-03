import { consumeIndexer } from "../consume";

export const runtime = "nodejs";
export const maxDuration = 150;

export const POST = consumeIndexer("chain-indexer-discover", 180);
