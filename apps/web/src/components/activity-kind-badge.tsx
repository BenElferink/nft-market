import type { HTMLAttributes } from "react";
import {
  ArrowDownUp,
  Check,
  CircleDollarSign,
  HandCoins,
  Tag,
  Undo2,
  X,
  PackageMinus,
  type LucideIcon,
} from "lucide-react";
import type { ActivityEvent } from "@/lib/catalog-types";
import { Badge, badgeIconClass, type BadgeSize, type BadgeVariant } from "@/components/badge";

/** Collection offers and placed offers share this visual identity. */
export { HandCoins as OfferIcon } from "lucide-react";

const ACTIVITY_KIND: Record<ActivityEvent["kind"], { label: string; variant: BadgeVariant; Icon: LucideIcon }> = {
  list: { label: "Listed", variant: "cardano", Icon: Tag },
  sale: { label: "Sold", variant: "up", Icon: CircleDollarSign },
  "update-price": { label: "Price updated", variant: "accent", Icon: ArrowDownUp },
  "redeem-activity": { label: "Activity redeemed", variant: "accent", Icon: HandCoins },
  "update-auction": { label: "Auction updated", variant: "accent", Icon: ArrowDownUp },
  unlist: { label: "Unlisted", variant: "down", Icon: PackageMinus },
  bid: { label: "Offer placed", variant: "accent", Icon: HandCoins },
  accept: { label: "Offer accepted", variant: "up", Icon: Check },
  reject: { label: "Offer rejected", variant: "down", Icon: X },
  cancel: { label: "Offer cancelled", variant: "default", Icon: Undo2 },
};

export function ActivityKindBadge({ kind, size = "m", ...props }: Omit<HTMLAttributes<HTMLSpanElement>, "children"> & {
  kind: ActivityEvent["kind"];
  size?: BadgeSize;
}) {
  const { label, variant, Icon } = ACTIVITY_KIND[kind];
  return <Badge {...props} size={size} variant={variant} icon={<Icon className={badgeIconClass(size)} />}>
    {label}
  </Badge>;
}
