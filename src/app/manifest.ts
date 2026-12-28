import type { MetadataRoute } from "next";

// Manifest PWA memakai logo resmi NOC SYSTEM varian compact (ACC
// 28 Desember 2026) agar ikon layar utama sama dengan favicon/sidebar.
export default function manifest(): MetadataRoute.Manifest {
  return {
    name: "NOC SYSTEM",
    short_name: "NOC SYSTEM",
    description: "Network Operations Center untuk jaringan FTTH/ISP",
    start_url: "/app",
    display: "standalone",
    background_color: "#12181b",
    theme_color: "#12181b",
    icons: [
      {
        src: "/icons/icon-192.png",
        sizes: "192x192",
        type: "image/png",
        purpose: "any",
      },
      {
        src: "/icons/icon-512.png",
        sizes: "512x512",
        type: "image/png",
        purpose: "any",
      },
    ],
  };
}
