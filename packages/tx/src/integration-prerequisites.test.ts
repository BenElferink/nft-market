// @vitest-environment node
import { describe, expect, it } from "vitest";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

const local = "postgresql://aggro_ci:private-password@127.0.0.1:5432/aggro_go_ci";

describe("database-backed transaction integration prerequisites", () => {
  it("allows an explicit local opt-out only outside required CI runs", () => {
    expect(databaseBackedIntegrationEnabled({})).toBe(false);
    for (const env of [{ CI: "true" }, { GITHUB_ACTIONS: "true" }, { REQUIRE_TX_DATABASE: "1" }]) {
      expect(() => databaseBackedIntegrationEnabled(env)).toThrow("CI must not skip");
      expect(() => databaseBackedIntegrationEnabled({ ...env, TEST_DATABASE_URL: "" })).toThrow("CI must not skip");
    }
  });

  it("accepts supported local PostgreSQL URLs in required runs", () => {
    for (const host of ["localhost", "127.0.0.1", "[::1]"]) for (const scheme of ["postgres", "postgresql"]) {
      expect(databaseBackedIntegrationEnabled({ CI: "true", TEST_DATABASE_URL: `${scheme}://aggro_ci@${host}:5432/aggro_go_ci` })).toBe(true);
    }
  });

  it("rejects unsafe or ambiguous reset targets without exposing credentials", () => {
    for (const raw of ["invalid", local.replace("127.0.0.1", "database.example"), local.replace("aggro_go_ci", "production"),
      local.replace("postgresql:", "https:"), `${local}?host=remote.example`, `${local}?`, `${local}#fragment`]) {
      try {
        databaseBackedIntegrationEnabled({ TEST_DATABASE_URL: raw });
        throw new Error("unsafe URL accepted");
      } catch (error) {
        expect(String(error)).toContain("isolated loopback aggro_go_ci");
        expect(String(error)).not.toContain("private-password");
      }
    }
  });
});
