// Match the storefront crest and wordmark without importing its wallet or
// Next.js runtime into the private console.
export function Brand() {
  return (
    <span className="brand" aria-label="Aggro Pro control room">
      <svg
        viewBox="0 0 32 32"
        fill="none"
        aria-hidden="true"
        className="brand-crest"
      >
        <circle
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
          d="M16 5.9L23.7 22.4L22.15 24.15H9.85L8.3 22.4Z M16 11.2L19.15 18.5H12.85Z"
        />
        <path
          fill="var(--accent)"
          fillRule="evenodd"
          d="M16 5.9L23.7 22.4L22.15 24.15H16Z M16 11.2L19.15 18.5H16Z"
        />
        <path
          stroke="var(--accent)"
          strokeOpacity="0.38"
          strokeWidth="0.4"
          d="M16 5.9L23.7 22.4L22.15 24.15H9.85L8.3 22.4Z"
        />
        <path
          fill="var(--accent)"
          fillOpacity="0.28"
          d="M16 13.85L17.4 15.7 16 17.55 14.6 15.7Z"
        />
      </svg>
      <span className="brand-word">
        Aggro <span className="pro-tag">PRO</span>
      </span>
      <span className="brand-divider" aria-hidden="true" />
      <span className="brand-caption">Control room</span>
    </span>
  );
}
