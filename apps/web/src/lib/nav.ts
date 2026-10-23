import { Compass, Grid2X2, Heart, BadgePercent, HandCoins } from "lucide-react";

/** Canonical destinations and glyphs shared by every navigation surface. */
export const NAV = [
  { href: "/", label: "Market", icon: Compass },
  { href: "/collections", label: "Collections", icon: Grid2X2 },
  { href: "/market/activity-redemption", label: "Redemptions", icon: HandCoins },
] as const;

export const PERSONAL_NAV = [
  { href: "/favorites", label: "Favorites", icon: Heart },
  { href: "/discounts", label: "Fee benefits", icon: BadgePercent },
] as const;
