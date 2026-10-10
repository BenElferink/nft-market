import {
  Address,
  Assets,
  Data,
  InlineDatum,
  KeyHash,
  PlutusV2,
  PlutusV3,
  ScriptHash,
  Transaction,
  TransactionBody,
  TransactionHash,
  TransactionInput,
  type UTxO,
} from "@evolution-sdk/evolution";
import type {
  Listing,
  Offer,
  TxBuildSpec,
  TxIntent,
  Venue,
} from "@aggro/types";
import { SERVICE_ADDRESS, TX_SERVICE_FEE, VENUE_LABEL } from "@aggro/types";
import { aggroServiceFee, royaltyAmount, sellerProceeds } from "./fees.ts";
import { type ChainClient } from "./evolution.ts";
import { splitUnit } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import {
  PayRole,
  askDatum,
  askRedeemer,
  bidDatum,
  bidRedeemer,
  parseBidDatum,
  parseRegistryDatum,
  payTag,
  type BidDatumFields,
} from "./plutus-data.ts";
import {
  addressFromPaymentStake,
  aggroScripts,
  paymentKeyHashHex,
  stakeKeyHex,
  type AggroScripts,
} from "./scripts.ts";
import {
  listingFieldsFrom,
  resolveVenueScript,
  venueRedeemer,
  type ListingFields,
} from "./venue-spend.ts";

export type BuildWallet = {
  changeAddress: string;
  addresses?: string[];
  stakeAddress?: string | null;
};

export type BuiltTx = {
  cbor: string;
  hash: string;
};

type QueryClient = ChainClient;

const WALLET_ADDRESS_SCAN = 200;

function fail(message: string): never {
  throw new Error(message);
}

function causeMessage(error: unknown): string {
  if (error instanceof Error && error.message) return error.message;
  if (error && typeof error === "object" && "message" in error) {
    const message = (error as { message?: unknown }).message;
    if (typeof message === "string" && message.trim()) return message;
  }
  return "Transaction build failed.";
}

function addr(bech32: string): Address.Address {
  try {
    return Address.fromBech32(bech32);
  } catch {
    fail(`Not a Cardano address: ${bech32.slice(0, 24)}`);
  }
}

function inlineDatum(data: Data.Data) {
  return new InlineDatum.InlineDatum({ data });
}

function spentRef(utxo: UTxO.UTxO): { txHash: string; index: number } {
  return {
    txHash: TransactionHash.toHex(utxo.transactionId),
    index: Number(utxo.index),
  };
}

function tagDatum(utxo: UTxO.UTxO, role: number) {
  const ref = spentRef(utxo);
  return inlineDatum(payTag(ref.txHash, ref.index, role));
}

function payKey(vkh: string, stake: string | null | undefined, network: NetworkId) {
  return addr(addressFromPaymentStake(vkh, stake, network));
}

function shownLovelace(intent: TxIntent, labels: readonly string[]): bigint {
  let sum = 0n;
  for (const row of intent.payouts) {
    if (row.label && labels.includes(row.label)) sum += BigInt(row.lovelace);
  }
  return sum;
}

function assertShownAmount(label: string, onChain: bigint, shown: bigint) {
  if (shown !== onChain) {
    fail(
      `On-chain ${label} is ${onChain.toString()} lovelace. The confirmation showed ${shown.toString()}. Refresh and confirm again.`,
    );
  }
}

function assertShownSplit(intent: TxIntent | undefined, seller: bigint, royalty: bigint) {
  if (!intent) return;
  assertShownAmount(
    "royalty",
    royalty,
    shownLovelace(intent, ["Collection royalties", "Collections royalties"]),
  );
  assertShownAmount("proceeds", seller, shownLovelace(intent, ["Seller", "Sellers"]));
}

function assertShownBuy(intent: TxIntent | undefined, seller: bigint, royalty: bigint, service: bigint) {
  if (!intent) return;
  assertShownSplit(intent, seller, royalty);
  assertShownAmount("service fee", service, shownLovelace(intent, ["Aggro service fee"]));
}

type RegistryHit = { utxo: UTxO.UTxO; bps: bigint; ownerVkh: string };

async function loadRegistry(
  client: QueryClient,
  scripts: AggroScripts,
  policyId: string,
): Promise<RegistryHit> {
  const policy = ScriptHash.toHex(ScriptHash.fromScript(scripts.registry));
  const unit = `${policy}${policyId}`;
  const rows = await client.getUtxos(addr(scripts.registryAddress));
  const hits = rows.filter((row) => {
    try {
      return Assets.getByUnit(row.assets, unit) === 1n;
    } catch {
      return false;
    }
  });
  const hit = hits[0];
  if (!hit || hits.length !== 1) {
    fail(
      hits.length > 1
        ? "This collection has more than one royalty registry token."
        : "This collection has no royalty registry yet.",
    );
  }
  const data = inlineData(hit);
  const parsed = data ? parseRegistryDatum(data) : null;
  if (!parsed || parsed.policyId !== policyId) {
    fail("Royalty registry datum does not match this policy.");
  }
  return { utxo: hit, bps: parsed.royaltyBps, ownerVkh: parsed.ownerVkh };
}

function sellerValue(utxo: UTxO.UTxO, policyId: string, assetName: string, lovelace: bigint) {
  const listed = `${policyId}${assetName}`;
  let assets = Assets.fromLovelace(lovelace);
  for (const unit of Assets.getUnits(utxo.assets)) {
    if (unit === "lovelace" || unit === listed) continue;
    const { policyId: extraPolicy, assetName: extraName } = splitUnit(unit);
    assets = Assets.merge(
      assets,
      Assets.fromHexStrings(extraPolicy, extraName, Assets.getByUnit(utxo.assets, unit), 0n),
    );
  }
  return assets;
}

function utxoId(utxo: UTxO.UTxO): string {
  return `${TransactionHash.toHex(utxo.transactionId)}#${utxo.index}`;
}

function utxoHasUnit(utxo: UTxO.UTxO, unit: string, quantity = 1n): boolean {
  try {
    return Assets.getByUnit(utxo.assets, unit) >= quantity;
  } catch {
    return false;
  }
}

function quantityOf(listing: Listing): bigint {
  return BigInt(listing.asset.quantity ?? "1");
}

function requireAggro(venue: Venue | string, action: string): void {
  if (venue !== "aggro") {
    const label = (VENUE_LABEL as Record<string, string>)[venue] ?? venue;
    fail(`${action} on ${label} is only supported on Aggro Ask/Bid.`);
  }
}

function inlineData(utxo: UTxO.UTxO) {
  const option = utxo.datumOption;
  if (option && option._tag === "InlineDatum") return option.data;
  return null;
}

async function fetchUtxo(
  client: QueryClient,
  ref: { txHash: string; index: number },
): Promise<UTxO.UTxO> {
  const inputs = [
    new TransactionInput.TransactionInput({
      transactionId: TransactionHash.fromHex(ref.txHash),
      index: BigInt(ref.index),
    }),
  ];
  const found = await client.getUtxosByOutRef(inputs);
  const utxo = found[0];
  if (!utxo) fail("That UTxO is gone - it may already have been spent.");
  return utxo;
}

async function walletUtxos(
  client: QueryClient,
  wallet: BuildWallet,
): Promise<UTxO.UTxO[]> {
  const listed = [
    ...new Set([wallet.changeAddress, ...(wallet.addresses ?? [])]),
  ].filter(Boolean);
  const out: UTxO.UTxO[] = [];
  const seen = new Set<string>();
  const failures: string[] = [];
  for (const address of listed.slice(0, WALLET_ADDRESS_SCAN)) {
    try {
      const batch = await client.getUtxos(addr(address));
      for (const utxo of batch) {
        const id = utxoId(utxo);
        if (seen.has(id)) continue;
        seen.add(id);
        out.push(utxo);
      }
    } catch (error) {
      failures.push(causeMessage(error));
    }
  }
  if (out.length === 0) {
    const detail = failures[0] ? ` ${failures[0]}` : "";
    fail(`No wallet UTxOs on this address. Fund it with ADA and try again.${detail}`);
  }
  return out;
}

function findUnit(
  utxos: readonly UTxO.UTxO[],
  unit: string,
  quantity = 1n,
): UTxO.UTxO {
  const hit = utxos.find((utxo) => utxoHasUnit(utxo, unit, quantity));
  if (!hit) fail("This wallet does not hold that asset.");
  return hit;
}

function nftAssets(
  policyId: string,
  assetName: string,
  quantity: bigint,
  lovelace = 2_000_000n,
) {
  return Assets.fromHexStrings(policyId, assetName, quantity, lovelace);
}

function askFieldsFrom(utxo: UTxO.UTxO, listing: Listing): ListingFields {
  return listingFieldsFrom(utxo, listing);
}

function bidFieldsFrom(utxo: UTxO.UTxO, _offer: Offer): BidDatumFields {
  const data = inlineData(utxo);
  const parsed = data ? parseBidDatum(data) : null;
  if (!parsed) fail("Bid datum is missing an offeror and amount.");
  return parsed;
}

async function finish(
  builder: ReturnType<QueryClient["newTx"]>,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  const built = await builder.build({
    changeAddress: addr(wallet.changeAddress),
    availableUtxos: available,
    autoMinUtxo: true,
  });
  const tx = await built.toTransaction();
  return {
    cbor: Transaction.toCBORHex(tx),
    hash: TransactionHash.toHex(TransactionBody.toHash(tx.body)),
  };
}

function bidRefundAssets(utxo: UTxO.UTxO) {
  return utxo.assets;
}

function payService(
  builder: ReturnType<QueryClient["newTx"]>,
  lovelace: bigint,
) {
  return builder.payToAddress({
    address: addr(SERVICE_ADDRESS),
    assets: Assets.fromLovelace(lovelace),
  });
}

function specFromIntent(intent: TxIntent): TxBuildSpec {
  if (intent.build) return intent.build;
  fail(`Cannot sign ${intent.kind}: this action has no Evolution operands.`);
}

async function buildList(
  client: QueryClient,
  scripts: AggroScripts,
  items: Extract<TxBuildSpec, { action: "list" }>["items"],
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  if (!items.length) fail("List needs at least one asset.");
  let builder = client.newTx();
  for (const item of items) {
    const { policyId, assetName } = splitUnit(item.unit);
    const quantity = BigInt(item.quantity ?? "1");
    if (quantity <= 0n) fail("Cannot list a burned asset.");
    const nft = findUnit(available, item.unit, quantity);
    const holder = Address.toBech32(nft.address);
    const seller = paymentKeyHashHex(holder);
    builder = builder.collectFrom({ inputs: [nft] }).payToAddress({
      address: addr(scripts.askAddress),
      assets: nftAssets(policyId, assetName, quantity),
      datum: inlineDatum(
        askDatum({
          sellerVkh: seller,
          policyId,
          assetName,
          price: BigInt(item.priceLovelace),
          stakeHex: stakeKeyHex(holder),
        }),
      ),
      autoMinUtxo: true,
    });
  }
  builder = payService(builder, aggroServiceFee(items.length));
  return finish(builder, wallet, available);
}

async function buildBuy(
  client: QueryClient,
  scripts: AggroScripts,
  listings: Listing[],
  wallet: BuildWallet,
  available: UTxO.UTxO[],
  intent?: TxIntent,
): Promise<BuiltTx> {
  if (!listings.length) fail("Buy needs at least one listing.");
  let builder = client.newTx();
  const buyerBech = wallet.changeAddress;
  const buyerVkh = paymentKeyHashHex(buyerBech);
  const buyerStake = stakeKeyHex(buyerBech);
  const buyer = payKey(buyerVkh, buyerStake, scripts.network);
  const seenRegistry = new Set<string>();
  const scriptCache = new Map<string, PlutusV2.PlutusV2 | PlutusV3.PlutusV3>();
  let sellerPaid = 0n;
  let royaltyPaid = 0n;
  builder = builder.addSigner({ keyHash: KeyHash.fromHex(buyerVkh) });
  for (const listing of listings) {
    const utxo = await fetchUtxo(client, listing.utxo);
    const fields = listingFieldsFrom(utxo, listing);
    const quantity = quantityOf(listing);
    if (fields.assetName !== listing.asset.assetName || fields.policyId !== listing.asset.policyId) {
      fail("The listing asset does not match the ask datum.");
    }
    const onChainQty = Assets.getByUnit(utxo.assets, `${fields.policyId}${fields.assetName}`);
    if (onChainQty !== quantity) fail("The listing quantity does not match the UTxO.");
    if (listing.venue === "aggro") {
      const registry = await loadRegistry(client, scripts, fields.policyId);
      const sellerGets = sellerProceeds(fields.price, registry.bps);
      const deposit = Assets.lovelaceOf(utxo.assets);
      const royalty = royaltyAmount(fields.price, registry.bps);
      sellerPaid += sellerGets;
      royaltyPaid += royalty;
      if (!seenRegistry.has(fields.policyId)) {
        seenRegistry.add(fields.policyId);
        builder = builder.readFrom({ referenceInputs: [registry.utxo] });
      }
      builder = builder.attachScript({ script: scripts.ask }).collectFrom({
        inputs: [utxo],
        redeemer: askRedeemer.buy(buyerVkh, buyerStake),
        label: `buy ${listing.name}`,
      });
      builder = builder
        .payToAddress({
          address: buyer,
          assets: nftAssets(fields.policyId, fields.assetName, quantity),
          datum: tagDatum(utxo, PayRole.Nft),
          autoMinUtxo: true,
        })
        .payToAddress({
          address: payKey(fields.sellerVkh, fields.stakeHex, scripts.network),
          assets: sellerValue(
            utxo,
            fields.policyId,
            fields.assetName,
            sellerGets + deposit,
          ),
          datum: tagDatum(utxo, PayRole.Seller),
        });
      if (royalty > 0n) {
        builder = builder.payToAddress({
          address: payKey(registry.ownerVkh, null, scripts.network),
          assets: Assets.fromLovelace(royalty),
          datum: tagDatum(utxo, PayRole.Royalty),
        });
      }
    } else {
      const script = await resolveVenueScript(client, utxo, scriptCache, scripts.network);
      builder = builder.attachScript({ script }).collectFrom({
        inputs: [utxo],
        redeemer: venueRedeemer(listing.venue, "buy"),
        label: `buy ${listing.name}`,
      });
      builder = builder
        .payToAddress({
          address: buyer,
          assets: nftAssets(fields.policyId, fields.assetName, quantity),
          autoMinUtxo: true,
        })
        .payToAddress({
          address: payKey(fields.sellerVkh, fields.stakeHex, scripts.network),
          assets: Assets.fromLovelace(fields.price),
        });
      sellerPaid += fields.price;
    }
  }
  assertShownBuy(intent, sellerPaid, royaltyPaid, aggroServiceFee(listings.length));
  builder = payService(builder, aggroServiceFee(listings.length));
  return finish(builder, wallet, available);
}

async function buildUnlist(
  client: QueryClient,
  scripts: AggroScripts,
  listings: Listing[],
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  if (!listings.length) fail("Unlist needs at least one listing.");
  let builder = client.newTx();
  const scriptCache = new Map<string, PlutusV2.PlutusV2 | PlutusV3.PlutusV3>();
  const chargeService = listings.some((listing) => listing.venue === "aggro");
  for (const listing of listings) {
    const utxo = await fetchUtxo(client, listing.utxo);
    const fields = listingFieldsFrom(utxo, listing);
    if (listing.venue === "aggro") {
      builder = builder.attachScript({ script: scripts.ask }).collectFrom({
        inputs: [utxo],
        redeemer: askRedeemer.cancel(),
        label: `unlist ${listing.name}`,
      });
    } else {
      const script = await resolveVenueScript(
        client,
        utxo,
        scriptCache,
        scripts.network,
      );
      builder = builder.attachScript({ script }).collectFrom({
        inputs: [utxo],
        redeemer: venueRedeemer(listing.venue, "cancel"),
        label: `unlist ${listing.name}`,
      });
    }
    builder = builder
      .addSigner({ keyHash: KeyHash.fromHex(fields.sellerVkh) })
      .payToAddress({
        address: addr(wallet.changeAddress),
        assets: nftAssets(
          fields.policyId,
          fields.assetName,
          quantityOf(listing),
        ),
        autoMinUtxo: true,
      });
  }
  if (chargeService) {
    builder = payService(builder, aggroServiceFee(listings.length));
  }
  return finish(builder, wallet, available);
}

async function buildUpdatePrice(
  client: QueryClient,
  scripts: AggroScripts,
  listing: Listing,
  newPrice: bigint,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  requireAggro(listing.venue, "Update price");
  if (newPrice <= 0n) fail("price must be positive");
  const utxo = await fetchUtxo(client, listing.utxo);
  const fields = askFieldsFrom(utxo, listing);
  const builder = payService(
    client
      .newTx()
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [utxo],
        redeemer: askRedeemer.update(newPrice),
        label: "update-price",
      })
      .addSigner({ keyHash: KeyHash.fromHex(fields.sellerVkh) })
      .payToAddress({
        address: addr(scripts.askAddress),
        assets: utxo.assets,
        datum: inlineDatum(
          askDatum({
            sellerVkh: fields.sellerVkh,
            policyId: fields.policyId,
            assetName: fields.assetName,
            price: newPrice,
            stakeHex: fields.stakeHex ?? null,
          }),
        ),
      }),
    TX_SERVICE_FEE,
  );
  return finish(builder, wallet, available);
}

async function buildOffer(
  client: QueryClient,
  scripts: AggroScripts,
  spec: Extract<TxBuildSpec, { action: "offer" }>,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  const amount = BigInt(spec.amountLovelace);
  if (amount <= 0n) fail("offer amount must be positive");
  const offeror = wallet.changeAddress;
  const kind =
    spec.target.kind === "collection"
      ? { kind: "collection" as const, policyId: spec.target.policyId }
      : {
          kind: "asset" as const,
          policyId: spec.target.policyId,
          assetName: spec.target.assetName,
        };
  const builder = payService(
    client.newTx().payToAddress({
      address: addr(scripts.bidAddress),
      assets: Assets.fromLovelace(amount),
      datum: inlineDatum(
        bidDatum({
          offerorVkh: paymentKeyHashHex(offeror),
          amount,
          stakeHex: stakeKeyHex(offeror),
          ...kind,
        }),
      ),
      autoMinUtxo: true,
    }),
    TX_SERVICE_FEE,
  );
  return finish(builder, wallet, available);
}

async function buildCancelOffer(
  client: QueryClient,
  scripts: AggroScripts,
  offer: Offer,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  requireAggro(offer.venue, "Cancel offer");
  const utxo = await fetchUtxo(client, offer.utxo);
  const fields = bidFieldsFrom(utxo, offer);
  const builder = payService(
    client
      .newTx()
      .attachScript({ script: scripts.bid })
      .collectFrom({
        inputs: [utxo],
        redeemer: bidRedeemer.cancel(),
        label: "cancel-offer",
      })
      .addSigner({ keyHash: KeyHash.fromHex(fields.offerorVkh) })
      .payToAddress({
        address: payKey(fields.offerorVkh, fields.stakeHex, scripts.network),
        assets: bidRefundAssets(utxo),
        datum: tagDatum(utxo, PayRole.Refund),
        autoMinUtxo: true,
      }),
    TX_SERVICE_FEE,
  );
  return finish(builder, wallet, available);
}

function nftPiece(utxo: UTxO.UTxO, policyId: string, assetName?: string) {
  if (assetName != null) {
    return {
      policyId,
      assetName,
      quantity: Assets.getByUnit(utxo.assets, `${policyId}${assetName}`),
    };
  }
  const unit = Assets.getUnits(utxo.assets).find(
    (item) =>
      item.startsWith(policyId) &&
      item.length > 56 &&
      Assets.getByUnit(utxo.assets, item) === 1n,
  );
  if (!unit) fail("That UTxO does not hold a matching NFT.");
  const split = splitUnit(unit);
  return { policyId: split.policyId, assetName: split.assetName, quantity: 1n };
}

async function buildAcceptOffer(
  client: QueryClient,
  scripts: AggroScripts,
  offer: Offer,
  listing: Listing | undefined,
  assetUnit: string | undefined,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
  intent?: TxIntent,
): Promise<BuiltTx> {
  requireAggro(offer.venue, "Accept offer");
  const bidUtxo = await fetchUtxo(client, offer.utxo);
  const fields = bidFieldsFrom(bidUtxo, offer);
  const registry = await loadRegistry(client, scripts, fields.policyId);
  const holderGets = sellerProceeds(fields.amount, registry.bps);
  const royalty = royaltyAmount(fields.amount, registry.bps);
  assertShownSplit(intent, holderGets, royalty);
  let builder = client
    .newTx()
    .attachScript({ script: scripts.bid })
    .readFrom({ referenceInputs: [registry.utxo] });
  let nftUtxo: UTxO.UTxO;
  let assetName = fields.kind === "asset" ? fields.assetName : undefined;
  let ownerVkh: string;
  let ownerStake: string | null;
  if (listing) {
    requireAggro(listing.venue, "Accept offer");
    nftUtxo = await fetchUtxo(client, listing.utxo);
    const ask = askFieldsFrom(nftUtxo, listing);
    assetName = ask.assetName;
    ownerVkh = ask.sellerVkh;
    ownerStake = ask.stakeHex ?? null;
    builder = builder
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [nftUtxo],
        redeemer: askRedeemer.cancel(),
        label: "ask-cancel",
      })
      .addSigner({ keyHash: KeyHash.fromHex(ask.sellerVkh) });
  } else if (fields.kind === "asset" || assetUnit) {
    const unit =
      assetUnit ??
      (fields.kind === "asset" ? `${fields.policyId}${fields.assetName}` : "");
    if (!unit) fail("Choose the NFT to sell into this collection offer.");
    nftUtxo = findExactNft(available, unit);
    if (!assetName) assetName = splitUnit(unit).assetName;
    const holder = Address.toBech32(nftUtxo.address);
    ownerVkh = paymentKeyHashHex(holder);
    ownerStake = stakeKeyHex(holder);
    builder = builder
      .collectFrom({ inputs: [nftUtxo] })
      .addSigner({ keyHash: KeyHash.fromHex(ownerVkh) });
  } else {
    fail("Choose the NFT to sell into this collection offer.");
  }
  if (!assetName) fail("Choose the NFT to sell into this collection offer.");
  const nft = nftPiece(nftUtxo, fields.policyId, assetName);
  if (nft.quantity !== 1n) fail("Aggro bids can only be filled with one NFT.");
  builder = builder
    .collectFrom({
      inputs: [bidUtxo],
      redeemer: bidRedeemer.accept(),
      label: "accept-offer",
    })
    .payToAddress({
      address: payKey(fields.offerorVkh, fields.stakeHex, scripts.network),
      assets: nftAssets(nft.policyId, nft.assetName, 1n),
      datum: tagDatum(bidUtxo, PayRole.Nft),
      autoMinUtxo: true,
    })
    .payToAddress({
      address: payKey(ownerVkh, ownerStake, scripts.network),
      assets: Assets.fromLovelace(holderGets),
      datum: tagDatum(bidUtxo, PayRole.Owner),
    });
  if (royalty > 0n) {
    builder = builder.payToAddress({
      address: payKey(registry.ownerVkh, null, scripts.network),
      assets: Assets.fromLovelace(royalty),
      datum: tagDatum(bidUtxo, PayRole.Royalty),
    });
  }
  builder = payService(builder, TX_SERVICE_FEE);
  return finish(builder, wallet, available);
}

function findExactNft(utxos: readonly UTxO.UTxO[], unit: string): UTxO.UTxO {
  const hit = utxos.find((utxo) => {
    try {
      return Assets.getByUnit(utxo.assets, unit) === 1n;
    } catch {
      return false;
    }
  });
  if (!hit) fail("Accept needs a UTxO that holds exactly one of that NFT.");
  return hit;
}

async function buildMigrate(
  client: QueryClient,
  scripts: AggroScripts,
  listing: Listing,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  if (listing.venue === "aggro") {
    fail("This listing is already on Aggro.");
  }
  const utxo = await fetchUtxo(client, listing.utxo);
  const fields = listingFieldsFrom(utxo, listing);
  const scriptCache = new Map<string, PlutusV2.PlutusV2 | PlutusV3.PlutusV3>();
  const foreignScript = await resolveVenueScript(
    client,
    utxo,
    scriptCache,
    scripts.network,
  );
  const builder = payService(
    client
      .newTx()
      .attachScript({ script: foreignScript })
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [utxo],
        redeemer: venueRedeemer(listing.venue, "cancel"),
        label: `migrate ${listing.name}`,
      })
      .addSigner({ keyHash: KeyHash.fromHex(fields.sellerVkh) })
      .payToAddress({
        address: addr(scripts.askAddress),
        assets: nftAssets(
          fields.policyId,
          fields.assetName,
          quantityOf(listing),
          Assets.lovelaceOf(utxo.assets),
        ),
        datum: inlineDatum(
          askDatum({
            sellerVkh: fields.sellerVkh,
            policyId: fields.policyId,
            assetName: fields.assetName,
            price: fields.price,
            stakeHex:
              paymentKeyHashHex(wallet.changeAddress) === fields.sellerVkh
                ? stakeKeyHex(wallet.changeAddress)
                : (fields.stakeHex ?? null),
          }),
        ),
        autoMinUtxo: true,
      }),
    TX_SERVICE_FEE,
  );
  return finish(builder, wallet, available);
}

async function buildRejectOffer(
  client: QueryClient,
  scripts: AggroScripts,
  offer: Offer,
  listing: Listing | undefined,
  wallet: BuildWallet,
  available: UTxO.UTxO[],
): Promise<BuiltTx> {
  requireAggro(offer.venue, "Reject offer");
  const bidUtxo = await fetchUtxo(client, offer.utxo);
  const fields = bidFieldsFrom(bidUtxo, offer);
  if (fields.kind === "collection") {
    fail("Collection offers cannot be rejected. Cancel is the offeror's action.");
  }
  let builder = client.newTx().attachScript({ script: scripts.bid });
  if (listing) {
    requireAggro(listing.venue, "Reject offer");
    const askUtxo = await fetchUtxo(client, listing.utxo);
    const ask = askFieldsFrom(askUtxo, listing);
    builder = builder
      .attachScript({ script: scripts.ask })
      .collectFrom({
        inputs: [askUtxo],
        redeemer: askRedeemer.update(ask.price),
        label: "ask-keep",
      })
      .addSigner({ keyHash: KeyHash.fromHex(ask.sellerVkh) })
      .payToAddress({
        address: addr(scripts.askAddress),
        assets: nftAssets(
          ask.policyId,
          ask.assetName,
          quantityOf(listing),
          Assets.lovelaceOf(askUtxo.assets),
        ),
        datum: inlineDatum(
          askDatum({
            sellerVkh: ask.sellerVkh,
            policyId: ask.policyId,
            assetName: ask.assetName,
            price: ask.price,
            stakeHex: ask.stakeHex ?? null,
          }),
        ),
        autoMinUtxo: true,
      });
  } else {
    const nftUtxo = findExactNft(available, `${fields.policyId}${fields.assetName}`);
    const holder = Address.toBech32(nftUtxo.address);
    builder = builder
      .collectFrom({ inputs: [nftUtxo] })
      .addSigner({ keyHash: KeyHash.fromHex(paymentKeyHashHex(holder)) });
  }
  builder = payService(
    builder
      .collectFrom({
        inputs: [bidUtxo],
        redeemer: bidRedeemer.reject(),
        label: "reject-offer",
      })
      .payToAddress({
        address: payKey(fields.offerorVkh, fields.stakeHex, scripts.network),
        assets: bidRefundAssets(bidUtxo),
        datum: tagDatum(bidUtxo, PayRole.Refund),
        autoMinUtxo: true,
      }),
    TX_SERVICE_FEE,
  );
  return finish(builder, wallet, available);
}

export async function buildUnsignedTx(opts: {
  intent: TxIntent;
  wallet: BuildWallet;
  network: NetworkId;
  client: QueryClient;
}): Promise<BuiltTx> {
  const spec = specFromIntent(opts.intent);
  const scripts = aggroScripts(opts.network);
  const available = await walletUtxos(opts.client, opts.wallet);
  try {
    switch (spec.action) {
      case "list":
        return await buildList(
          opts.client,
          scripts,
          spec.items,
          opts.wallet,
          available,
        );
      case "buy":
        return await buildBuy(
          opts.client,
          scripts,
          spec.listings,
          opts.wallet,
          available,
          opts.intent,
        );
      case "unlist":
        return await buildUnlist(
          opts.client,
          scripts,
          spec.listings,
          opts.wallet,
          available,
        );
      case "update-price":
        return await buildUpdatePrice(
          opts.client,
          scripts,
          spec.listing,
          BigInt(spec.newPriceLovelace),
          opts.wallet,
          available,
        );
      case "offer":
        return await buildOffer(
          opts.client,
          scripts,
          spec,
          opts.wallet,
          available,
        );
      case "cancel-offer":
        return await buildCancelOffer(
          opts.client,
          scripts,
          spec.offer,
          opts.wallet,
          available,
        );
      case "accept-offer":
        return await buildAcceptOffer(
          opts.client,
          scripts,
          spec.offer,
          spec.listing,
          spec.assetUnit,
          opts.wallet,
          available,
          opts.intent,
        );
      case "reject-offer":
        return await buildRejectOffer(
          opts.client,
          scripts,
          spec.offer,
          spec.listing,
          opts.wallet,
          available,
        );
      case "migrate":
        return await buildMigrate(
          opts.client,
          scripts,
          spec.listing,
          opts.wallet,
          available,
        );
    }
  } catch (error) {
    fail(causeMessage(error));
  }
}

export async function submitSignedCbor(
  client: QueryClient,
  cbor: string,
): Promise<string> {
  const tx = Transaction.fromCBORHex(cbor);
  const hash = await client.submitTx(tx);
  return TransactionHash.toHex(hash);
}
