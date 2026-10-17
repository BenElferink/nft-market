import { describe, expect, it, vi } from "vitest";
import { createSession } from "@/lib/api";

describe("session API", () => {
  it("posts the password as JSON and does not store it in the browser", async () => {
    localStorage.setItem("existing", "keep");
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://localhost");
      if (url.pathname === "/api/session" && init?.method === "POST") {
        return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetchMock);

    const failure = await createSession("owner-secret");

    expect(failure).toBeNull();
    const [url, init] = fetchMock.mock.calls[0] ?? [];
    expect(String(url)).toBe("/api/session");
    expect(init).toMatchObject({
      method: "POST",
      credentials: "include",
      cache: "no-store",
    });
    expect(JSON.parse(String(init?.body))).toEqual({ password: "owner-secret" });
    expect(String(url)).not.toContain("owner-secret");
    expect(document.cookie).not.toContain("owner-secret");
    expect(localStorage.getItem("existing")).toBe("keep");
    expect(localStorage.length).toBe(1);
    expect(sessionStorage.length).toBe(0);
  });

  it("reports a rejected password", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("no", { status: 401 })),
    );
    expect(await createSession("nope")).toBe("rejected");
  });
});
