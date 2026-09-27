import { describe, expect, it } from "vitest";
import { parseEnvContent } from "./load-env.ts";

describe("parseEnvContent", () => {
  it("reads multiline double-quoted PEM keys", () => {
    const parsed = parseEnvContent(
      `FIREBASE_PROJECT_ID=nft-market-b4008\nFIREBASE_PRIVATE_KEY="-----BEGIN PRIVATE KEY-----\\nMII\\n-----END PRIVATE KEY-----\\n"\n`,
    );
    expect(parsed.FIREBASE_PROJECT_ID).toBe("nft-market-b4008");
    expect(parsed.FIREBASE_PRIVATE_KEY).toBe(
      "-----BEGIN PRIVATE KEY-----\nMII\n-----END PRIVATE KEY-----\n",
    );
  });
});
