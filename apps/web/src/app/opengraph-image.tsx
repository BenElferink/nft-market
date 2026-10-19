import { ImageResponse } from "next/og";
import {
  BRAND_DOWN,
  BRAND_UP,
  BRAND_VIOLET,
  SITE_BLURB,
  SITE_DESCRIPTION,
  SITE_HEADLINE,
  SITE_NAME,
} from "@aggro/types";

export const alt = SITE_DESCRIPTION;
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

export default function OpenGraphImage() {
  return new ImageResponse(
    (
      <div
        style={{
          width: "100%",
          height: "100%",
          display: "flex",
          flexDirection: "column",
          justifyContent: "center",
          padding: 80,
          background: "#07060b",
          color: "#f5f2ff",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", gap: 18, marginBottom: 48 }}>
          <svg width="64" height="64" viewBox="0 0 32 32">
            <circle cx="16" cy="16" r="13.95" fill="none" stroke={BRAND_VIOLET} strokeWidth="1.2" strokeOpacity="0.55" />
            <circle cx="16" cy="16" r="12.2" fill="none" stroke={BRAND_VIOLET} strokeWidth="0.55" strokeOpacity="0.28" />
            <path
              fill="#45309e"
              fillRule="evenodd"
              d="M16 5.9L23.7 22.4L22.15 24.15H9.85L8.3 22.4Z M16 11.2L19.15 18.5H12.85Z"
            />
            <path
              fill={BRAND_VIOLET}
              fillRule="evenodd"
              d="M16 5.9L23.7 22.4L22.15 24.15H16Z M16 11.2L19.15 18.5H16Z"
            />
            <path fill="#efeaff" d="M16 13.85L17.4 15.7 16 17.55 14.6 15.7Z" />
          </svg>
          <div style={{ display: "flex", alignItems: "center", gap: 12, fontSize: 40, fontWeight: 650, letterSpacing: "-0.04em" }}>
            {SITE_NAME}
            <div
              style={{
                display: "flex",
                alignItems: "center",
                height: 28,
                padding: "0 10px",
                borderRadius: 5,
                fontSize: 14,
                fontWeight: 700,
                letterSpacing: "0.14em",
                color: "#f5f2ff",
                borderLeft: `3px solid ${BRAND_VIOLET}`,
                background: "#211a31",
              }}
            >
              PRO
            </div>
          </div>
        </div>
        <div style={{ fontSize: 72, fontWeight: 650, letterSpacing: "-0.04em", lineHeight: 1.05, color: BRAND_VIOLET }}>
          {SITE_HEADLINE}
        </div>
        <div style={{ display: "flex", marginTop: 24, fontSize: 32, gap: 10 }}>
          <span style={{ color: BRAND_UP }}>Buy</span>
          <span style={{ color: "#a8a2bd" }}>•</span>
          <span style={{ color: BRAND_DOWN }}>Sell</span>
          <span style={{ color: "#a8a2bd" }}>•</span>
          <span style={{ color: BRAND_VIOLET }}>Offer</span>
          <span style={{ color: "#a8a2bd" }}>• only on Aggro</span>
        </div>
        <div style={{ marginTop: 8, fontSize: 32, color: "#a8a2bd" }}>{SITE_BLURB}</div>
      </div>
    ),
    size,
  );
}
