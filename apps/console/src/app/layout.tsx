import type { ReactNode } from "react";
import type { Metadata } from "next";
import { ConsoleApp } from "@/components/console-app";
import "./globals.css";

export const metadata: Metadata = {
  title: "Aggro console",
  description: "Read-only owner console for cluster and indexer status.",
  robots: { index: false, follow: false },
  referrer: "same-origin",
  icons: { icon: "/favicon.svg" },
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body>
        <ConsoleApp />
        {children}
        <noscript>
          <p>The owner console needs JavaScript to sign in and load data.</p>
        </noscript>
      </body>
    </html>
  );
}
