import { SERVICE_ADDRESS } from "@aggro/types";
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
    render(<TruncatedAddress address={SERVICE_ADDRESS} testId="asset-owner" />);
    const link = screen.getByTestId("asset-owner");
    expect(link).toHaveAttribute("href", walletPath(SERVICE_ADDRESS));
    expect(link).toHaveTextContent("addr1q9k…lm56p9");
  });
});
