import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { CollectionSyncStatus } from "./collection-sync-status";
import { MockWalletSession } from "./wallet-session";

const refresh = vi.fn();

vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh }),
}));

afterEach(() => {
  cleanup();
  refresh.mockReset();
  vi.restoreAllMocks();
});

describe("CollectionSyncStatus", () => {
  it("disables resync while indexing or queued", () => {
    const { rerender } = render(
      <CollectionSyncStatus policyId="aa" chain="cardano" assetsComplete={false} />,
    );
    expect(screen.getByTestId("collection-resync")).toBeDisabled();
    expect(screen.getByTestId("collection-sync")).toHaveTextContent("Indexing");

    rerender(
      <CollectionSyncStatus
        policyId="aa"
        chain="cardano"
        assetsComplete={true}
        syncStatus="queued"
      />,
    );
    expect(screen.getByTestId("collection-resync")).toBeDisabled();
    expect(screen.getByTestId("collection-sync")).toHaveTextContent("Queued");
  });

  it("enables resync when complete and idle", () => {
    render(
      <CollectionSyncStatus
        policyId="aa"
        chain="cardano"
        assetsComplete={true}
        lastSyncedAt="2026-09-20T08:00:00.000Z"
      />,
    );
    expect(screen.getByTestId("collection-resync")).toBeEnabled();
    expect(screen.getByTestId("collection-sync")).toHaveTextContent("Complete");
    expect(screen.getByText("Complete")).toHaveClass("text-up");
    expect(screen.getByText("Complete").title).toContain("Chain indexer: catalog complete");
    expect(screen.getByText("Complete").title).toContain("chain policy sync");
    expect(screen.queryByText(/ago/)).toBeNull();
  });

  it("posts to the resync API when clicked", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue({
      ok: true,
      json: async () => ({ queued: true }),
    } as Response);
    render(
      <MockWalletSession
        address="addr1test"
        signPayload={async () => ({ signature: "aa", key: "bb" })}
      >
        <CollectionSyncStatus policyId="aa" chain="cardano" assetsComplete={true} />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("collection-resync"));
    await vi.waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith("/api/collections/cardano/aa/resync", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ signature: "aa", key: "bb" }),
      });
    });
    expect(refresh).toHaveBeenCalled();
  });
});
