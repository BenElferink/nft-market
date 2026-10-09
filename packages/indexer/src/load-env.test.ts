import { describe, expect, it } from "vitest";
import { parseEnvContent } from "./load-env.ts";

describe("parseEnvContent", () => {
  it("reads multiline double-quoted PEM", () => {
    const parsed = parseEnvContent(
      'DATABASE_SSL_CA="-----BEGIN CERTIFICATE-----\nABC=\n-----END CERTIFICATE-----\n"\nCRON_SECRET="abc"\n',
    );
    expect(parsed.DATABASE_SSL_CA).toBe(
      "-----BEGIN CERTIFICATE-----\nABC=\n-----END CERTIFICATE-----\n",
    );
    expect(parsed.CRON_SECRET).toBe("abc");
  });

  it("unescapes single-line \\n in double quotes", () => {
    const parsed = parseEnvContent(
      'DATABASE_SSL_CA="-----BEGIN-----\\nXYZ\\n-----END-----\\n"\n',
    );
    expect(parsed.DATABASE_SSL_CA).toBe("-----BEGIN-----\nXYZ\n-----END-----\n");
  });
});
