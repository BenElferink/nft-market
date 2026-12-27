import fs from "node:fs/promises";
import { createHash } from "node:crypto";
import path from "node:path";
import { fileURLToPath } from "node:url";
import openapiTS, { astToString } from "openapi-typescript";
import ts from "typescript";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const source = path.join(root, "backend/openapi.json");
const document = JSON.parse(await fs.readFile(source, "utf8"));
await fs.writeFile(path.join(root, "packages/api/src/schema.ts"), astToString(await openapiTS(document, {
  // Recursive indexed-access unions are rejected by TypeScript (TS2502).
  // A named JSON-value alias preserves this one recursive wire schema exactly.
  inject: "export type AssetMetadataValue = null | boolean | number | string | AssetMetadataValue[] | { [key: string]: AssetMetadataValue };",
  transform(_schema, { path }) {
    if (path === "#/components/schemas/AssetMetadataValue") return ts.factory.createTypeReferenceNode("AssetMetadataValue");
  },
})));
let generated = '// Generated from backend/openapi.json. Run bun run api:generate; do not edit.\nimport type { operations } from "./schema.ts";\nimport { createTransport, type RequestOptions } from "./transport.ts";\n\nexport function createAPIClient(base: string, options: RequestOptions & { fetcher?: typeof fetch } = {}) {\n const transport = createTransport(base, options);\n return {\n';
for (const [route, methods] of Object.entries(document.paths)) for (const [method, operation] of Object.entries(methods)) {
  if (!operation.operationId || operation.operationId === "media") continue;
  const id = operation.operationId;
  const fields = [];
  let required = false;
  for (const [location, field] of [["path", "path"], ["query", "query"], ["header", "headers"]]) {
    const parameters = (operation.parameters ?? []).filter(p => p.in === location);
    if (!parameters.length) continue;
    const mandatory = parameters.some(p => p.required);
    fields.push(`${field}${mandatory ? "" : "?"}: operations["${id}"]["parameters"]["${location}"]`);
    required ||= mandatory;
  }
  if (operation.requestBody) {
    const mime = Object.keys(operation.requestBody.content)[0];
    fields.push(`body: ${mime === "multipart/form-data" ? "FormData" : `operations["${id}"]["requestBody"]["content"]["${mime}"]`}`);
    required = true;
  }
  const type = `RequestOptions & { ${fields.join("; ")} }`;
  generated += ` ${id}(input: ${type}${required ? "" : " = {}"}) { return transport<operations["${id}"]["responses"][200]["content"]["application/json"]>("${method.toUpperCase()}", ${JSON.stringify(route)}, input); },\n`;
}
generated += " };\n}\n";
await fs.writeFile(path.join(root, "packages/api/src/client.ts"), generated);
// The origin, generated browser transport and gateway use one audited route
// allowlist. Unknown routes and live ownership requests always remain no-store.
const cachePolicyBytes = await fs.readFile(path.join(root, "backend/internal/api/cache-policy.json"));
const cachePolicy = JSON.parse(cachePolicyBytes.toString("utf8"));
if (cachePolicy.schemaVersion !== 1 || !Array.isArray(cachePolicy.routes)) throw new Error("Invalid cache policy schema.");
const cacheTTLs = {};
for (const route of cachePolicy.routes) {
  const key = `${route.method} ${route.path}`;
  if (route.method !== "GET" || !document.paths[route.path]?.get || key in cacheTTLs ||
      !(route.category === "market" && route.ttlSeconds === 5 || route.category === "metadata" && route.ttlSeconds === 60)) {
    throw new Error(`Invalid cache policy route: ${key}`);
  }
  cacheTTLs[key] = route.ttlSeconds;
}
await fs.writeFile(path.join(root, "packages/api/src/cache-policy.ts"),
  '// Generated from backend/internal/api/cache-policy.json. Run bun run api:generate; do not edit.\n' +
  `export const publicReadCachePolicySHA256 = "${createHash("sha256").update(cachePolicyBytes).digest("hex")}";\nexport const publicReadCacheTTLs: Readonly<Record<string, number>> = Object.freeze(${JSON.stringify(cacheTTLs, null, 2)});\n`);
// Go startup pins the same reviewed releases as the browser. This generated
// input is checked alongside API codegen; installing a manifest needs new images.
const releases = {};
for (const network of ["mainnet", "preprod", "preview"]) releases[network] = JSON.parse(await fs.readFile(path.join(root, `packages/contracts/releases/${network}.json`), "utf8"));
await fs.writeFile(path.join(root, "backend/registry/releases.json"), JSON.stringify(releases, null, 2) + "\n");
