import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { TruncatedAddress } from "./truncated-address";
import { walletPath } from "@/lib/address";

afterEach(cleanup);

describe("TruncatedAddress", () => {
  it("keeps the empty string and percent-encodes odd wallet paths", () => {
    const { rerender } = render(<TruncatedAddress address="" testId="empty" />);
    expect(screen.getByTestId("empty")).toHaveTextContent("");
    expect(screen.getByTestId("empty")).toHaveAttribute("href", "/wallet/cardano");
    rerender(<TruncatedAddress address={"addr 1/x"} testId="odd" />);
    expect(screen.getByTestId("odd")).toHaveAttribute("href", "/wallet/cardano/addr%201%2Fx");
    expect(screen.getByTestId("odd")).toHaveTextContent("addr 1/x");
  });

  it("links to the public wallet page instead of copying", () => {
    const address =
      "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh";
    render(<TruncatedAddress address={address} testId="asset-owner" />);
    const link = screen.getByTestId("asset-owner");
    expect(link).toHaveAttribute("href", walletPath(address));
    expect(link).toHaveTextContent("addr1q9p…tazkyh");
  });
});
