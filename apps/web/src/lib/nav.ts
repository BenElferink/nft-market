import { Compass, Grid2X2, Heart, BadgePercent, Blocks } from "lucide-react";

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

/** Burger menu order: Market, Collections, Activity (rendered between the two lists), Favorites, Protocol, Fee benefits. */
export const MENU_NAV_BEFORE_ACTIVITY = HEADER_NAV;
export const MENU_NAV_AFTER_ACTIVITY = [byHref("/favorites"), byHref("/protocol"), byHref("/discounts")] as const;

/** Footer DOM order (also its visual order): Market, Collections, Favorites, Protocol, Fee benefits. */
export const FOOTER_NAV = [...MENU_NAV_BEFORE_ACTIVITY, ...MENU_NAV_AFTER_ACTIVITY] as const;
