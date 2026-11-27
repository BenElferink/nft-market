import { LEGAL_LINKS } from "@/lib/legal";
import { Compass, Grid2X2, Heart, BadgePercent, Blocks, FileText, ShieldCheck } from "lucide-react";

/** Canonical destinations and glyphs shared by every navigation surface. */
export const NAV = [
  { href: "/", label: "Market", icon: Compass },
  { href: "/collections", label: "Collections", icon: Grid2X2 },
  { href: "/protocol", label: "Protocol", icon: Blocks },
] as const;

/** The desktop header bar omits Protocol; it stays in the burger menu and footer. */
export const HEADER_NAV = NAV.filter((item) => item.href !== "/protocol");

export const PERSONAL_NAV = [
  { href: "/favorites", label: "Favorites", icon: Heart },
  { href: "/discounts", label: "Fee benefits", icon: BadgePercent },
] as const;

const byHref = (href: string) => [...NAV, ...PERSONAL_NAV].find((item) => item.href === href)!;

/** Burger menu order: Market, Collections, Activity (rendered between the two lists), Favorites, Fee benefits, Protocol. */
export const MENU_NAV_BEFORE_ACTIVITY = HEADER_NAV;
export const MENU_NAV_AFTER_ACTIVITY = [byHref("/favorites"), byHref("/discounts"), byHref("/protocol")] as const;

/** Footer DOM order (also its visual order): Market, Collections, Favorites, Fee benefits, Protocol. */
export const FOOTER_NAV = [...MENU_NAV_BEFORE_ACTIVITY, ...MENU_NAV_AFTER_ACTIVITY] as const;

/** Brand and coverage facts shown in both the footer and the menu's About block. */
export const SOCIAL_X = {
  href: "https://x.com/aggro_pro",
  label: "Aggro on X (@aggro_pro)",
  title: "Follow @aggro_pro on X",
} as const;

export const CHAIN_COVERAGE = [
  { chain: "cardano", label: "Cardano", soon: false },
  { chain: "midnight", label: "Midnight", soon: true },
] as const;

/** The menu's About block renders this list; the footer shows the same legal links beside the chain coverage. */
export const ABOUT_LINKS = LEGAL_LINKS.map((link) => ({ ...link, icon: link.href === "/privacy" ? ShieldCheck : FileText }));
