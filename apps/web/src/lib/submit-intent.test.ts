import { SERVICE_ADDRESS, type Listing, type TxIntent } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { APIError, type Validation } from "@aggro/api";
import { pendingTransaction, type RecoveryLookup } from "./pending-transaction";
import { evaluateSubmit, sameIntentAction } from "./submit-intent";

afterEach(() => { sessionStorage.clear(); vi.restoreAllMocks(); });

const intent: TxIntent = {
  kind: "buy",
  venue: "aggro",
  description: "Buy Hero",
  aggroService: true,
  payouts: [],
  notes: [],
};

describe("evaluateSubmit", () => {
  it("asks a guest to connect even if a mainnet address is sitting on the form", async () => {
    expect(
      await evaluateSubmit({
        intent,
        connected: false,
        address: SERVICE_ADDRESS,
        networkId: 1,
        appNetwork: "mainnet",
      }),
    ).toEqual({ status: "need-wallet" });
  });

  it("rejects a mainnet wallet on preview", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: SERVICE_ADDRESS,
      networkId: 1,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/preview/i);
    expect(result.status === "error" && result.message).toMatch(/mainnet/i);
  });

  it("needs a CIP-30 sign API after the network matches", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: "addr_test1qz0",
      networkId: 0,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/cannot sign/i);
  });

  it("signs list/buy/offer when Evolution build and CIP-30 are injected", async () => {
    for (const kind of ["buy", "list", "offer"] as const) {
      const result = await evaluateSubmit({
        intent: { ...intent, kind },
        connected: true,
        address: "addr_test1qz0",
        networkId: 0,
        appNetwork: "preview",
        walletApi: {
          signTx: async () => "aabb",
        },
        hooks: {
          buildUnsigned: async () => ({ cbor: "deadbeef", hash: "11".repeat(32) }),
          validateUnsigned: async () => validValidation(),
          submitSigned: async () => ({ hash: "11".repeat(32) }),
          transactionStatus: async () => ({ confirmed: true }),
        },
      });
      expect(result).toMatchObject({ status: "ok" });
      expect(result.status === "ok" && result.message).toMatch(/confirmed/i);
    }
  });

  it("rejects a preview wallet on mainnet", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: "addr_test1qz0",
      networkId: 0,
      appNetwork: "mainnet",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/mainnet/i);
  });

  it("rejects an undetectable wallet network", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: "not-an-address",
      networkId: null,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(
      /could not detect/i,
    );
  });

  it("refuses to sign a non-Cardano UTXO intent with CIP-30", async () => {
    const result = await evaluateSubmit({
      intent: { ...intent, chain: "midnight" },
      connected: true,
      address: "addr_test1qz0",
      networkId: 0,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/native/i);
    expect(result.status === "error" && result.message).toMatch(/cannot sign/i);
  });
});

function validValidation(): Validation { return { bodyHash: "11".repeat(32), expiresAtSlot: "400", requiredKeys: ["aa".repeat(28)], confirmation: { serviceLovelace: "0", sellerLovelace: "0", royaltyLovelace: "0", nftDepositLovelace: "0", askLovelace: "0", bidLovelace: "0" } }; }

it("does not sign when validated migration prices differ from the selected asks",async()=>{
 const f=submitFixture();
 const migration:TxIntent={...intent,kind:"migrate",payouts:[{address:"",lovelace:"17000000",label:"Ask",side:"info"},{address:"",lovelace:"29000000",label:"Ask",side:"info"}]};
 f.validateUnsigned.mockResolvedValue({...validValidation(),confirmation:{...validValidation().confirmation,askLovelace:"17000000"}});
 expect(await evaluateSubmit({...f.opts,intent:migration})).toMatchObject({status:"error",message:expect.stringMatching(/confirmation amounts changed/i)});
 expect(f.signTx).not.toHaveBeenCalled();
});
function submitFixture() {
 const signTx = vi.fn(async () => "aabb"), submitSigned = vi.fn(async () => ({ hash: "11".repeat(32) })), validateUnsigned = vi.fn(async () => validValidation());
 return { signTx, submitSigned, validateUnsigned, opts: { intent, connected: true, address: SERVICE_ADDRESS, networkId: 1 as const, appNetwork: "mainnet" as const, walletApi: { signTx }, hooks: { buildUnsigned: async () => ({ cbor: "deadbeef", hash: "11".repeat(32) }), validateUnsigned, submitSigned, transactionStatus: async () => ({confirmed:false}) } } };
}
describe("staged workflow signing journal", () => {
 it("validates workflow proof before opening a signature", async () => {
  const fixture=submitFixture();
  const result=await evaluateSubmit({...fixture.opts,observer:{beforeSign:()=>{throw new Error("Recovery proof changed");}}});
  expect(result).toMatchObject({status:"error",message:"Recovery proof changed"});
  expect(fixture.signTx).not.toHaveBeenCalled();
  expect(fixture.submitSigned).not.toHaveBeenCalled();
  expect(pendingTransaction(SERVICE_ADDRESS)).toBeNull();
 });
 it("fences an asynchronous workflow check before signing", async () => {
  const fixture=submitFixture();let current=true;
  const result=await evaluateSubmit({...fixture.opts,isCurrent:()=>current,observer:{beforeSign:async()=>{current=false;}}});
  expect(result).toMatchObject({status:"error",message:expect.stringMatching(/session changed/)});
  expect(fixture.signTx).not.toHaveBeenCalled();expect(fixture.submitSigned).not.toHaveBeenCalled();
 });
 it("persists the original signed journal before workflow bookkeeping and submission", async () => {
  const fixture=submitFixture();
  const onSigned=vi.fn(async submission=>{
   expect(submission).toMatchObject({hash:"11".repeat(32),cbor:"deadbeef",intent,wallet:{changeAddress:SERVICE_ADDRESS}});
   expect(pendingTransaction(SERVICE_ADDRESS)).toMatchObject({hash:submission.hash,request:{cbor:"deadbeef",witnesses:"aabb"}});
   expect(fixture.submitSigned).not.toHaveBeenCalled();
  });
  expect(await evaluateSubmit({...fixture.opts,observer:{onSigned}})).toMatchObject({status:"pending"});
  expect(onSigned).toHaveBeenCalledOnce();expect(fixture.submitSigned).toHaveBeenCalledOnce();
 });
 it("keeps the identical signed body recoverable if workflow persistence fails", async () => {
  const fixture=submitFixture();
  expect(await evaluateSubmit({...fixture.opts,observer:{onSigned:()=>{throw new Error("Progress could not be saved");}}})).toMatchObject({status:"error",message:"Progress could not be saved"});
  expect(pendingTransaction(SERVICE_ADDRESS)).toMatchObject({hash:"11".repeat(32),request:{cbor:"deadbeef",witnesses:"aabb"}});
  expect(fixture.signTx).toHaveBeenCalledOnce();expect(fixture.submitSigned).not.toHaveBeenCalled();
 });
 it("retains workflow evidence without submitting after a wallet change in its prompt", async () => {
  const fixture=submitFixture();let current=true;
  fixture.signTx.mockImplementationOnce(async()=>{current=false;return "aabb";});
  const onSigned=vi.fn();
  expect(await evaluateSubmit({...fixture.opts,isCurrent:()=>current,observer:{onSigned}})).toMatchObject({status:"pending",hash:"11".repeat(32)});
  expect(onSigned).toHaveBeenCalledOnce();expect(fixture.submitSigned).not.toHaveBeenCalled();
 });
});
describe("checkout cancellation when the wallet session changes", () => {
 it("does not open signing after the wallet changes during a delayed build", async () => {
  const f = submitFixture();
  let current = true;
  let finishBuild!: (built: { cbor: string; hash: string }) => void;
  const build = vi.fn(() => new Promise<{ cbor: string; hash: string }>(resolve => { finishBuild = resolve; }));
  const result = evaluateSubmit({ ...f.opts, isCurrent: () => current, hooks: { ...f.opts.hooks, buildUnsigned: build } });
  await vi.waitFor(() => expect(build).toHaveBeenCalledOnce());
  current = false;
  finishBuild({ cbor: "deadbeef", hash: "11".repeat(32) });
  expect(await result).toMatchObject({ status: "error", message: expect.stringMatching(/changed|cancel/i) });
  expect(f.signTx).not.toHaveBeenCalled();
  expect(f.submitSigned).not.toHaveBeenCalled();
  expect(pendingTransaction(SERVICE_ADDRESS)).toBeNull();
 });
 it("does not open signing after the wallet changes during delayed validation", async () => {
  const f = submitFixture();
  let current = true;
  let finishValidation!: (validation: Validation) => void;
  f.validateUnsigned.mockImplementation(() => new Promise<Validation>(resolve => { finishValidation = resolve; }));
  const result = evaluateSubmit({ ...f.opts, isCurrent: () => current });
  await vi.waitFor(() => expect(f.validateUnsigned).toHaveBeenCalledOnce());
  current = false;
  finishValidation(validValidation());
  expect(await result).toMatchObject({ status: "error", message: expect.stringMatching(/changed|cancel/i) });
  expect(f.signTx).not.toHaveBeenCalled();
  expect(f.submitSigned).not.toHaveBeenCalled();
  expect(pendingTransaction(SERVICE_ADDRESS)).toBeNull();
 });
 it("preserves an already signed body without submitting after the wallet changes during signing", async () => {
  const f = submitFixture();
  let current = true;
  let finishSignature!: (witnesses: string) => void;
  f.signTx.mockImplementation(() => new Promise<string>(resolve => { finishSignature = resolve; }));
  const result = evaluateSubmit({ ...f.opts, isCurrent: () => current });
  await vi.waitFor(() => expect(f.signTx).toHaveBeenCalledOnce());
  current = false;
  finishSignature("aabb");
  expect((await result).status).not.toBe("ok");
  expect(f.submitSigned).not.toHaveBeenCalled();
  expect(pendingTransaction(SERVICE_ADDRESS)).toMatchObject({
   kind: "market", hash: "11".repeat(32), wallet: SERVICE_ADDRESS,
   request: { cbor: "deadbeef", bodyHash: "11".repeat(32), witnesses: "aabb", intent },
  });
  expect(f.signTx).toHaveBeenCalledOnce();
 });
});
describe("browser validation before CIP-30 signing", () => {
 it("validates the exact unsigned request before opening wallet signing", async () => {
  const f = submitFixture(); f.opts.hooks.transactionStatus = async () => ({ confirmed: true }); const order: string[] = []; f.validateUnsigned.mockImplementation(async () => { order.push("validate"); return validValidation(); }); f.signTx.mockImplementation(async () => { order.push("sign"); return "aabb"; }); f.submitSigned.mockImplementation(async () => { order.push("submit"); return { hash: "11".repeat(32) }; });
  expect((await evaluateSubmit(f.opts)).status).toBe("ok"); expect(order).toEqual(["validate", "sign", "submit"]); expect(f.validateUnsigned).toHaveBeenCalledWith(expect.objectContaining({ cbor: "deadbeef", bodyHash: "11".repeat(32), intent, wallet: expect.objectContaining({ changeAddress: SERVICE_ADDRESS }) })); expect(f.signTx).toHaveBeenCalledWith("deadbeef", true); expect(f.submitSigned).toHaveBeenCalledWith(expect.objectContaining({ unsignedCbor: "deadbeef", witnessCbor: "aabb", request: expect.objectContaining({ bodyHash: "11".repeat(32) }) }));
 });
 for (const mismatch of ["body hash", "service", "seller", "royalty", "NFT deposit", "expiry", "required keys"] as const) it(`rejects ${mismatch} mismatch before wallet signing`, async () => {
  const f = submitFixture(); const result = validValidation(); if (mismatch === "body hash") result.bodyHash = "22".repeat(32); else if (mismatch === "service") result.confirmation.serviceLovelace = "1"; else if (mismatch === "seller") result.confirmation.sellerLovelace = "1"; else if (mismatch === "royalty") result.confirmation.royaltyLovelace = "1"; else if (mismatch === "NFT deposit") result.confirmation.nftDepositLovelace = "1"; else if (mismatch === "expiry") result.expiresAtSlot = "invalid"; else result.requiredKeys = []; f.validateUnsigned.mockResolvedValue(result);
  expect((await evaluateSubmit(f.opts)).status).toBe("error"); expect(f.signTx).not.toHaveBeenCalled(); expect(f.submitSigned).not.toHaveBeenCalled();
 });
 it("does not sign after API validation rejection or stale expiry", async () => { const f = submitFixture(); f.validateUnsigned.mockRejectedValue(new APIError(400,"transaction expired")); expect(await evaluateSubmit(f.opts)).toEqual({ status: "error", message: "transaction expired" }); expect(f.signTx).not.toHaveBeenCalled(); });
 it("reports submit-time expiry after validation/signing without claiming submission", async () => { const f = submitFixture(); f.submitSigned.mockRejectedValue(new APIError(400,"transaction expired")); expect(await evaluateSubmit(f.opts)).toEqual({ status: "error", message: "transaction expired" }); expect(f.signTx).toHaveBeenCalledTimes(1); expect(f.submitSigned).toHaveBeenCalledTimes(1); });
 it("reports wallet rejection without submitting", async () => { const f = submitFixture(); f.signTx.mockRejectedValue(new Error("user rejected")); expect(await evaluateSubmit(f.opts)).toEqual({ status: "error", message: "user rejected" }); expect(f.submitSigned).not.toHaveBeenCalled(); });
});

import { publicAPI } from "./public-api";
describe("default public API submission boundary", () => {
 it("sends unsigned CBOR, validated intent and key witnesses then verifies submitted body hash", async () => {
  const f = submitFixture(); const validate = vi.spyOn(publicAPI, "validateTransaction").mockResolvedValue(validValidation()), submit = vi.spyOn(publicAPI, "submitTransaction").mockResolvedValue({ txHash: "11".repeat(32) });
  try {
   expect((await evaluateSubmit({ ...f.opts, hooks: { buildUnsigned: f.opts.hooks.buildUnsigned, transactionStatus: async () => ({ confirmed: true }) } })).status).toBe("ok");
   expect(validate).toHaveBeenCalledWith({ body: expect.objectContaining({ cbor: "deadbeef", bodyHash: "11".repeat(32) }) }); expect(submit).toHaveBeenCalledWith({ deadlineMs:35000, body: expect.objectContaining({ cbor: "deadbeef", witnesses: "aabb", bodyHash: "11".repeat(32), intent }) });
  } finally { validate.mockRestore(); submit.mockRestore(); }
 });
 it("reports a submitted hash mismatch and never claims success", async () => {
  const f = submitFixture(); const validate = vi.spyOn(publicAPI, "validateTransaction").mockResolvedValue(validValidation()), submit = vi.spyOn(publicAPI, "submitTransaction").mockResolvedValue({ txHash: "22".repeat(32) });
  try { expect(await evaluateSubmit({ ...f.opts, hooks: { buildUnsigned: f.opts.hooks.buildUnsigned } })).toEqual({ status: "error", message: "Submitted transaction body hash changed." }); } finally { validate.mockRestore(); submit.mockRestore(); }
 });
});


describe("ambiguous signed transaction recovery", () => {
 it("retains an acknowledged provider submission until ledger confirmation", async () => {
  const f = submitFixture();
  const status = vi.fn(async () => ({ confirmed: false }));
  f.opts.hooks.transactionStatus = status;
  expect(await evaluateSubmit(f.opts)).toMatchObject({ status: "pending", hash: "11".repeat(32) });
  expect(pendingTransaction(SERVICE_ADDRESS)?.request).toMatchObject({ cbor: "deadbeef", witnesses: "aabb", intent });
  status.mockResolvedValue({ confirmed: true });
  expect(await evaluateSubmit(f.opts)).toMatchObject({ status: "ok", message: expect.stringContaining("confirmed") });
  expect(f.signTx).toHaveBeenCalledOnce();
  expect(f.submitSigned).toHaveBeenCalledOnce();
  expect(pendingTransaction(SERVICE_ADDRESS)).toBeNull();
 });
 it("retains signed CBOR across retries and checks status without rebuilding or signing again", async () => {
  const f=submitFixture();
  const build=vi.fn(f.opts.hooks.buildUnsigned); f.opts.hooks.buildUnsigned=build;
  const status=vi.fn(async()=>({confirmed:false})); f.opts.hooks.transactionStatus=status;
  f.submitSigned.mockRejectedValueOnce(new Error("Response lost after submission"));
  expect(await evaluateSubmit(f.opts)).toMatchObject({status:"pending",hash:"11".repeat(32)});
  const saved=JSON.parse(sessionStorage.getItem(`aggro.pending.v1:${SERVICE_ADDRESS}`)!);
  expect(saved.request).toMatchObject({cbor:"deadbeef",bodyHash:"11".repeat(32),witnesses:"aabb"});
  expect(await evaluateSubmit(f.opts)).toMatchObject({status:"pending"});
  status.mockResolvedValueOnce({confirmed:true});
  expect(await evaluateSubmit(f.opts)).toMatchObject({status:"ok",message:expect.stringContaining("confirmed")});
  expect(status).toHaveBeenCalledWith("11".repeat(32));
  expect(build).toHaveBeenCalledTimes(1);expect(f.signTx).toHaveBeenCalledTimes(1);expect(f.submitSigned).toHaveBeenCalledTimes(1);
  expect(sessionStorage.getItem(`aggro.pending.v1:${SERVICE_ADDRESS}`)).toBeNull();
 });
 it("never treats a different prior confirmed intent as this purchase succeeding",async()=>{
  const f=submitFixture(); f.submitSigned.mockRejectedValueOnce(new Error("offline"));
  expect(await evaluateSubmit(f.opts)).toMatchObject({status:"pending"});
  f.opts.hooks.transactionStatus=async()=>({confirmed:true});
  expect(await evaluateSubmit({...f.opts,intent:{...intent,description:"Buy a different NFT"}})).toMatchObject({status:"error",message:expect.stringContaining("Review this action again")});
  expect(f.signTx).toHaveBeenCalledTimes(1);
 });
 it("does not attempt submission when signed recovery data cannot be stored",async()=>{
  const f=submitFixture();vi.spyOn(sessionStorage,"setItem").mockImplementation(()=>{throw new Error("quota");});
  expect(await evaluateSubmit(f.opts)).toMatchObject({status:"error",message:expect.stringContaining("No submission was attempted")});
  expect(f.signTx).toHaveBeenCalledTimes(1);expect(f.submitSigned).not.toHaveBeenCalled();
 });
});

it("clears an undelivered expired transaction only after authenticated unspent proof, without signing automatically",async()=>{
 const f=submitFixture();f.submitSigned.mockRejectedValueOnce(new Error("not delivered"));
 expect(await evaluateSubmit(f.opts)).toMatchObject({status:"pending"});
 const recover:RecoveryLookup=vi.fn(async entry=>({txHash:entry.hash,expiredUnspent:true}));
 expect(await evaluateSubmit({...f.opts,hooks:{...f.opts.hooks,recoverPending:recover}})).toMatchObject({status:"error",message:expect.stringContaining("expired with all inputs still unspent")});
 expect(f.signTx).toHaveBeenCalledTimes(1);expect(f.submitSigned).toHaveBeenCalledTimes(1);
 expect(sessionStorage.getItem(`aggro.pending.v1:${SERVICE_ADDRESS}`)).toBeNull();
 f.opts.hooks.transactionStatus = async () => ({ confirmed: true });
 expect((await evaluateSubmit(f.opts)).status).toBe("ok");expect(f.signTx).toHaveBeenCalledTimes(2);
});

it("matches pending actions across requotes while distinguishing different builds",async()=>{
 const {sameIntentAction}=await import("./submit-intent");
 const base={kind:"list",chain:"cardano",venue:"aggro",description:"List",aggroService:true,payouts:[{label:"Aggro service fee",lovelace:"5000000"}],notes:[],build:{action:"list",items:[{unit:"aa",priceLovelace:"10000000"}]}} as TxIntent;
 const requoted={...base,payouts:[{label:"Aggro service fee",lovelace:"4000000"}],feeQuote:{id:"new"}} as TxIntent;
 expect(sameIntentAction(base,requoted)).toBe(true);
 expect(sameIntentAction(base,{...requoted,build:{action:"list",items:[{unit:"bb",priceLovelace:"10000000"}]}})).toBe(false);
});

it("matches prepared foreign orders by outref while keeping selected offer NFTs distinct", () => {
  const listing: Listing = { id: "ask", venue: "jpg-v3", chain: "cardano", marketProfile: "jpg-v3-ask", marketAddress: "script", utxo: { txHash: "bb".repeat(32), index: 1 }, asset: { policyId: "aa".repeat(28), assetName: "01", unit: "aa".repeat(28) + "01" }, name: "NFT", image: "", priceLovelace: "50000000", seller: "seller", collectionPolicyId: "aa".repeat(28) };
  const base: TxIntent = { ...intent, venue: "jpg-v3", build: { action: "buy", listings: [listing] } };
  const prepared: TxIntent = { ...base, build: { action: "buy", listings: [{ ...listing, priceLovelace: "51000000", marketTerms: { payouts: [], sellerLovelace: "50000000", royaltyLovelace: "0", venueFeeLovelace: "1000000", depositLovelace: "2000000", escrowLovelace: "2000000", nftDepositLovelace: "2000000" } }] } };
  expect(sameIntentAction(base, prepared)).toBe(true);
  expect(sameIntentAction(base, { ...prepared, build: { action: "buy", listings: [{ ...listing, utxo: { ...listing.utxo, index: 2 } }] } })).toBe(false);
  const offer = { id: "offer", venue: "jpg-v2" as const, kind: "collection" as const, utxo: listing.utxo, policyId: listing.collectionPolicyId, offeror: "offeror", amountLovelace: "50000000" };
  const accept: TxIntent = { ...intent, kind: "accept-offer", venue: "jpg-v2", aggroService: false, build: { action: "accept-offer", offer, assetUnit: listing.asset.unit } };
  expect(sameIntentAction(accept, { ...accept, build: { action: "accept-offer", offer, assetUnit: offer.policyId + "02" } })).toBe(false);
});

it("checks merged venue financial components before opening wallet signing", async () => {
  const f = submitFixture();
  const terms = { payouts: [{ address: "treasury", label: "Venue fee and royalties", lovelace: "3500000" }], sellerLovelace: "96500000", royaltyLovelace: "1000000", venueFeeLovelace: "2500000", depositLovelace: "2000000", escrowLovelace: "102000000", nftDepositLovelace: "2000000" };
  const offer = { id: "offer", venue: "jamonbread" as const, kind: "collection" as const, utxo: { txHash: "aa".repeat(32), index: 0 }, policyId: "aa".repeat(28), amountLovelace: "100000000", offeror: "other", marketTerms: terms };
  const reviewed: TxIntent = { ...intent, kind: "accept-offer", venue: "jamonbread", aggroService: false, build: { action: "accept-offer", offer }, payouts: [{ address: "treasury", label: "Venue fee and royalties", lovelace: "3500000", side: "info" }] };
  f.validateUnsigned.mockResolvedValue({ ...validValidation(), confirmation: { ...validValidation().confirmation, sellerLovelace: terms.sellerLovelace, royaltyLovelace: terms.royaltyLovelace, venueFeeLovelace: terms.venueFeeLovelace, nftDepositLovelace: terms.nftDepositLovelace, escrowContributionLovelace: terms.escrowLovelace } });
  expect((await evaluateSubmit({ ...f.opts, intent: reviewed })).status).toBe("pending");
  expect(f.signTx).toHaveBeenCalledTimes(1);
  sessionStorage.clear();
  f.signTx.mockClear();
  f.validateUnsigned.mockResolvedValue({ ...validValidation(), confirmation: { ...validValidation().confirmation, sellerLovelace: terms.sellerLovelace, royaltyLovelace: terms.royaltyLovelace, venueFeeLovelace: "2500001", nftDepositLovelace: terms.nftDepositLovelace, escrowContributionLovelace: terms.escrowLovelace } });
  expect(await evaluateSubmit({ ...f.opts, intent: reviewed })).toMatchObject({ status: "error", message: expect.stringMatching(/confirmation amounts changed/i) });
  expect(f.signTx).not.toHaveBeenCalled();
});

it("keeps DirectSale owner cancel, expiry close and emergency close distinct in pending recovery",()=>{
 const listing:Listing={id:"direct",chain:"cardano",venue:"cnftio",marketProfile:"cnft-v3-direct",utxo:{txHash:"bb".repeat(32),index:0},asset:{unit:"aa".repeat(28),policyId:"aa".repeat(28),assetName:"",quantity:"7"},collectionPolicyId:"aa".repeat(28),name:"Raw source",image:"",seller:SERVICE_ADDRESS,priceLovelace:"0"};
 const owner:TxIntent={...intent,kind:"unlist",venue:"cnftio",aggroService:false,build:{action:"unlist",listings:[listing]}};
 const close:TxIntent={...owner,build:{action:"unlist",listings:[listing],cnftAction:"close"}};
 const emergency:TxIntent={...owner,build:{action:"unlist",listings:[listing],cnftAction:"emergency-close"}};
 expect(sameIntentAction(owner,close)).toBe(false);expect(sameIntentAction(close,emergency)).toBe(false);expect(sameIntentAction(close,structuredClone(close))).toBe(true);
});
