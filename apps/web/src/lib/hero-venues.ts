import { VENUE_LABEL, type ChainId, type Venue } from "@aggro/types";

export type HeroVenueBannerItem = {
  id: string;
  label: string;
  chain: ChainId;
  soon?: boolean;
};

/** Cardano venues in a stable source order; labels are deduped before sorting. */
const CARDANO_VENUE_ORDER: Venue[] = [
  "aggro",
  "cnftio",
  "crashr",
  "flipr",
  "genesishouse",
  "jamonbread",
  "jpg-v2",
  "tokenriot",
  "tokhun",
  "wayup",
];

/** Guest: all chains. Connected: venues for the active wallet chain only. */
export function filterHeroVenueBannerItems(
  items: readonly HeroVenueBannerItem[],
  connectedChain: ChainId | null,
): HeroVenueBannerItem[] {
  if (!connectedChain) return [...items];
  return items.filter((item) => item.chain === connectedChain);
}

export function buildHeroVenueBannerItems(): HeroVenueBannerItem[] {
  const seen = new Set<string>();
  const cardano: HeroVenueBannerItem[] = [];
  for (const venue of CARDANO_VENUE_ORDER) {
    const label = VENUE_LABEL[venue];
    if (seen.has(label)) continue;
    seen.add(label);
    cardano.push({ id: venue, label, chain: "cardano" });
  }
  const midnightSoon: HeroVenueBannerItem = {
    id: "midnight-soon",
    label: "Midnight coming soon",
    chain: "midnight",
    soon: true,
  };
  return [...cardano, midnightSoon].sort((a, b) => a.label.localeCompare(b.label));
}

export const HERO_VENUE_BANNER_ITEMS = buildHeroVenueBannerItems();
