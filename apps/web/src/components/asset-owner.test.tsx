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
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({ address: live, stakeAddress: "stake1u9liveholder000000000000000000000000000000000000000000" }),
      }),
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
});
