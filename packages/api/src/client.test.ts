// @vitest-environment node
import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { createAPIClient } from "./index.ts";

type Operation = {
  operationId?: string;
  parameters?: { in: string; name: string }[];
  requestBody?: { content: Record<string, unknown> };
};
const specification = JSON.parse(readFileSync(new URL("../../../backend/openapi.json", import.meta.url), "utf8")) as {
  paths: Record<string, Record<string, Operation>>;
};
const operations = Object.entries(specification.paths).flatMap(([path, methods]) =>
  Object.entries(methods).flatMap(([method, operation]) =>
    operation.operationId && operation.operationId !== "media" ? [{ path, method, operation }] : []),
);

describe("generated storefront client conforms to the checked-in OpenAPI contract", () => {
  it.each(operations)("$operation.operationId sends $method $path", async ({ path, method, operation }) => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response("{}", { headers: { "content-type": "application/json" } }));
    const client = createAPIClient("https://api.example", { fetcher }) as unknown as Record<string, (input: unknown) => Promise<unknown>>;
    const input: Record<string, unknown> = {};
    let expectedPath = path;
    for (const parameter of operation.parameters ?? []) {
      const target = parameter.in === "header" ? "headers" : parameter.in;
      const parameters = (input[target] ??= {}) as Record<string, string>;
      parameters[parameter.name] = `${parameter.name} &/value`;
      if (parameter.in === "path") expectedPath = expectedPath.replace(`{${parameter.name}}`, encodeURIComponent(parameters[parameter.name]));
    }
    if (operation.requestBody) input.body = "multipart/form-data" in operation.requestBody.content ? new FormData() : { sample: "proof" };
    expect(typeof client[operation.operationId!]).toBe("function");
    await client[operation.operationId!](input);
    expect(fetcher).toHaveBeenCalledOnce();
    const [rawUrl, request] = fetcher.mock.calls[0];
    const url = new URL(String(rawUrl));
    expect(url.origin).toBe("https://api.example");
    expect(url.pathname).toBe(expectedPath);
    expect(request?.method).toBe(method.toUpperCase());
    for (const [key, value] of Object.entries(input.query ?? {})) expect(url.searchParams.get(key)).toBe(value);
    for (const [key, value] of Object.entries(input.headers ?? {})) expect(new Headers(request?.headers).get(key)).toBe(value);
  });
});


it("serializes bounded wallet payment-address hints as the documented CSV query", async () => {
  const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response("[]", { headers: { "content-type": "application/json" } }));
  const client = createAPIClient("https://api.example", { fetcher });
  await client.walletListings({ path: { chain: "cardano" }, query: { address: "stake1page", paymentAddresses: ["addr1base", "addr1enterprise"] } });
  const url = new URL(String(fetcher.mock.calls[0]![0]));
  expect(url.searchParams.getAll("paymentAddresses")).toEqual(["addr1base,addr1enterprise"]);
});
