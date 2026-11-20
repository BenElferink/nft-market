// @vitest-environment node
import { describe, expect, it } from "vitest";
// @ts-expect-error plain ESM module shared with next.config.ts
import { assertSafeEnv, forbiddenEnvNames } from "../../env-guard.mjs";

describe("storefront environment guard", () => {
  it("accepts the documented variables", () => {
    expect(() => assertSafeEnv({ NEXT_PUBLIC_API_URL: "https://api.aggro.pro", NEXT_PUBLIC_NETWORK: "mainnet", PATH: "/bin" })).not.toThrow();
  });

  it("rejects NFTCDN names in any case", () => {
    expect(forbiddenEnvNames({ NFTCDN_KEY: "x", nftcdn_url: "y", NEXT_PUBLIC_NFTCDN_BASE: "z" })).toEqual(["NFTCDN_KEY", "nftcdn_url", "NEXT_PUBLIC_NFTCDN_BASE"]);
    expect(() => assertSafeEnv({ NFTCDN_KEY: "x" })).toThrow(/NFTCDN_KEY/);
  });

  it("rejects public key, token and secret names but not server-side ones", () => {
    for (const name of ["NEXT_PUBLIC_API_KEY", "NEXT_PUBLIC_X_TOKEN", "NEXT_PUBLIC_SECRET"]) expect(() => assertSafeEnv({ [name]: "v" })).toThrow(name);
    expect(() => assertSafeEnv({ API_KEY: "v", NEXT_PUBLIC_NETWORK: "mainnet" })).not.toThrow();
  });

  it("is enforced by next.config.ts", async () => {
    const { readFileSync } = await import("node:fs");
    expect(readFileSync(new URL("../../next.config.ts", import.meta.url), "utf8")).toContain("assertSafeEnv()");
  });
});
