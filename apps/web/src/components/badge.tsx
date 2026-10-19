import type { HTMLAttributes, ReactNode } from "react";

export type BadgeSize = "s" | "m" | "l";
export type BadgeVariant = "default" | "accent" | "cardano" | "midnight" | "up" | "down";

const SIZE_CLASS: Record<BadgeSize, string> = {
  s: "badge-s",
  m: "badge-m",
  l: "badge-l",
};

function variantClasses(variant: BadgeVariant): string[] {
  if (variant === "default") return [];
  return [`badge-${variant}`, `chip-${variant}`];
}

export function badgeIconClass(size: BadgeSize = "m"): string {
  if (size === "s") return "h-3.5 w-3.5";
  if (size === "l") return "h-4 w-4";
  return "h-3.5 w-3.5";
}

export function badgeClassName({
  size = "m",
  variant = "default",
  className,
}: {
  size?: BadgeSize;
  variant?: BadgeVariant;
  className?: string;
} = {}): string {
  return ["badge", "chip", SIZE_CLASS[size], ...variantClasses(variant), className]
    .filter(Boolean)
    .join(" ");
}

export function Badge({
  size = "m",
  variant = "default",
  className,
  children,
  icon,
  ...props
}: HTMLAttributes<HTMLSpanElement> & {
  size?: BadgeSize;
  variant?: BadgeVariant;
  children?: ReactNode;
  icon?: ReactNode;
}) {
  return (
    <span className={badgeClassName({ size, variant, className })} {...props}>
      {icon ? <span className="badge-icon" aria-hidden="true">{icon}</span> : null}
      {children}
    </span>
  );
}
