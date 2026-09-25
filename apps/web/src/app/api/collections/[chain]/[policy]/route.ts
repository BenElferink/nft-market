import { NextResponse } from "next/server";
import { collectionByPolicy, loadCatalog, saveCollection } from "@aggro/indexer";
import { chainFromSegment, DEFAULT_COLLECTION_OWNER, resolveChain } from "@aggro/types";
import { isCollectionOwner } from "@/lib/owner";
import {
  sanitizeAddress,
  sanitizeBps,
  sanitizeMediaRef,
  sanitizeMultiline,
  sanitizePolicyId,
  sanitizeSocial,
  sanitizeText,
  sanitizeUrl,
  sanitizeXUsername,
} from "@/lib/sanitize";

export const runtime = "nodejs";

function emptyCollection(policyId: string, chain: ReturnType<typeof resolveChain>) {
  return {
    policyId,
    chain,
    title: "",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: DEFAULT_COLLECTION_OWNER,
    royaltyBps: 0,
  };
}

export async function GET(_req: Request, ctx: { params: Promise<{ chain: string; policy: string }> }) {
  const { chain: chainSegment, policy: raw } = await ctx.params;
  const chain = chainFromSegment(chainSegment);
  if (!chain) {
    return NextResponse.json({ error: "Unknown chain." }, { status: 404 });
  }
  const policy = sanitizePolicyId(raw) || raw;
  await loadCatalog();
  const collection = collectionByPolicy(policy, chain);
  if (!collection) {
    return NextResponse.json(emptyCollection(policy, chain), { status: 200 });
  }
  return NextResponse.json(collection);
}

export async function PUT(req: Request, ctx: { params: Promise<{ chain: string; policy: string }> }) {
  const { chain: chainSegment, policy: raw } = await ctx.params;
  const chain = chainFromSegment(chainSegment);
  if (!chain) {
    return NextResponse.json({ error: "Unknown chain." }, { status: 404 });
  }
  const policy = sanitizePolicyId(raw);
  if (!policy) {
    return NextResponse.json({ error: "invalid policy id" }, { status: 400 });
  }
  await loadCatalog();
  const body = (await req.json()) as Record<string, unknown>;
  const existing = collectionByPolicy(policy, chain);
  const owner = existing?.ownerAddress ?? DEFAULT_COLLECTION_OWNER;
  const connected = req.headers.get("x-connected-address");
  if (connected && !isCollectionOwner(connected, owner)) {
    return NextResponse.json({ error: "not collection owner" }, { status: 403 });
  }
  const royaltyBps = sanitizeBps(body.royaltyBps ?? existing?.royaltyBps ?? 0);
  if (royaltyBps == null) {
    return NextResponse.json({ error: "royalty bps must be 0–10000" }, { status: 400 });
  }
  const ownerAddress = sanitizeAddress(body.ownerAddress) || owner;
  const twitter = sanitizeXUsername(body.twitter !== undefined ? body.twitter : existing?.socials.twitter);
  if (!twitter) {
    return NextResponse.json({ error: "X username is required" }, { status: 400 });
  }
  const saved = await saveCollection({
    policyId: policy,
    chain: existing ? resolveChain(existing.chain) : chain,
    title: sanitizeText(body.title ?? existing?.title ?? "", 120),
    description: sanitizeMultiline(body.description ?? existing?.description ?? "", 4000),
    logo: sanitizeMediaRef(body.logo ?? existing?.logo ?? ""),
    banner: sanitizeMediaRef(body.banner ?? existing?.banner ?? ""),
    socials: {
      twitter,
      discord: sanitizeSocial(body.discord ?? existing?.socials.discord),
      website: sanitizeUrl(body.website ?? existing?.socials.website),
    },
    ownerAddress,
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
  });
  return NextResponse.json(saved);
}
