"use client";

import Link from "next/link";
import { shortAddr, walletPath } from "@/lib/address";

export function TruncatedAddress({
  address,
  className = "",
  testId = "offer-address",
}: {
  address: string;
  className?: string;
  testId?: string;
}) {
  const label = shortAddr(address);
  return (
    <Link
      href={walletPath(address)}
      data-testid={testId}
      title={address}
      aria-label={`Wallet ${label}`}
      className={`font-mono text-xs text-muted hover:text-foreground ${className}`}
      onClick={(event) => event.stopPropagation()}
    >
      {label}
    </Link>
  );
}
