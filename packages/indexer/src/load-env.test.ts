import { describe, expect, it } from "vitest";
import { parseEnvContent } from "./load-env.ts";

describe("parseEnvContent", () => {
  it("reads multiline double-quoted PEM", () => {
    const parsed = parseEnvContent(
      'FIREBASE_PRIVATE_KEY="-----BEGIN PRIVATE KEY-----\nABC=\n-----END PRIVATE KEY-----\n"\nCRON_SECRET="abc"\n',
    );
    expect(parsed.FIREBASE_PRIVATE_KEY).toBe(
      "-----BEGIN PRIVATE KEY-----\nABC=\n-----END PRIVATE KEY-----\n",
    );
    expect(parsed.CRON_SECRET).toBe("abc");
  });

  it("unescapes single-line \\n in double quotes", () => {
    const parsed = parseEnvContent(
      'FIREBASE_PRIVATE_KEY="-----BEGIN-----\\nXYZ\\n-----END-----\\n"\n',
    );
    expect(parsed.FIREBASE_PRIVATE_KEY).toBe("-----BEGIN-----\nXYZ\n-----END-----\n");
  });
});
