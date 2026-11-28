"use client";

import { FullValue } from "@/components/full-value";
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
    <FullValue
      value={address}
      display={label}
      copyLabel={`Copy address ${label}`}
      href={walletPath(address)}
      linkLabel={`Wallet ${label}`}
      testId={testId}
      className={`font-mono text-xs text-muted ${className}`}
    />
  );
}
