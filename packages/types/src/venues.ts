import { MARKET_PROFILES } from "./market-profile.ts";
import { marketAddressIdentity } from "./market-address.ts";

export type Venue =
  | "aggro"
  | "jpg-v2"
  | "jpg-v3"
  | "wayup"
  | "flipr"
  | "jamonbread"
  | "crashr"
  | "tokhun"
  | "cnftio"
  | "genesishouse"
  | "tokenriot"
  | "spacebudz";

export const VENUE_LABEL: Record<Venue, string> = {
  aggro: "Aggro",
  "jpg-v2": "JPG Store",
  "jpg-v3": "JPG Store",
  wayup: "Wayup",
  flipr: "Flipr",
  jamonbread: "Jam on Bread",
  crashr: "Crashr",
  tokhun: "Tokhun",
  cnftio: "CNFT.io",
  genesishouse: "Genesis House",
  tokenriot: "Token Riot",
  spacebudz: "SpaceBudz",
};

/**
 * Live third-party script addresses (mainnet).
 * Aggro Ask/Bid/registry come from the installed immutable contract release.
 * These third-party addresses are mainnet.
 *
 * Flipr / Tokhun: CRFA registry enterprise scripts.
 * Jam on Bread: InstantBuy + Offer hashes from the published SDK, plus each
 * accepted stake credential (listings sit at script+script addresses).
 * Crashr: ask/offer validator enterprise and script+stake forms, still gated.
 * Wayup: Anvil ask (script hash a76f0fb8…). Listings often sit at script+stake
 * forms of the same payment credential; watch enterprise plus known bases.
 * CNFT.io V1–V3 and Genesis House: published enterprise marketplace scripts.
 * Token Riot: marketplace script hash 38775688… (Strica registry).
 * SpaceBudz: SpaceBudz.io V1 launch (aba3c291…) and V1 (0449932f…) market scripts; indexing only.
 */
export const VENUE_ADDRESSES = {
  "jpg-v2":
    "addr1zxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tvpw288a4x0xf8pxgcntelxmyclq83s0ykeehchz2wtspks905plm",
  "jpg-v2-enterprise":
    "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh",
  "jpg-v2-buysell":
    "addr1w999n67e86jn6xal07pzxtrmqynspgx0fwmcmpua4wc6yzsxpljz3",
  "jpg-v2-offers-v1":
    "addr1zxj47sy4qxlktqzmkrw8dahe46gtv8seakrshsqz26qnvzypw288a4x0xf8pxgcntelxmyclq83s0ykeehchz2wtspksr3q9nx",
  "jpg-v2-offers-v1-enterprise":
    "addr1wxj47sy4qxlktqzmkrw8dahe46gtv8seakrshsqz26qnvzqzuwupu",
  "jpg-v3":
    "addr1x8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7efvjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8ekstg4qrx",
  "jpg-v3-ask-v1":
    "addr1w8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7eg0fcr8k",
  wayup: "addr1wxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mtg578qlk",
  "flipr-v1": "addr1wxkqxmfkt6jas8mul0luqea8c5vsg8reu3ak3v9cswmm6yg2u9mrh",
  "flipr-v2": "addr1w8cklyxvkfu4k9k9tevcnqsrk5fxc5rvw2fqwxfvjaswrrgzlu9dt",
  tokhun: "addr1wyl5fauf4m4thqze74kvxk8efcj4n7qjx005v33ympj7uwsscprfk",
  jamonbread: "addr1wxppkjlh4t6g60nyrntsx40cdh5l76l3a7te2z5trjth98qc6mflw",
  "jamonbread-ib": "addr1w88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6qr60ywn",
  "jamonbread-offer": "addr1w8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9gkrrs34",
  crashr: "addr1wy0fldan067kk4zgsqc4wh78saca07fpc6cg3jy32efet6cam5xpd",
  "crashr-ask":
    "addr1xy0fldan067kk4zgsqc4wh78saca07fpc6cg3jy32efet6evjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8ekscg9taa",
  "cnftio-v1": "addr1wx38kptjhuurcag7zdvh5cq98rjxt0ulf6ed7jtmz5gpkfcgjyyx3",
  "cnftio-v2": "addr1w9yr0zr530tp9yzrhly8lw5upddu0eym3yh0mjwa0qlr9pgmkzgv0",
  "cnftio-v3": "addr1w89s3lfv7gkugker5llecq6x3k2vjvfnvp4692laeqe6w6s93vj3j",
  "genesishouse-v1": "addr1w895peuljuv63nx0an8rpam5v869ddyju5c8yv0xv9tujfg706num",
  genesishouse: "addr1w8l8v25scnn68s5ppad5u2ehl9hsf8p94ytjq38gdu3lgnscg4pa8",
  "genesishouse-v3": "addr1wxz62xuzeujtuuzn2ewkrzwmm2pf79kfc84lrnjsd9ja2jscv3gy0",
  "genesishouse-v4": "addr1w8wluwhuyjy3sa5q5qrgqpr46aupxste82c5x2lhlman00c8yu5p2",
  tokenriot: "addr1wyu8w45g3uqpdk7d7ksaw7qk4j58uenqqgr4eu3zrfsje0cu7alse",
  "tokenriot-base": "addr1xyu8w45g3uqpdk7d7ksaw7qk4j58uenqqgr4eu3zrfsje06nazx36k8xtuv03fk4sqmyxse0rxmjxkhtrpv0feywkw4sfm7c0v",
  "spacebudz-v1-launch": "addr1wx468s53gytznzs5dt6hmq2kk9vr7xplcpwq4fywa9d7cug7fd0ed",
  spacebudz: "addr1wyzynye0nksztrfzpsulsq7whr3vgh7uvp0gm4p0x42ckkqqq6kxq",
} as const;

/** Jam on Bread InstantBuy (script hash ceb5d9e9…) + each published stake credential. */
export const JAMONBREAD_INSTANT_BUY_ADDRESSES = [
  VENUE_ADDRESSES["jamonbread-ib"],
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6q78mm0x2273ryh5kr3kp4962xvkky2k9g25l9cdwxmjx2q7fznku",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6p68l2t5nx0a2et4asn3w8str782h4xp4hyt92kjjcssrns0wwpea",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6zkwyze9yx5quq2p60u2urz6geu0lhx7d9xmmh0v9r2vtgq8knznf",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc687w85cfhlnk4spjnmejeuhakvsqnvv4hp47257v3j68k5q9v7rf4",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc69qes498pl3txe6hkqrj2qzx3e4x7wrj66ye9739uv48ceskrvumn",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc68vd278tr26lgnytp8vg8qceqrvwtera43uuujza8qq4pmqe8s9u9",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6qkqt76lg22kjjmnns37fmyue765qz347sxfnyks27ysqaqd3ph23",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc69hyux9r0aaw20f44z4lwsgjhvpc6lfu62t06dx4wrrvwcs5kmt75",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6x7s0jz0rzkvuyqg5ve3e744sk7fes8tydsy8hvwafv6ntscvahss",
  "addr1x88ttk0fk6ssan4g2uf2xtx3anppy3djftmkg959tufsc6xwmsmglg0fq27yrn76cqp37amretgwxh8kzsjqac49spaqdwhppx",
] as const;

/** Jam on Bread Offer (script hash f93ccc5c…) + each published stake credential. */
export const JAMONBREAD_OFFER_ADDRESSES = [
  VENUE_ADDRESSES["jamonbread-offer"],
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9g78mm0x2273ryh5kr3kp4962xvkky2k9g25l9cdwxmjx2q7x5t4x",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9f68l2t5nx0a2et4asn3w8str782h4xp4hyt92kjjcssrns0pce68",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl92kwyze9yx5quq2p60u2urz6geu0lhx7d9xmmh0v9r2vtgq8e96sn",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl907w85cfhlnk4spjnmejeuhakvsqnvv4hp47257v3j68k5q9rgm20",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9dqes498pl3txe6hkqrj2qzx3e4x7wrj66ye9739uv48ceskv6ycf",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl90vd278tr26lgnytp8vg8qceqrvwtera43uuujza8qq4pmqegxall",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9gkqt76lg22kjjmnns37fmyue765qz347sxfnyks27ysqaqd7h0ft",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9dhyux9r0aaw20f44z4lwsgjhvpc6lfu62t06dx4wrrvwcs5ednaw",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9w7s0jz0rzkvuyqg5ve3e744sk7fes8tydsy8hvwafv6ntscrt0n2",
  "addr1x8unenzudp8zmymddfdjr765lg2dapkx9twvlyt0x8gtl9wwmsmglg0fq27yrn76cqp37amretgwxh8kzsjqac49spaqdppezu",
] as const;

export const FLIPR_ADDRESSES = [VENUE_ADDRESSES["flipr-v1"], VENUE_ADDRESSES["flipr-v2"]] as const;
export const TOKHUN_ADDRESSES = [VENUE_ADDRESSES.tokhun] as const;
export const CRASHR_ADDRESSES = [VENUE_ADDRESSES.crashr, VENUE_ADDRESSES["crashr-ask"]] as const;
export const CNFTIO_ADDRESSES = [
  VENUE_ADDRESSES["cnftio-v1"],
  VENUE_ADDRESSES["cnftio-v2"],
  VENUE_ADDRESSES["cnftio-v3"],
] as const;
export const GENESISHOUSE_ADDRESSES = [VENUE_ADDRESSES.genesishouse, VENUE_ADDRESSES["genesishouse-v1"], VENUE_ADDRESSES["genesishouse-v3"], VENUE_ADDRESSES["genesishouse-v4"]] as const;
export const TOKENRIOT_ADDRESSES = [VENUE_ADDRESSES.tokenriot, VENUE_ADDRESSES["tokenriot-base"]] as const;
export const SPACEBUDZ_ADDRESSES = [VENUE_ADDRESSES.spacebudz, VENUE_ADDRESSES["spacebudz-v1-launch"]] as const;
export const JAMONBREAD_ADDRESSES = [
  VENUE_ADDRESSES.jamonbread,
  ...JAMONBREAD_INSTANT_BUY_ADDRESSES,
  ...JAMONBREAD_OFFER_ADDRESSES,
] as const;

/** Wayup ask enterprise + observed script+stake listing addresses. */
export const WAYUP_ADDRESSES = [
  VENUE_ADDRESSES.wayup,
  "addr1zxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mtwnqgzujmzrm0fg8l869kgq5p3jj09a6f88qtcwga9we20q0d25pg",
  "addr1zxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mt0pcdsfkg3utp0vc86err6pers6axfqpffwwq2758qak7dsm8rr2z",
  "addr1zxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mt2emz96ge24vtxj6zv4qedvavcgr0ywlqyu520fnl0d35tqhq5stm",
  "addr1zxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mtwgsty63nwsyxy8z9c7p09swtrs9ukeezhsyx4pz2yghu4qjwe36m",
] as const;

export const JPG_V3_ADDRESSES = [
  VENUE_ADDRESSES["jpg-v3"],
  VENUE_ADDRESSES["jpg-v3-ask-v1"],
] as const;

const JPG_V2_SET = new Set<string>([
  VENUE_ADDRESSES["jpg-v2"],
  VENUE_ADDRESSES["jpg-v2-enterprise"],
  VENUE_ADDRESSES["jpg-v2-buysell"],
  VENUE_ADDRESSES["jpg-v2-offers-v1"],
  VENUE_ADDRESSES["jpg-v2-offers-v1-enterprise"],
]);

const ADDRESS_VENUE: Array<[Set<string>, Venue]> = [
  [JPG_V2_SET, "jpg-v2"],
  [new Set(JPG_V3_ADDRESSES), "jpg-v3"],
  [new Set(WAYUP_ADDRESSES), "wayup"],
  [new Set(FLIPR_ADDRESSES), "flipr"],
  [new Set(JAMONBREAD_ADDRESSES), "jamonbread"],
  [new Set(CRASHR_ADDRESSES), "crashr"],
  [new Set(TOKHUN_ADDRESSES), "tokhun"],
  [new Set(CNFTIO_ADDRESSES), "cnftio"],
  [new Set(GENESISHOUSE_ADDRESSES), "genesishouse"],
  [new Set(TOKENRIOT_ADDRESSES), "tokenriot"],
  [new Set(SPACEBUDZ_ADDRESSES), "spacebudz"],
];

/** True when `address` is a known marketplace script, not a wallet lister. */
export function isVenueScriptAddress(address: string, extra?: Partial<Record<Venue, string[]>>): boolean {
  return venueFromAddress(address, extra) != null;
}

export function venueFromAddress(address: string, extra?: Partial<Record<Venue, string[]>>): Venue | null {
  const identity = marketAddressIdentity(address);
  if (!identity) return null;
  const known = MARKET_PROFILES.find(p => p.network === identity.network && p.paymentHash === identity.paymentHash);
  if (known) {
    if (!["ask", "offer", "swap", "market"].includes(known.role)) return null;
    return isVenue(known.venue) ? known.venue : null;
  }
  for (const [addrs, venue] of ADDRESS_VENUE) {
    if (addrs.has(address)) return venue;
  }
  if (extra) {
    for (const [venue, addrs] of Object.entries(extra) as Array<[Venue, string[]]>) {
      if (addrs.includes(address)) return venue;
    }
  }
  return null;
}

function isVenue(value: string): value is Venue { return Object.hasOwn(VENUE_LABEL, value); }

export function defaultWatchAddresses(extra: string[] = []): string[] {
  return [
    ...new Set([
      ...extra,
      ...Object.values(VENUE_ADDRESSES),
      ...WAYUP_ADDRESSES,
      ...JAMONBREAD_INSTANT_BUY_ADDRESSES,
      ...JAMONBREAD_OFFER_ADDRESSES,
    ]),
  ];
}

/** On-chain actions a venue's watched scripts actually support. */
export type VenueAction =
  | "buy"
  | "unlist"
  | "list"
  | "offer"
  | "collectionOffer"
  | "acceptOffer"
  | "cancelOffer"
  | "updatePrice"
  | "migrate";

export type VenueCapabilities = Record<VenueAction, boolean>;

function caps(overrides: Partial<VenueCapabilities> = {}): VenueCapabilities {
  return {
    buy: true,
    unlist: true,
    list: false,
    offer: false,
    collectionOffer: false,
    acceptOffer: false,
    cancelOffer: false,
    updatePrice: false,
    migrate: true,
    ...overrides,
  };
}

/**
 * Aggro Ask/Bid/registry cover list, unlist, buy, asset+collection offers, and
 * in-place price updates. Foreign settlement is gated by the exact deployment
 * profile, independently from order creation. Use marketOrderCan for foreign
 * orders; venue-wide flags deliberately cannot authorize one contract version.
 * New listings and new bids always go on Aggro.
 * `migrate` means unlist on that venue and relist on Aggro.
 */
export const VENUE_CAPABILITIES: Record<Venue, VenueCapabilities> = {
  aggro: caps({
    list: true,
    offer: true,
    collectionOffer: true,
    acceptOffer: true,
    cancelOffer: true,
    updatePrice: true,
    migrate: false,
  }),
  "jpg-v2": caps({ buy: false, unlist: false, migrate: false }),
  "jpg-v3": caps({ buy: false, unlist: false, migrate: false }),
  wayup: caps({ buy: false, unlist: false, migrate: false }),
  flipr: caps({ buy: false, unlist: false, migrate: false }),
  jamonbread: caps({ buy: false, unlist: false, migrate: false }),
  crashr: caps({ buy: false, unlist: false, migrate: false }),
  tokhun: caps({ buy: false, unlist: false, migrate: false }),
  cnftio: caps({ buy: false, unlist: false, migrate: false }),
  genesishouse: caps({ buy: false, unlist: false, migrate: false }),
  tokenriot: caps({ buy: false, unlist: false, migrate: false }),
  spacebudz: caps({ buy: false, unlist: false, migrate: false }),
};

export function venueCan(venue: Venue, action: VenueAction): boolean {
  return VENUE_CAPABILITIES[venue][action];
}

/** JPG v2 and v3 share one filter option and badge label. */
export const JPG_VENUES: readonly Venue[] = ["jpg-v2", "jpg-v3"];

/** Stable order for venue filter controls. JPG appears once (jpg-v3 key covers both). */
export const VENUE_FILTER_ORDER: Venue[] = [
  "aggro",
  "jamonbread",
  "jpg-v3",
  "wayup",
  "flipr",
  "crashr",
  "tokhun",
  "cnftio",
  "genesishouse",
  "tokenriot",
  "spacebudz",
];

/** @deprecated Prefer `VENUE_FILTER_ORDER` for filter menus. */
export const VENUE_ORDER: Venue[] = VENUE_FILTER_ORDER;

function jpgVenue(venue: Venue): boolean {
  return JPG_VENUES.includes(venue);
}

/** `undefined` selected means every venue (the All view). */
export function matchesVenue(venue: Venue, selected?: Venue): boolean {
  if (!selected) return true;
  if (jpgVenue(selected)) return jpgVenue(venue);
  return venue === selected;
}

export function venueActionUnavailable(venue: Venue, action: VenueAction): string {
  if (action === "offer" || action === "collectionOffer") {
    return `Offers are not available on ${VENUE_LABEL[venue]}`;
  }
  if (action === "updatePrice") {
    return `Price updates are not available on ${VENUE_LABEL[venue]}`;
  }
  if (action === "migrate") {
    return `Migrate is not available on ${VENUE_LABEL[venue]}`;
  }
  if (action === "list") {
    return `List is not available on ${VENUE_LABEL[venue]}`;
  }
  if (action === "unlist") {
    return `Unlist is not available on ${VENUE_LABEL[venue]}`;
  }
  return `Buy is not available on ${VENUE_LABEL[venue]}`;
}
