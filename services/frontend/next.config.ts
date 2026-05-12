import type { NextConfig } from "next";

const config: NextConfig = {
  output: "standalone", // optimized Docker image — only runtime files included

  images: {
    remotePatterns: [
      // Garage S3 — media uploads
      { protocol: "http", hostname: "10.128.0.14", port: "3900" },
      // API domain for images served through Kong
      { protocol: "https", hostname: "api.yourdomain.com" },
    ],
  },

  async rewrites() {
    return [
      // Server-side API calls route directly to Kong (no external hop)
      {
        source: "/api/internal/:path*",
        destination: `http://kong-kong-proxy.kong.svc.cluster.local:8000/:path*`,
      },
    ];
  },
};

export default config;
