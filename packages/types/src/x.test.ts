import { describe, expect, it } from "vitest";
import { DEFAULT_COLLECTION_TWITTER } from "./constants.ts";
import { isDefaultCollectionTwitter, xProfileUrl, xUsername } from "./x.ts";

describe("x username", () => {
  it("accepts handles, @handles, and profile URLs", () => {
    expect(xUsername("BenElferink")).toBe("BenElferink");
    expect(xUsername("@aggro")).toBe("aggro");
    expect(xUsername("https://x.com/aggro")).toBe("aggro");
    expect(xUsername("https://twitter.com/BenElferink")).toBe("BenElferink");
    expect(xUsername("https://evil.test/aggro")).toBeUndefined();
    expect(xUsername("not a handle")).toBeUndefined();
  });

  it("builds https://x.com URLs and treats the platform default as default", () => {
    expect(xProfileUrl("@aggro")).toBe("https://x.com/aggro");
    expect(xProfileUrl(undefined)).toBe(`https://x.com/${DEFAULT_COLLECTION_TWITTER}`);
    expect(isDefaultCollectionTwitter(DEFAULT_COLLECTION_TWITTER)).toBe(true);
    expect(isDefaultCollectionTwitter("https://x.com/BenElferink")).toBe(true);
    expect(isDefaultCollectionTwitter("aggro")).toBe(false);
  });
});
