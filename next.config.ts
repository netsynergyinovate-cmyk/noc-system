import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  turbopack: { root: process.cwd() },
  poweredByHeader: false,
  // Emits .next/standalone with a minimal server and only the traced runtime
  // files. The Dockerfile ships that folder; npm start keeps working as before.
  output: "standalone",
  serverExternalPackages: ["pg", "ssh2"],
  // Font & logo invoice PNG dibaca lewat fs saat render: pastikan ikut ke standalone.
  outputFileTracingIncludes: {
    "/api/bot/invoices/[code]/image": ["./src/lib/bot/fonts/*.ttf", "./src/lib/bot/assets/logo.png"],
  },
};

export default nextConfig;
