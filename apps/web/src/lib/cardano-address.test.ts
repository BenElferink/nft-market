import { DEFAULT_COLLECTION_OWNER, VENUE_ADDRESSES } from "@aggro/types";
import { describe, expect, it } from "vitest";
import {
  cardanoHexToBech32,
  controlsPayment,
  identityFromAddresses,
  identitySameAccount,
  ownsWalletPage,
  paymentCredentialIsScript,
  sameWallet,
  stakeAddressFrom,
} from "./cardano-address";

const OWNER = DEFAULT_COLLECTION_OWNER;
const SIBLING =
  "addr1qx46h2at4w46h2at4w46h2at4w46h2at4w46h2at4w46h2a4guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqjhwqll";
const STAKE = "stake1ux65w9j86elkh0nfmhrnvyx6qek77sppw2qpzxfur4l5xcqvvc06y";
const ENTERPRISE = "addr1v9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m5qcd9kwq";

describe("cardano address identity", () => {
  it("derives the stake credential from a base payment address", () => {
    expect(stakeAddressFrom(OWNER)).toBe(STAKE);
    expect(stakeAddressFrom(SIBLING)).toBe(STAKE);
    expect(stakeAddressFrom(STAKE)).toBe(STAKE);
    expect(stakeAddressFrom(ENTERPRISE)).toBeNull();
    expect(sameWallet(OWNER, SIBLING)).toBe(true);
    expect(sameWallet(OWNER, ENTERPRISE)).toBe(false);
  });

  it("groups a portfolio by stake but only spends CIP-30 payment addresses", () => {
    const connected = identityFromAddresses({
      address: OWNER,
      stakeAddress: STAKE,
      addresses: [OWNER],
    });
    expect(identitySameAccount(connected, SIBLING)).toBe(true);
    expect(controlsPayment(connected, SIBLING)).toBe(false);
    expect(controlsPayment(connected, OWNER)).toBe(true);
    expect(ownsWalletPage(connected, OWNER)).toBe(true);
    expect(ownsWalletPage(connected, SIBLING)).toBe(false);
    expect(ownsWalletPage(connected, STAKE)).toBe(true);

    const both = identityFromAddresses({ address: OWNER, addresses: [OWNER, SIBLING] });
    expect(controlsPayment(both, SIBLING)).toBe(true);
    expect(ownsWalletPage(both, SIBLING)).toBe(true);
  });

  it("treats the enterprise encoding of the same payment key as spendable", () => {
    const connected = identityFromAddresses({
      address: OWNER,
      stakeAddress: STAKE,
      addresses: [OWNER],
    });
    expect(controlsPayment(connected, ENTERPRISE)).toBe(true);
    expect(identitySameAccount(connected, ENTERPRISE)).toBe(true);
  });

  it("does not treat a mangled stake match as payment control", () => {
    const bob = identityFromAddresses({
      address: OWNER,
      stakeAddress: STAKE,
      addresses: [OWNER],
    });
    expect(identitySameAccount(bob, SIBLING)).toBe(true);
    expect(controlsPayment(bob, SIBLING)).toBe(false);
    expect(ownsWalletPage(bob, SIBLING)).toBe(false);
  });

  it("encodes CIP-30 hex addresses", () => {
    expect(cardanoHexToBech32(OWNER)).toBe(OWNER);
    const hex = "e1" + "aa".repeat(28);
    const bech = cardanoHexToBech32(hex);
    expect(bech?.startsWith("stake1")).toBe(true);
  });

  it("detects script payment credentials so a listing lock is not treated as the owner", () => {
    expect(paymentCredentialIsScript(VENUE_ADDRESSES["jpg-v2-enterprise"])).toBe(true);
    expect(paymentCredentialIsScript(OWNER)).toBe(false);
    expect(paymentCredentialIsScript(ENTERPRISE)).toBe(false);
    expect(paymentCredentialIsScript("addr_seller")).toBe(false);
  });
});
