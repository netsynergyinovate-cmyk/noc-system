"use client";

import { useEffect, useState } from "react";

// Splash opening logo NOC SYSTEM: tampil sekali saat pertama masuk
// aplikasi per sesi browser, lalu fade out ke aplikasi. Tidak muncul
// lagi saat pindah halaman (sessionStorage), bisa dilewati dengan klik,
// dan prefers-reduced-motion langsung melewatinya. Aset motion
// per-vektor dari crop ACC asli menyusul (motion-v2); splash ini
// memakai logo statis crop ACC persis, bukan rekonstruksi vektor.
export function LogoSplash() {
  const [phase, setPhase] = useState<"hidden" | "show" | "fade">("hidden");

  useEffect(() => {
    try {
      if (sessionStorage.getItem("noc-logo-splash")) return;
      if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
        sessionStorage.setItem("noc-logo-splash", "1");
        return;
      }
      sessionStorage.setItem("noc-logo-splash", "1");
    } catch {
      // sessionStorage tidak tersedia: tetap tampil sekali mount ini.
    }
    const show = window.setTimeout(() => setPhase("show"), 0);
    const fade = window.setTimeout(() => setPhase("fade"), 2400);
    const done = window.setTimeout(() => setPhase("hidden"), 2900);
    return () => {
      window.clearTimeout(show);
      window.clearTimeout(fade);
      window.clearTimeout(done);
    };
  }, []);

  if (phase === "hidden") return null;

  return (
    <button
      type="button"
      aria-label="Lewati pembuka NOC SYSTEM"
      onClick={() => setPhase("hidden")}
      className={`fixed inset-0 z-[100] flex cursor-pointer items-center justify-center bg-[#12181b] transition-opacity duration-500 ${
        phase === "fade" ? "pointer-events-none opacity-0" : "opacity-100"
      }`}
    >
      <span className="noc-splash-logo block">
        {/* eslint-disable-next-line @next/next/no-img-element -- SVG animasi lokal, optimizer Next tidak dipakai */}
        <img
          src="/brand/noc-system-splash.svg"
          alt="NOC SYSTEM"
          width={530}
          height={300}
          className="h-auto w-[min(78vw,520px)]"
        />
      </span>
      <style>{`
        @keyframes noc-splash-in {
          0% { opacity: 0; transform: scale(.92) translateY(10px); filter: drop-shadow(0 0 0 rgba(34,197,94,0)); }
          55% { opacity: 1; transform: scale(1.02) translateY(0); filter: drop-shadow(0 0 26px rgba(34,197,94,.45)); }
          100% { opacity: 1; transform: scale(1) translateY(0); filter: drop-shadow(0 0 14px rgba(255,107,74,.35)); }
        }
        .noc-splash-logo { animation: noc-splash-in .5s ease-out both; }
        @media (prefers-reduced-motion: reduce) {
          .noc-splash-logo { animation: none; }
        }
      `}</style>
    </button>
  );
}
