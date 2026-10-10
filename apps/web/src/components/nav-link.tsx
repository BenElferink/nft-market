"use client";

import Link from "next/link";
import { useLinkStatus } from "next/link";
import type { ReactNode } from "react";

function NavLinkLabel({ children }: { children: ReactNode }) {
  const { pending } = useLinkStatus();
  return (
    <span className="inline-flex" aria-busy={pending || undefined} data-pending={pending || undefined}>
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
      className={`nav-link rounded-full px-3 py-1.5 ${
        active
          ? "bg-accent/12 text-accent ring-1 ring-accent/20 shadow-[inset_0_1px_0_var(--glass-shine)]"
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
      className={`nav-link rounded-lg px-3 py-2 text-sm ${
        active ? "bg-accent/12 text-accent ring-1 ring-accent/20" : "hover:bg-card"
      } ${className}`}
    >
      <NavLinkLabel>{children}</NavLinkLabel>
    </Link>
  );
}
