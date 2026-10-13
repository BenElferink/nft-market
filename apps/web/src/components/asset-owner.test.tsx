import { SERVICE_ADDRESS } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { AssetOwner } from "./asset-owner";
import { stakeAddressFrom } from "@/lib/cardano-address";

const owner = SERVICE_ADDRESS;
const live =
  "addr1qxfrw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsy4cypg";
const unit = `${"a".repeat(56)}01`;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("AssetOwner", () => {
  it("shows the indexed seller stake, then replaces it with the live holder stake", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(async () => new Response(JSON.stringify({ address: live, stakeAddress: "stake1u9liveholder000000000000000000000000000000000000000000" }), { headers: { "content-type": "application/json" } })),
    );
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", stakeAddressFrom(owner));
    await waitFor(() =>
      expect(screen.getByTestId("asset-owner")).toHaveAttribute(
        "title",
        "stake1u9liveholder000000000000000000000000000000000000000000",
      ),
    );
  });

  it("uses the new indexed fallback when switching assets and the new live lookup fails", async () => {
    const fetcher = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: live, stakeAddress: "stake1previous-holder" }), { headers: { "content-type": "application/json" } }))
      .mockImplementationOnce(async () => new Response('{"error":"Holder lookup unavailable."}', { status: 503, headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    const { rerender } = render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", "stake1previous-holder"));
    rerender(<AssetOwner chain="cardano" unit={`${"b".repeat(56)}02`} fallback={owner} />);
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", stakeAddressFrom(owner)));
  });
});
