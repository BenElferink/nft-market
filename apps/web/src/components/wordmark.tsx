import { ProTag } from "@/components/pro-tag";

export { ProTag };

/** Shared brand actions; text labels remain meaningful without their colors. */
export function SiteActions({ className = "", showSuffix = true }: { className?: string; showSuffix?: boolean }) {
  return <span className={className}><span className="text-up">Buy</span><span className="text-muted"> · </span><span className="text-down">Sell</span><span className="text-muted"> · </span><span className="text-accent">Offer</span>{showSuffix ? <span className="text-muted"> · only on Aggro</span> : null}</span>;
}

const CREST =
  "M16 5.9L23.7 22.4L22.15 24.15H9.85L8.3 22.4Z M16 11.2L19.15 18.5H12.85Z";
const CREST_RIGHT = "M16 5.9L23.7 22.4L22.15 24.15H16Z M16 11.2L19.15 18.5H16Z";

export function AggroMark({
  className = "h-7 w-7",
  animated = true,
}: {
  className?: string;
  animated?: boolean;
}) {
  return (
    <svg
      viewBox="0 0 32 32"
      className={className}
      fill="none"
      aria-hidden="true"
      data-testid="aggro-mark"
    >
      <circle
        className={animated ? "aggro-mark-orbit" : undefined}
        cx="16"
        cy="16"
        r="13.95"
        stroke="var(--accent)"
        strokeWidth="1.2"
        strokeOpacity="0.55"
      />
      <circle
        cx="16"
        cy="16"
        r="12.2"
        stroke="var(--accent)"
        strokeWidth="0.55"
        strokeOpacity="0.28"
      />
      <path
        fill="color-mix(in srgb, var(--accent) 55%, #1a1233)"
        fillRule="evenodd"
        d={CREST}
      />
      <path fill="var(--accent)" fillRule="evenodd" d={CREST_RIGHT} />
      <path
        fill="none"
        stroke="var(--accent)"
        strokeOpacity="0.38"
        strokeWidth="0.4"
        strokeLinejoin="miter"
        d="M16 5.9L23.7 22.4L22.15 24.15H9.85L8.3 22.4Z"
      />
      <path
        className={animated ? "aggro-mark-core" : undefined}
        fill="var(--accent)"
        fillOpacity="0.28"
        d="M16 13.85L17.4 15.7 16 17.55 14.6 15.7Z"
      />
    </svg>
  );
}

export function Wordmark({ className = "" }: { className?: string }) {
  return (
    <span className={`flex items-center gap-2 ${className}`}>
      <AggroMark />
      <span className="flex items-center gap-1.5">
        <span className="text-[17px] font-semibold tracking-[-0.04em]">
          Aggro
        </span>
        {" "}
        <ProTag />
      </span>
    </span>
  );
}
