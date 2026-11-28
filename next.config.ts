import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  turbopack: { root: process.cwd() },
  poweredByHeader: false,
  // Emits .next/standalone with a minimal server and only the traced runtime
  // files. The Dockerfile ships that folder; npm start keeps working as before.
  output: "standalone",
  serverExternalPackages: ["pg", "ssh2"],
  // The image runs on Alpine (musl): the glibc and wasm builds of sharp are dead weight (~26 MB).
  outputFileTracingExcludes: {
    "/*": [
      "node_modules/@img/sharp-libvips-linux-x64/**",
      "node_modules/@img/sharp-linux-x64/**",
      "node_modules/@img/sharp-wasm32/**",
    ],
  },
};

export default nextConfig;
