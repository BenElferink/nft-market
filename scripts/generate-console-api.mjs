import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import openapiTS, { astToString } from "openapi-typescript";
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const document = JSON.parse(
  await fs.readFile(path.join(root, "backend/console.openapi.json"), "utf8"),
);
const output =
  "// Generated from backend/console.openapi.json; do not edit.\n" +
  astToString(await openapiTS(document));
const target = path.join(root, "apps/console/src/schema.ts");
if (process.argv.includes("--check")) {
  if ((await fs.readFile(target, "utf8")) !== output)
    throw new Error(
      "Console schema is stale; run pnpm --filter @aggro/console api:generate",
    );
} else await fs.writeFile(target, output);
