import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ErrorsView } from "@/components/errors-view";
import { LoginForm, LoginScreen } from "@/components/login-form";
import { SeriesCharts } from "@/components/series-charts";
import type { ErrorPage, SeriesSnapshot } from "@/lib/types";

const emptyErrors = (): ErrorPage => ({ errors: [], omitted: 0 });

describe("errors and login", () => {
  it("puts pipeline and state filters in the errors query", () => {
    window.history.replaceState(null, "", "/errors/");
    render(<ErrorsView page={emptyErrors()} pipeline="" state="" />);
    fireEvent.change(screen.getByLabelText("Pipeline"), { target: { value: "asset" } });
    expect(`${window.location.pathname}${window.location.search}`).toBe("/errors/?pipeline=asset");
  });

  it("shows an empty filter result and a missing list differently", () => {
    const { rerender } = render(<ErrorsView page={emptyErrors()} pipeline="asset" state="parked" />);
    expect(screen.getByText("No errors for Asset, Parked.")).toBeInTheDocument();
    rerender(<ErrorsView page={{ errors: null, omitted: 0 }} pipeline="" state="" />);
    expect(screen.getByText("Error list unavailable.")).toBeInTheDocument();
  });

  it("signs in without writing the password into storage", async () => {
    const fetchMock = viFetch();
    render(<LoginForm onSuccess={() => {}} />);
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "owner-secret" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeEnabled();
    expect(screen.getByLabelText("Password")).toHaveValue("");
    expect(JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body))).toEqual({ password: "owner-secret" });
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ credentials: "include" });
    expect(localStorage.length).toBe(0);
    expect(document.cookie).not.toContain("owner-secret");
  });

  it("does not describe the session cookie on the login card", () => {
    render(<LoginScreen onSuccess={() => {}} />);
    const card = document.querySelector(".login-card");
    const text = card?.textContent ?? "";
    expect(screen.getByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(text).not.toContain("Read-only access to cluster and indexer status");
    expect(text).not.toContain("The session stays in an HttpOnly cookie");
    expect(text).not.toContain("HttpOnly");
  });

  it("shows a rejected password", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("no", { status: 401 })));
    render(<LoginForm onSuccess={() => {}} />);
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "nope" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Password rejected.");
  });
});

describe("charts", () => {
  it("does not draw usage when the metrics source is unavailable", () => {
    const series: SeriesSnapshot = {
      range: "1h",
      source: "unavailable",
      points: [{ t: "2026-06-15T12:00:00Z", cpuMillis: 0, memoryBytes: 0, diskUsedBytes: 0 }],
      omitted: 0,
    };
    render(<SeriesCharts series={series} selected="1h" />);
    expect(screen.getByText(/Metrics source unavailable/)).toBeInTheDocument();
    expect(screen.queryByText("Latest 0 m")).toBeNull();
  });

  it("labels null samples as unknown", () => {
    const series: SeriesSnapshot = {
      range: "24h",
      source: "samples",
      points: [{ t: "2026-06-15T12:00:00Z", cpuMillis: null, memoryBytes: null, diskUsedBytes: null }],
      omitted: 0,
    };
    render(<SeriesCharts series={series} selected="24h" />);
    expect(screen.getByText(/console samples/)).toBeInTheDocument();
    expect(screen.getAllByText(/Latest Unknown/).length).toBeGreaterThan(0);
    expect(screen.queryByText(/Latest 0 m/)).toBeNull();
  });
});

function viFetch() {
  const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    if (init?.method === "POST") return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
    return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}
