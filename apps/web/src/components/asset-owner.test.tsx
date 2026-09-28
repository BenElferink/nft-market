import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { AssetOwner } from "./asset-owner";

const owner =
  "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh";
const live =
  "addr1qx46h2at4w46h2at4w46h2at4w46h2at4w46h2at4w46h2a4guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqjhwqll";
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
