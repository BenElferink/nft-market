import { Wallet, Menu, ShoppingCart, LockKeyhole, LockKeyholeOpen, RefreshCw } from "lucide-react";
import type { ChainId } from "@aggro/types";
import { AggroMark } from "@/components/wordmark";

export function ChainMark({
  chain,
  className = "h-3.5 w-3.5",
}: {
  chain: ChainId;
  className?: string;
}) {
  return (
    <span
      aria-hidden="true"
      data-chain={chain}
      className={`chain-mark ${className}`}
    />
  );
}

export function AggroGlyph({
  className = "h-full w-full",
}: {
  className?: string;
}) {
  return <AggroMark className={className} animated={false} />;
}

export function WalletGlyphMark({
  className = "h-4 w-4",
}: {
  className?: string;
}) {
  return <Wallet className={className} aria-hidden="true" />;
}

export function BurgerGlyph({ className = "h-5 w-5" }: { className?: string }) {
  return <Menu className={className} aria-hidden="true" />;
}

export function CartGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return <ShoppingCart className={className} aria-hidden="true" />;
}

export function LockGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return <LockKeyhole className={className} aria-hidden="true" />;
}

export function UnlockGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return <LockKeyholeOpen className={className} aria-hidden="true" />;
}

export function ResyncGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return <RefreshCw className={className} aria-hidden="true" />;
}

export function XGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <path
        fill="currentColor"
        d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-4.714-6.231-5.401 6.231H2.74l7.727-8.835L1.254 2.25H8.08l4.253 5.622L18.244 2.25zm-1.161 17.52h1.833L7.084 4.126H5.117z"
      />
    </svg>
  );
}
