import { consumeIndexer } from "../consume";

export const runtime = "nodejs";
export const maxDuration = 60;

export const POST = consumeIndexer("chain-indexer-discover");
