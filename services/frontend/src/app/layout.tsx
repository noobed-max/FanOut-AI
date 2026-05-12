import type { Metadata } from "next";
import { Inter } from "next/font/google";
import "./globals.css";

const inter = Inter({ subsets: ["latin"] });

export const metadata: Metadata = {
  title: "QuillStack — AI-Powered Blog Platform",
  description:
    "Write, publish and discover technical content powered by AI. QuillStack uses semantic search and AI assistance to help you create better documentation.",
  keywords: ["blog", "technical writing", "AI assistant", "documentation"],
  openGraph: {
    title: "QuillStack",
    description: "AI-Powered Blog Platform",
    type: "website",
  },
};

export default function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <html lang="en">
      <body className={`${inter.className} bg-gray-50 text-gray-900 antialiased`}>
        {children}
      </body>
    </html>
  );
}
