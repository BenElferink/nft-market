import { describe, expect, it } from "vitest";
import {
  CHAIN_CAPABILITIES,
  chainCanUseCardanoWallet,
  cardanoChainPort,
  connectDrawerMode,
} from "./chain-port.ts";
import { CONNECTOR_FOR_CHAIN } from "./wallets.ts";

describe("Cardano layer ports", () => {
  it("lets a Cardano wallet sign only Cardano", () => {
    expect(chainCanUseCardanoWallet("cardano")).toBe(true);
    expect(chainCanUseCardanoWallet("midnight")).toBe(false);
    expect(CHAIN_CAPABILITIES.midnight.nativeConnector).toBe("native");
    expect(CONNECTOR_FOR_CHAIN.cardano).toBe("cip30");
    expect(cardanoChainPort().capabilities.accountModel).toBe("cip1852-stake");
  });

  it("keeps the connect drawer on CIP-30 until another layer is live", () => {
    expect(connectDrawerMode("cardano")).toBe("cip30");
    expect(connectDrawerMode("midnight")).toBe("chain-soon");
  });
});
