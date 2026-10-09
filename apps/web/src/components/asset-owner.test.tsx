import { SERVICE_ADDRESS } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { AssetOwner } from "./asset-owner";

const owner = SERVICE_ADDRESS;
const live =
  "addr1qxfrw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsy4cypg";
const unit = `${"a".repeat(56)}01`;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("AssetOwner", () => {
  it("shows the indexed seller and stake, then replaces them with the live holder", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({ address: live, stakeAddress: "stake1u9liveholder000000000000000000000000000000000000000000" }),
      }),
    );
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", owner);
    expect(screen.getByTestId("asset-stake")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", live));
    expect(screen.getByTestId("asset-stake")).toHaveAttribute(
      "title",
      "stake1u9liveholder000000000000000000000000000000000000000000",
    );
  });
});
