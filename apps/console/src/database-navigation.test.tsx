import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useLocation } from "react-router";
import { DatabaseWorkspace } from "./DatabaseWorkspace";
import { ViewStateProvider } from "./ViewState";

vi.mock("./history", () => ({ History: () => null }));
vi.mock("./api", () => ({ get: vi.fn(async () => ({})) }));

function Location() {
  const location = useLocation();
  return <output data-testid="location">{location.pathname + location.search + location.hash}</output>;
}
function workspace(data: Record<string, unknown> = {}) {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/database"]}>
        <ViewStateProvider><DatabaseWorkspace observation={{ data }} filter="" /></ViewStateProvider>
        <Location />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("database destinations", () => {
  it("selects an index by name and shows its table's sampled indexes", async () => {
    workspace({ storage: { tables: [{ key: "catalogue.assets", relname: "assets" }], indexes: [
      { key: "catalogue.assets_pkey", tableKey: "catalogue.assets", indexrelname: "assets_pkey", relname: "assets" },
      { key: "catalogue.assets_policy", tableKey: "catalogue.assets", indexrelname: "assets_policy", relname: "assets" },
    ] } });
    fireEvent.click(screen.getByRole("button", { name: "Open Storage" }));
    fireEvent.click(screen.getByRole("button", { name: "Inspect assets_pkey" }));
    const related=within(screen.getByRole("table", { name: "Indexes for selected relation" }));
    expect(related.getByText("assets_pkey")).toBeInTheDocument();
    expect(related.getByText("assets_policy")).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/database$/);
  });
  it("labels PostgreSQL 18 vacuum memory as bytes and item identifiers", () => {
    workspace({ capabilities: { status: "partial" }, maintenance: { status: "partial", reason: "Native progress visibility is incomplete", progressVersion: 18, vacuumProgress: [{ pid: 42, phase: "scanning heap", deadTupleBytes: 1024, maxDeadTupleBytes: 8192, deadItemIds: 64 }] } });
    fireEvent.click(screen.getByRole("button", { name: "Open Maintenance" }));
    const table = within(screen.getByRole("table", { name: "Vacuum progress" }));
    expect(table.getByRole("columnheader", { name: "Dead Tuple Bytes" })).toBeInTheDocument();
    expect(table.getByRole("columnheader", { name: "Max Dead Tuple Bytes" })).toBeInTheDocument();
    expect(table.getByRole("columnheader", { name: "Dead Item Ids" })).toBeInTheDocument();
    expect(table.queryByRole("columnheader", { name: "Max Dead Tuples" })).not.toBeInTheDocument();
    expect(screen.getByText(/Native progress visibility is incomplete/)).toBeInTheDocument();
  });

  it.each(["Activity", "Storage", "Maintenance", "Durability"])("opens %s in memory and keeps the URL clean", async (destination) => {
    workspace();
    fireEvent.click(screen.getByRole("button", { name: `Open ${destination}` }));
    expect(screen.getByRole("tab", { name: destination })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/database$/);
    await waitFor(() => expect(screen.getByRole("tab", { name: destination })).toHaveFocus());
  });

  it("starts fresh when the workspace is mounted again", () => {
    const first = workspace();
    fireEvent.click(screen.getByRole("button", { name: "Open Storage" }));
    expect(screen.getByRole("tab", { name: "Storage" })).toHaveAttribute("aria-selected", "true");
    first.unmount();
    workspace();
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/database$/);
  });

  it("preserves zeroes and unavailable evidence in destination metrics", () => {
    workspace({ connections: 0, logicalBytes: null, maintenance: { status: "unavailable", databaseXidAge: 42 }, durability: { archiver: { failedCount: 0 } } });
    expect(within(screen.getByRole("button", { name: "Open Activity" })).getByText("0")).toBeInTheDocument();
    expect(within(screen.getByRole("button", { name: "Open Storage" })).getByText("Unknown")).toBeInTheDocument();
    expect(within(screen.getByRole("button", { name: "Open Maintenance" })).getByText("Unknown")).toBeInTheDocument();
    const durability = within(screen.getByRole("button", { name: "Open Durability" }));
    expect(durability.getByText("0")).toBeInTheDocument();
    expect(durability.getByText("Archive failures since statistics reset")).toBeInTheDocument();
  });

  it("retains named tabs and keyboard navigation with purpose labels", () => {
    workspace();
    const overview = screen.getByRole("tab", { name: "Overview" });
    overview.focus();
    fireEvent.keyDown(overview, { key: "ArrowRight" });
    expect(screen.getByRole("tab", { name: "Activity" })).toHaveFocus();
    expect(screen.getByRole("tab", { name: "Activity" })).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(screen.getByRole("tab", { name: "Activity" }), { key: "End" });
    expect(screen.getByRole("tab", { name: "Durability" })).toHaveFocus();
    fireEvent.keyDown(screen.getByRole("tab", { name: "Durability" }), { key: "Home" });
    expect(overview).toHaveFocus();
    expect(overview).toHaveAttribute("aria-selected", "true");
    expect(within(screen.getByRole("tab", { name: "Storage" })).getByText("Tables & indexes")).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/database$/);
  });
});
