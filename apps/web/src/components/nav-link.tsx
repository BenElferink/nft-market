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
      className={`nav-link nav-tab inline-flex min-h-11 items-center rounded-[var(--radius-control)] px-3 py-2 ${
        active
          ? "text-foreground"
          : "text-muted hover:text-foreground"
      } ${className}`}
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
  return (
    <Link
      href={href}
      prefetch
      aria-current={active ? "page" : undefined}
      onClick={onClick}
      className={`nav-link inline-flex min-h-11 items-center rounded-[var(--radius-control)] px-3 py-2 text-sm ${
        active ? "bg-[var(--glass-strong)] text-foreground" : "hover:bg-card"
      } ${className}`}
    >
      <NavLinkLabel>{children}</NavLinkLabel>
    </Link>
  );
}
