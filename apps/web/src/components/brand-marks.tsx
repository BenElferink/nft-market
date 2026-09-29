import type { ChainId } from "@aggro/types";
import { AggroMark } from "@/components/wordmark";

const CHAIN_SRC: Record<ChainId, string> = {
  cardano: "/brands/chains/cardano.svg",
  midnight: "/brands/chains/midnight.svg",
};

export function ChainMark({
  chain,
  className = "h-3.5 w-3.5",
}: {
  chain: ChainId;
  className?: string;
}) {
  return (
    // Cardano and Midnight chain marks.
    // eslint-disable-next-line @next/next/no-img-element
    <img
      src={CHAIN_SRC[chain]}
      alt=""
      className={`${className} object-contain`}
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
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <rect
        x="3"
        y="6"
        width="18"
        height="13"
        rx="3"
        fill="currentColor"
        opacity="0.18"
      />
      <rect
        x="3"
        y="6"
        width="18"
        height="13"
        rx="3"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.6"
      />
      <circle cx="16.2" cy="12.5" r="1.2" fill="currentColor" />
    </svg>
  );
}

export function BurgerGlyph({ className = "h-5 w-5" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.8"
        strokeLinecap="round"
        d="M4.5 7h15M4.5 12h15M4.5 17h15"
      />
    </svg>
  );
}

export function CartGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinejoin="round"
        d="M4.2 5.2h1.7l1.4 11.2h11.2l1.6-7.6H7.1"
      />
      <circle cx="10" cy="18.6" r="1.15" fill="currentColor" />
      <circle cx="16.4" cy="18.6" r="1.15" fill="currentColor" />
    </svg>
  );
}

export function LockGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <rect
        x="5.2"
        y="10.8"
        width="13.6"
        height="9.4"
        rx="2.2"
        fill="currentColor"
        opacity="0.18"
      />
      <rect
        x="5.2"
        y="10.8"
        width="13.6"
        height="9.4"
        rx="2.2"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
      />
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinecap="round"
        d="M8.2 10.8V7.8a3.8 3.8 0 0 1 7.6 0v3"
      />
    </svg>
  );
}

export function UnlockGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <rect
        x="5.2"
        y="10.8"
        width="13.6"
        height="9.4"
        rx="2.2"
        fill="currentColor"
        opacity="0.18"
      />
      <rect
        x="5.2"
        y="10.8"
        width="13.6"
        height="9.4"
        rx="2.2"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
      />
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinecap="round"
        d="M8.2 10.8V7.6a3.8 3.8 0 0 1 7.4-1.2"
      />
    </svg>
  );
}

export function ResyncGlyph({ className = "h-4 w-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M20 7v5h-5M4 17v-5h5M5.2 9.4A7.2 7.2 0 0 1 18 6.8M18.8 14.6A7.2 7.2 0 0 1 6 17.2"
      />
    </svg>
  );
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
