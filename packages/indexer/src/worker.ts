import { runIndexer } from "./run.ts";

const result = await runIndexer();
console.log(JSON.stringify(result));
