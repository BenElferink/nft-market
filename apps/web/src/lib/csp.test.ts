import { describe, expect, it } from "vitest";
import { contentSecurityPolicy } from "./csp";

describe("storefront CSP", () => {
  it("restricts scripts and connections while permitting catalog media", () => {
    const csp = contentSecurityPolicy("random-nonce", "https://api.aggro.pro");
    expect(csp).toContain("script-src 'self' 'nonce-random-nonce' 'strict-dynamic'");
    expect(csp).toContain("connect-src 'self' https://api.aggro.pro;");
    expect(csp).toContain("img-src 'self' https: data: blob: https://api.aggro.pro;");
    expect(csp).toContain("frame-src 'self' https://api.aggro.pro;");
    expect(csp).not.toContain("mypinata.cloud");
    expect(csp).not.toMatch(/frame-src[^;]*(?:https:;|\*|unsafe)/);
    expect(csp).toContain("object-src 'none'");
    expect(csp).not.toContain("'unsafe-eval'");
    expect(csp).not.toMatch(/script-src[^;]*unsafe-inline/);
    expect(() => contentSecurityPolicy("a'; script-src *", "https://api.aggro.pro")).toThrow();
    expect(() => contentSecurityPolicy("nonce", "javascript:alert(1)")).toThrow();
  });
  it("permits local development API/HMR without broadening production", () => {
    expect(contentSecurityPolicy("nonce", "http://127.0.0.1:8080", true)).toContain("http://127.0.0.1:8080");
    expect(contentSecurityPolicy("nonce", "http://127.0.0.1:8080", true)).toContain("img-src 'self' https: data: blob: http://127.0.0.1:8080;");
    expect(contentSecurityPolicy("nonce", "http://127.0.0.1:8080", true)).toContain("media-src 'self' https: blob: http://127.0.0.1:8080;");
    expect(() => contentSecurityPolicy("nonce", "http://remote.example:8080")).toThrow();
  });
});
