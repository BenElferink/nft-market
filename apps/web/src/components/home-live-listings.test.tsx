import { afterEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import type { Listing } from "@aggro/types";
import { HomeLiveListings } from "./home-live-listings";
import { hideIntentListings } from "@/lib/spent-listings";

vi.mock("@/components/market-feed-row", () => ({
  MarketListingRow: ({ listing }: { listing: Listing }) => (
    <p>{listing.name}</p>
  ),
}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
const row = (id = "ask"): Listing => ({
  id,
  name: "Current asset",
  chain: "cardano",
  venue: "aggro",
  asset: { policyId: "aa", assetName: "01", unit: "aa01", quantity: "1" },
  utxo: { txHash: "ab", index: 0 },
  seller: "seller",
  collectionPolicyId: "aa",
  image: "",
  priceLovelace: "1000000",
  listedAt: new Date().toISOString(),
});
const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "content-type": "application/json" },
  });

describe("public API live listing reads", () => {
  it("defaults to all active asks including the Go fixture's older listedAt and legacy undated rows", async () => {
    vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-10-17T12:00:00Z"));
    const older = {
      ...row("old-active"),
      name: "Older active ask",
      listedAt: "2026-10-13T12:00:00Z",
    };
    const undated = {
      ...row("undated-active"),
      name: "Undated active ask",
      listedAt: undefined,
    };
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(json([older, undated])));
    render(<HomeLiveListings />);
    expect(await screen.findByText("Older active ask")).toBeInTheDocument();
    expect(screen.getByText("Undated active ask")).toBeInTheDocument();
    expect(screen.getByText("All time")).toBeInTheDocument();
    expect(screen.getByText("2 matching · 2 available")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("live-listings-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "24h" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByText("Older active ask")).not.toBeInTheDocument();
    expect(screen.queryByText("Undated active ask")).not.toBeInTheDocument();
    expect(screen.getByText("0 matching · 2 available")).toBeInTheDocument();
    expect(screen.getByText("1 undated result omitted.")).toBeInTheDocument();
  });
  it("shows a loading state until the bounded remote response is received", async () => {
    let finish!: (response: Response) => void;
    const fetcher = vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          finish = resolve;
        }),
    );
    vi.stubGlobal("fetch", fetcher);
    render(<HomeLiveListings />);
    expect(
      screen.getByRole("region", { name: "Live listings" }),
    ).toHaveAttribute("aria-busy", "true");
    expect(
      screen.getByRole("status", { name: "Loading live listings" }),
    ).toBeInTheDocument();
    finish(json([]));
    expect(
      await screen.findByText("No live listings are available yet."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledOnce();
    expect(screen.getByTestId("live-listings-end")).toHaveTextContent(
      "0 results",
    );
  });

  it("loads and refreshes only the existing listings endpoint", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(json([row()]))
      .mockResolvedValueOnce(json([]));
    vi.stubGlobal("fetch", fetcher);
    render(<HomeLiveListings />);
    expect(await screen.findByText("Current asset")).toBeInTheDocument();
    expect(screen.getByText("1 matching · 1 available")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Refresh live listings" }),
    );
    expect(
      await screen.findByText("No live listings are available yet."),
    ).toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(2);
    for (const [url] of fetcher.mock.calls) {
      expect(new URL(String(url)).pathname).toBe("/listings");
      expect(new URL(String(url)).search).toBe("");
    }
  });

  it("retries a failed read and retains previous results if a refresh fails", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(json({ error: "unavailable" }, 503))
      .mockResolvedValueOnce(json([row()]))
      .mockResolvedValueOnce(json({}, 503));
    vi.stubGlobal("fetch", fetcher);
    render(<HomeLiveListings />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Live listings are temporarily unavailable.",
    );
    expect(
      screen.queryByText("No live listings are available yet."),
    ).not.toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Retry live listings" }),
    );
    expect(await screen.findByText("Current asset")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Refresh live listings" }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Showing previous results.",
    );
    expect(screen.getByText("Current asset")).toBeInTheDocument();
    expect(screen.queryByTestId("live-listings-end")).not.toBeInTheDocument();
  });

  it("aborts on unmount and ignores a late response", async () => {
    let finish!: (response: Response) => void;
    const fetcher = vi
      .fn<(url: unknown, input: RequestInit) => Promise<Response>>()
      .mockImplementation(
        () =>
          new Promise<Response>((resolve) => {
            finish = resolve;
          }),
      );
    vi.stubGlobal("fetch", fetcher);
    const view = render(<HomeLiveListings />);
    const signal = fetcher.mock.calls[0][1].signal!;
    view.unmount();
    expect(signal.aborted).toBe(true);
    await act(async () => {
      finish(json([row()]));
    });
    expect(screen.queryByText("Current asset")).not.toBeInTheDocument();
  });

  it("uses arrival time for client reads so newly listed asks are not hidden by an older server render", async () => {
    const before = Date.now();
    vi.spyOn(Date, "now").mockReturnValue(before);
    let finish!: (response: Response) => void;
    vi.stubGlobal(
      "fetch",
      vi.fn(
        () =>
          new Promise<Response>((resolve) => {
            finish = resolve;
          }),
      ),
    );
    render(<HomeLiveListings />);
    const listing = {
      ...row(),
      listedAt: new Date(before + 30_000).toISOString(),
    };
    vi.mocked(Date.now).mockReturnValue(before + 60_000);
    finish(json([listing]));
    expect(await screen.findByText("Current asset")).toBeInTheDocument();
    expect(screen.getByText("1 matching · 1 available")).toBeInTheDocument();
  });

  it("updates counts and removes locally consumed asks before virtualizing", async () => {
    const listing = row(crypto.randomUUID());
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(json([listing])));
    render(<HomeLiveListings />);
    expect(await screen.findByText("Current asset")).toBeInTheDocument();
    act(() =>
      hideIntentListings({
        build: { action: "buy", listings: [listing] },
      } as Parameters<typeof hideIntentListings>[0]),
    );
    await waitFor(() =>
      expect(screen.queryByText("Current asset")).not.toBeInTheDocument(),
    );
    expect(screen.getByText("0 matching · 0 available")).toBeInTheDocument();
  });
});
