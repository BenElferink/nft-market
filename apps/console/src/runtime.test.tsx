import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { ResponseFor } from "./api";
import { RuntimeEvidence } from "./RuntimeEvidence";
type Runtime = ResponseFor<"/api/v1/runtime">;
function fixture(): Runtime {
  const at = new Date().toISOString();
  return {
    schemaVersion: 1,
    platform: "render",
    readOnly: true,
    sources: {
      provider: {
        source: "postgresql-shared-admission",
        status: "ok",
        sampledAt: at,
        checkedAt: at,
        reason: "",
        data: {
          items: [
            {
              network: "mainnet",
              provider: "ogmios",
              requests_admitted: 0,
              requests_rejected: 3,
              sessions_admitted: 4,
              sessions_rejected: 2,
              active_sessions: 1,
            },
          ],
        },
      },
      renderPlatform: {
        source: "render-native",
        status: "unavailable",
        sampledAt: null,
        checkedAt: at,
        reason: "Native evidence unavailable",
        data: null,
      },
      activation: {
        source: "process",
        status: "partial",
        sampledAt: null,
        checkedAt: at,
        reason: "",
        data: { consoleMarketIsLive: false },
      },
    },
  };
}
describe("focused provider evidence", () => {
  it("exposes independent request and session counters without infrastructure panels", () => {
    render(
      <MemoryRouter>
        <RuntimeEvidence data={fixture()} view="providers" />
      </MemoryRouter>,
    );
    const table = within(
      screen.getByRole("table", { name: "Shared provider admission" }),
    );
    for (const name of [
      "Requests admitted",
      "Requests rejected",
      "Sessions admitted",
      "Sessions rejected",
    ])
      expect(
        table.getByRole("columnheader", { name: new RegExp(name, "i") }),
      ).toBeInTheDocument();
    expect(table.getByText("0")).toBeInTheDocument();
    expect(table.getByText("4")).toBeInTheDocument();
    expect(table.getByText("2")).toBeInTheDocument();
    expect(
      screen.queryByRole("region", { name: "Trading activation boundary" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("region", { name: "Render platform evidence" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
  it("preserves source clocks, historical warnings, and refresh errors", () => {
    const data = fixture();
    data.sources.provider.status = "stale";
    render(
      <MemoryRouter>
        <RuntimeEvidence
          data={data}
          view="providers"
          error="Source refresh failed"
        />
      </MemoryRouter>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Source refresh failed",
    );
    expect(screen.getByText(/Historical values below/)).toBeInTheDocument();
    expect(screen.getByText(/Observed 0s ago/)).toBeInTheDocument();
  });
  it("keeps a missing provider sample explicitly unknown", () => {
    const data = fixture();
    data.sources.provider.data = null;
    data.sources.provider.status = "unavailable";
    render(
      <MemoryRouter>
        <RuntimeEvidence data={data} view="providers" />
      </MemoryRouter>,
    );
    expect(
      screen.getByRole("region", { name: "Provider admission" }),
    ).toHaveTextContent("Values remain unknown");
  });
});
