"use client";

import Link from "next/link";
import { useLinkStatus } from "next/link";
import type { ReactNode } from "react";

function NavLinkLabel({ children }: { children: ReactNode }) {
  const { pending } = useLinkStatus();
  return (
    <span className="inline-flex items-center gap-2" aria-busy={pending || undefined} data-pending={pending || undefined}>
      {children}
    </span>
  );
}

/** One class recipe for every nav item (header tab, drawer row, external drawer row). */
export function navItemClassName(active: boolean, className = "") {
  return `nav-link nav-tab inline-flex min-h-11 items-center rounded-[var(--radius-control)] px-3 py-2 ${
    active ? "text-foreground" : "text-muted hover:text-foreground"
  } ${className}`;
}

export function NavLink({
  href,
  active,
  children,
  className = "",
  onClick,
}: {
  href: string;
  active: boolean;
  children: ReactNode;
  className?: string;
  onClick?: () => void;
}) {
  return (
    <Link
      href={href}
      prefetch
      aria-current={active ? "page" : undefined}
      onClick={onClick}
      className={navItemClassName(active, className)}
    >
      <NavLinkLabel>{children}</NavLinkLabel>
    </Link>
  );
}

export function NavDrawerLink({
  href,
  active,
  children,
  className = "",
  onClick,
}: {
  href: string;
  active: boolean;
  children: ReactNode;
  className?: string;
  onClick?: () => void;
}) {
  return <NavLink href={href} active={active} onClick={onClick} className={`text-sm ${className}`}>{children}</NavLink>;
}

/** External destination in a drawer list: same row as NavDrawerLink, opening a new tab. */
export function NavDrawerExternalLink({
  href,
  label,
  title,
  children,
}: {
  href: string;
  label: string;
  title?: string;
  children: ReactNode;
}) {
  return (
    <a href={href} aria-label={label} title={title} target="_blank" rel="noopener noreferrer" className={navItemClassName(false, "text-sm")}>
      <span className="inline-flex items-center gap-2">{children}</span>
    </a>
  );
}
