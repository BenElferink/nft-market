import { NextResponse } from "next/server";
import { loadCollectionByPolicy, saveCollection } from "@aggro/indexer";
import { chainFromSegment, SERVICE_ADDRESS, SERVICE_STAKE_KEY } from "@aggro/types";
import { unauthorizedCollection } from "@/lib/collection-auth";
import { collectionSettingsMessage } from "@/lib/cip30-sign";
import { stakeAddressFrom } from "@/lib/cardano-address";
import {
  sanitizeAddress,
  sanitizeBps,
  collectionMediaForSave,
  sanitizeMultiline,
  sanitizePolicyId,
  sanitizeSocial,
  sanitizeText,
  sanitizeUrl,
  sanitizeXUsername,
} from "@/lib/sanitize";

export const runtime = "nodejs";

export async function GET(_req: Request, ctx: { params: Promise<{ chain: string }> }) {
  const { chain: segment } = await ctx.params;
  if (chainFromSegment(segment)) {
    return NextResponse.json({ error: "Unknown collection." }, { status: 404 });
  }
  const policy = sanitizePolicyId(segment) || segment;
  const collection = await loadCollectionByPolicy(policy);
  if (!collection) {
    return NextResponse.json(
      {
        policyId: policy,
        title: "",
        description: "",
        logo: "",
        banner: "",
        socials: {},
        ownerAddress: SERVICE_ADDRESS,
        ownerStakeKey: SERVICE_STAKE_KEY,
        royaltyBps: 0,
      },
      { status: 200 },
    );
  }
  return NextResponse.json(collection);
}

export async function PUT(req: Request, ctx: { params: Promise<{ chain: string }> }) {
  const { chain: segment } = await ctx.params;
  if (chainFromSegment(segment)) {
    return NextResponse.json({ error: "Unknown collection." }, { status: 404 });
  }
  const policy = sanitizePolicyId(segment);
  if (!policy) {
    return NextResponse.json({ error: "invalid policy id" }, { status: 400 });
  }
  const body = (await req.json()) as Record<string, unknown>;
  const existing = await loadCollectionByPolicy(policy);
  const owner = existing?.ownerStakeKey ?? stakeAddressFrom(existing?.ownerAddress) ?? SERVICE_STAKE_KEY;
  const title = sanitizeText(body.title ?? existing?.title ?? "", 120);
  const description = sanitizeMultiline(body.description ?? existing?.description ?? "", 4000);
  const royaltyBps = sanitizeBps(body.royaltyBps ?? existing?.royaltyBps ?? 0);
  if (royaltyBps == null) {
    return NextResponse.json({ error: "royalty bps must be 0–10000" }, { status: 400 });
  }
  const ownerStakeKey = sanitizeAddress(body.ownerStakeKey) || owner;
  if (stakeAddressFrom(ownerStakeKey)?.toLowerCase() !== ownerStakeKey.toLowerCase()) {
    return NextResponse.json({ error: "owner must be a Cardano stake key" }, { status: 400 });
  }
  const ownerAddress = sanitizeAddress(body.ownerAddress) || existing?.ownerAddress || SERVICE_ADDRESS;
  if (!/^(addr1|addr_test1)/i.test(ownerAddress)) {
    return NextResponse.json({ error: "royalty payout must be a payment address" }, { status: 400 });
  }
  const twitter = sanitizeXUsername(body.twitter !== undefined ? body.twitter : existing?.socials.twitter);
  if (!twitter) {
    return NextResponse.json({ error: "X username is required" }, { status: 400 });
  }
  const media = collectionMediaForSave(body.logo, body.banner, existing);
  const discord = sanitizeSocial(body.discord ?? existing?.socials.discord) ?? "";
  const website = sanitizeUrl(body.website ?? existing?.socials.website) ?? "";
  const denied = unauthorizedCollection(
    body,
    collectionSettingsMessage({
      chain: "cardano",
      policyId: policy,
      title,
      description,
      ownerStakeKey,
      ownerAddress,
      royaltyBps,
      logo: media.logo,
      banner: media.banner,
      twitter,
      discord,
      website,
    }),
    owner,
  );
  if (denied) return denied;
  const saved = await saveCollection({
    policyId: policy,
    chain: existing?.chain ?? "cardano",
    title,
    description,
    logo: media.logo,
    banner: media.banner,
    socials: {
      twitter,
      discord: discord || undefined,
      website: website || undefined,
    },
    ownerAddress,
    ownerStakeKey,
    royaltyBps,
    floorLovelace: existing?.floorLovelace,
    bestBidLovelace: existing?.bestBidLovelace,
    assetCount: existing?.assetCount,
    onChainAssetCount: existing?.onChainAssetCount,
    metadataStandard: existing?.metadataStandard,
    firstMintAt: existing?.firstMintAt,
    lastMintAt: existing?.lastMintAt,
    policyLocked: existing?.policyLocked,
    volumeLovelace: existing?.volumeLovelace,
    titleOwnerSet: true,
    mediaOwnerSet: media.mediaOwnerSet,
  });
  return NextResponse.json(saved);
}
