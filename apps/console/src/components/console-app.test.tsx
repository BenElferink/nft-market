import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ConsoleApp } from "@/components/console-app";

vi.mock("next/dynamic", () => ({
  default: () =>
    function ChartsStub() {
      return <p>Charts</p>;
    },
}));

describe("console session gate", () => {
  it("returns to the password form on 401 and does not request cluster data", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), "http://localhost");
      if (url.pathname === "/api/session") return new Response("no", { status: 401 });
      return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetchMock);
    window.history.replaceState(null, "", "/");

    render(<ConsoleApp />);

    expect(await screen.findByLabelText("Password")).toBeInTheDocument();
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes("/api/cluster"))).toBe(false);
    expect(window.location.pathname).toBe("/login/");
  });
});
