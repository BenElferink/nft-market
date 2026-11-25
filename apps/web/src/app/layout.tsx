import type { Metadata } from "next";
import { hasPersistedWallet } from "@/lib/wallet-persistence";
import { headers } from "next/headers";
import { Geist, Geist_Mono } from "next/font/google";
import { loadShellCatalog } from "@/lib/catalog-loaders";
import {
  SITE_DESCRIPTION,
  SITE_HEADLINE,
  SITE_NAME,
  THEME_STORAGE_KEY,
  themeBlockingScript,
} from "@aggro/types";
import { LiveClockProvider } from "@/lib/live-clock";
import { NavProgress } from "@/components/nav-progress";
import { Providers } from "@/components/providers";
import { Shell } from "@/components/shell";
import { siteOrigin, siteUrl } from "@/lib/site";
import { catalogForShell } from "@/lib/catalog-shell";
import { Analytics } from "@vercel/analytics/next";
import { SpeedInsights } from "@vercel/speed-insights/next";
import "./globals.css";

const geistSans = Geist({
  variable: "--font-geist-sans",
  subsets: ["latin"],
});

const geistMono = Geist_Mono({
  variable: "--font-geist-mono",
  subsets: ["latin"],
});

export async function generateMetadata(): Promise<Metadata> {
  const origin = await siteOrigin();
  return {
    metadataBase: new URL(origin),
    applicationName: SITE_NAME,
    title: {
      default: `${SITE_NAME} • ${SITE_HEADLINE}`,
      template: `%s • ${SITE_NAME}`,
    },
    description: SITE_DESCRIPTION,
    keywords: [
      SITE_NAME,
      "Cardano",
      "NFT",
      "marketplace",
      "Buy",
      "Sell",
      "Offer",
    ],
    authors: [{ name: SITE_NAME, url: origin }],
    creator: SITE_NAME,
    publisher: SITE_NAME,
    category: "marketplace",
    icons: { icon: "/brands/aggro.svg", apple: "/brands/aggro.svg" },
    openGraph: {
      type: "website",
      locale: "en_US",
      url: await siteUrl("/"),
      siteName: SITE_NAME,
      title: `${SITE_NAME} • ${SITE_HEADLINE}`,
      description: SITE_DESCRIPTION,
    },
    twitter: {
      card: "summary_large_image",
      title: `${SITE_NAME} • ${SITE_HEADLINE}`,
      description: SITE_DESCRIPTION,
    },
    robots: { index: true, follow: true },
    alternates: { canonical: "/" },
  };
}

function websiteJsonLd(origin: string): string {
  return JSON.stringify({
    "@context": "https://schema.org",
    "@type": "WebSite",
    name: SITE_NAME,
    url: origin,
    description: SITE_DESCRIPTION,
    slogan: SITE_HEADLINE,
  });
}

const requestTime = () => Date.now();

export default async function RootLayout({ children }: LayoutProps<"/">) {
  const requestHeaders = await headers();
  const nonce = requestHeaders.get("x-nonce") ?? undefined;
  const restoreWallet = hasPersistedWallet(requestHeaders.get("cookie") ?? "");
  // The global activity feed (about 430 KB) is read by the Activity drawer when
  // it opens; awaiting it here delayed and bloated every page.
  const catalog = await loadShellCatalog();
  const origin = await siteOrigin();
  const shell = catalogForShell(catalog);
  const renderedAt = requestTime();
  return (
    <html
      lang="en"
      suppressHydrationWarning
      className={`${geistSans.variable} ${geistMono.variable} h-full antialiased`}
    >
      <head>
        <script
          nonce={nonce}
          dangerouslySetInnerHTML={{
            __html: themeBlockingScript(THEME_STORAGE_KEY),
          }}
        />
        <script
          nonce={nonce}
          type="application/ld+json"
          dangerouslySetInnerHTML={{ __html: websiteJsonLd(origin) }}
        />
      </head>
      <body className="site-shell min-h-full flex flex-col bg-background text-foreground">
        <LiveClockProvider renderedAt={renderedAt}>
          <Providers nonce={nonce} restoreWallet={restoreWallet} collections={shell.collections}>
            <NavProgress />
            <div className="site-content">
              <Shell>{children}</Shell>

              {/* Vercel stuff (plugins) */}
              <Analytics />
              <SpeedInsights />
            </div>
          </Providers>
        </LiveClockProvider>
      </body>
    </html>
  );
}
