import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import openapiTS, { astToString } from "openapi-typescript";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const source = path.join(root, "backend/openapi.json");
const document = JSON.parse(await fs.readFile(source, "utf8"));
await fs.writeFile(path.join(root, "packages/api/src/schema.ts"), astToString(await openapiTS(document)));
let generated = '// Generated from backend/openapi.json. Run pnpm api:generate; do not edit.\nimport type { operations } from "./schema.ts";\nimport { createTransport, type RequestOptions } from "./transport.ts";\n\nexport function createAPIClient(base: string, options: RequestOptions & { fetcher?: typeof fetch } = {}) {\n const transport = createTransport(base, options);\n return {\n';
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
// Go startup pins the same reviewed releases as the browser. This generated
// input is checked alongside API codegen; installing a manifest needs new images.
const releases = {};
for (const network of ["mainnet", "preprod", "preview"]) releases[network] = JSON.parse(await fs.readFile(path.join(root, `packages/contracts/releases/${network}.json`), "utf8"));
await fs.writeFile(path.join(root, "backend/registry/releases.json"), JSON.stringify(releases, null, 2) + "\n");
