import { describe, expect, it } from "vitest";
import {
  CHAIN_CAPABILITIES,
  chainCanUseCardanoWallet,
  cardanoChainPort,
  connectDrawerMode,
} from "./chain-port.ts";
import { CONNECTOR_FOR_CHAIN } from "./wallets.ts";

describe("UTXO chain ports", () => {
  it("lets a Cardano wallet sign only Cardano", () => {
    expect(chainCanUseCardanoWallet("cardano")).toBe(true);
    expect(chainCanUseCardanoWallet("bitcoin")).toBe(false);
    expect(chainCanUseCardanoWallet("dogecoin")).toBe(false);
    expect(CHAIN_CAPABILITIES.bitcoin.nativeConnector).toBe("psbt");
    expect(CHAIN_CAPABILITIES.dogecoin.nativeConnector).toBe("psbt");
    expect(CONNECTOR_FOR_CHAIN.cardano).toBe("cip30");
    expect(cardanoChainPort().capabilities.accountModel).toBe("cip1852-stake");
  });

  it("keeps the connect drawer on CIP-30 until another UTXO chain is live", () => {
    expect(connectDrawerMode("cardano")).toBe("cip30");
    expect(connectDrawerMode("bitcoin")).toBe("chain-soon");
    expect(connectDrawerMode("dogecoin")).toBe("chain-soon");
  });
});
