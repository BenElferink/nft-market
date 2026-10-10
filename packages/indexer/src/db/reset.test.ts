import { describe, expect, it } from "vitest";
import { clearDatabaseAllowed } from "./reset.ts";

describe("clearDatabaseAllowed", () => {
  it("allows loopback and refuses a remote database", () => {
    expect(clearDatabaseAllowed("postgresql://aggro:aggro@127.0.0.1:5432/aggro")).toBe(true);
    expect(clearDatabaseAllowed("postgresql://aggro:aggro@localhost:5432/aggro")).toBe(true);
    expect(clearDatabaseAllowed("postgresql://aggro_app:secret@34.1.2.3:5432/aggro")).toBe(false);
    expect(clearDatabaseAllowed("postgresql://aggro:aggro@127.0.0.1/aggro?host=34.1.2.3")).toBe(false);
    expect(clearDatabaseAllowed("postgresql://aggro:aggro@127.0.0.1/aggro?hostaddr=10.0.0.5")).toBe(false);
    expect(clearDatabaseAllowed("postgresql://aggro:aggro@127.0.0.1/aggro?host=localhost")).toBe(true);
    expect(clearDatabaseAllowed("not a url")).toBe(false);
  });
});
