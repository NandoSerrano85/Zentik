import type { Metadata, Viewport } from "next";
import type { ReactNode } from "react";

import "@fontsource/fira-sans/400.css";
import "@fontsource/fira-sans/500.css";
import "@fontsource/fira-sans/600.css";
import "@fontsource/fira-code/400.css";
import "./globals.css";

export const metadata: Metadata = {
  title: "Zentik",
  description: "An issue tracker where a software team and its AI agents share one queue.",
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  themeColor: "#e8ebe2",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
