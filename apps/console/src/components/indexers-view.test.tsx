import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { IndexersView, PolicyList } from "@/components/indexers-view";
import { MarketView } from "@/components/market-view";
import { PolicyView } from "@/components/policy-view";
import type { IndexersSnapshot, MarketDetail, PolicyDetail, PolicyPage } from "@/lib/types";

const indexers = (): IndexersSnapshot => ({
  omitted: 0,
  chain: {
    height: 100,
    slot: 200,
    hash: "abc",
    updatedAt: "2026-06-15T12:00:00.000Z",
    tipSlot: null,
    lagSlots: null,
    stabilitySlots: 2160,
    history: { height: 90, slot: 180, coveredSlot: 150, hash: null },
    repair: { state: "idle", height: null, slot: null, targetHeight: null, targetSlot: null },
    shards: [{ shard: "0", currentPolicy: "ff00", leaseUntil: null }],
    queues: {
      discover: { ready: 1, leased: 0, delayed: 0, unfinished: 1 },
      policy: { ready: null, leased: null, delayed: null, unfinished: null },
      asset: { ready: 0, leased: 0, delayed: 0, unfinished: 0 },
    },
    windows: { open: 2, pendingAssets: 4 },
    errors: { retryable: 3, parked: 1 },
    catalog: { incomplete: 5, gapParked: 0 },
  },
  market: {
    queues: {
      market: { ready: 0, leased: 0, delayed: 0, unfinished: 0 },
      item: { ready: 2, leased: 1, delayed: 0, unfinished: 3 },
    },
    errors: { retryable: null, parked: 0 },
    addresses: [{ address: "addr1venue", createdSlot: 50, spentSlot: null, targetSlot: 100, openWindows: 1, pending: 2 }],
  },
});

describe("indexer views", () => {
  it("shows block, slot, unknown tip lag, queues, and a policy drill-down link", () => {
    render(<IndexersView summary={indexers()} />);
    expect(screen.getByText("Block").nextElementSibling).toHaveTextContent("100");
    expect(screen.getByText("Tip is unavailable, so lag is unknown.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Discover" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Policy" })).toHaveTextContent(/incomplete|Policy/);
    expect(screen.getByText("Queue counts are incomplete.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Asset" }).closest("section")).toHaveTextContent("Idle");
    const policy = screen.getByRole("link", { name: "ff00" });
    expect(policy).toHaveAttribute("href", "/indexers/chain/policies/ff00/");
    const venue = screen.getByRole("link", { name: "addr1venue" });
    expect(venue).toHaveAttribute("href", "/indexers/market/addr1venue/");
    expect(screen.getByText("Progress unknown")).toBeInTheDocument();
  });

  it("shows an empty venue list without inventing one", () => {
    const summary = indexers();
    if (summary.market) summary.market.addresses = [];
    render(<IndexersView summary={summary} />);
    expect(screen.getByText("No venues reported.")).toBeInTheDocument();
  });

  it("links policies and withholds unknown progress", () => {
    const page: PolicyPage = {
      omitted: 0,
      nextCursor: null,
      policies: [
        {
          policy: "aa11",
          pendingAssets: null,
          openWindows: 1,
          progress: null,
          assetsComplete: null,
          cursorSlot: 10,
          gapParked: 0,
          syncStatus: null,
          errors: 2,
        },
      ],
    };
    render(<PolicyList page={page} canGoBack={false} onBack={() => {}} onNext={() => {}} />);
    expect(screen.getByRole("link", { name: "aa11" })).toHaveAttribute("href", "/indexers/chain/policies/aa11/");
    expect(screen.getByText("Progress unknown")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "No further policies" })).toBeDisabled();
  });

  it("drills a policy into windows and pending assets", () => {
    const detail: PolicyDetail = {
      policy: "aa11",
      omitted: 0,
      windows: [{ id: "w1", startSlot: 1, endSlot: 2, pending: 4, completed: 0, progress: 0 }],
      errors: [],
    };
    render(<PolicyView detail={detail} />);
    expect(screen.getByRole("heading", { name: "Windows and pending assets" })).toBeInTheDocument();
    expect(screen.getByText("4")).toBeInTheDocument();
    expect(screen.getByText("0%")).toBeInTheDocument();
    expect(screen.getByText("No errors on this policy.")).toBeInTheDocument();
  });

  it("does not draw a spent stream from a null cursor", () => {
    const detail: MarketDetail = {
      address: "addr1venue",
      createdSlot: 0,
      spentSlot: null,
      tipSlot: 100,
      windows: [],
      errors: null,
      omitted: 0,
    };
    render(<MarketView detail={detail} />);
    expect(screen.getByText("0%")).toBeInTheDocument();
    expect(screen.getAllByText("Progress unknown").length).toBeGreaterThan(0);
    expect(screen.getByText("Error list unavailable.")).toBeInTheDocument();
    expect(screen.getByText("No open windows for this venue.")).toBeInTheDocument();
  });
});
