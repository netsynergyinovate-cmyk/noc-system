import type { Metadata } from "next";
import { NocDenseDashboard } from "@/components/dashboard/noc-dense-dashboard";
import { DashboardMetricBoard } from "@/components/dashboard/dashboard-metric-board";
import { MapFocusFromUrl } from "@/components/dashboard/map-focus-from-url";
import { AnomalyBadge } from "@/components/dashboard/anomaly-badge";
import { LiveStatus } from "@/components/dashboard/live-status";
import { NotificationBell } from "@/components/dashboard/notification-bell";
import { WeatherHeader } from "@/components/dashboard/weather-header";
import { readFocusId } from "@/lib/dashboard/map-focus";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Dashboard NOC" };

export default async function DashboardPage({
  searchParams,
}: {
  searchParams: Promise<{ focus?: string | string[] }>;
}) {
  await requireSession();
  const focusId = readFocusId((await searchParams).focus);

  return (
    <div className="dashboard-scroll flex w-full min-w-0 flex-col gap-1.5">
      {focusId && <MapFocusFromUrl customerId={focusId} />}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-x-2 gap-y-1">
        <h1 className="sr-only">Dashboard NOC</h1>
        <DashboardVector />
        <div className="flex flex-wrap items-center gap-1">
          {/* Cuaca Tunggal Jaya varian B (BMKG + radar real, backend Go). */}
          <WeatherHeader />
          <AnomalyBadge />
          <LiveStatus />
          {/* Aplikasi terputus / router tidak terbaca: lonceng, bukan banner besar. */}
          <NotificationBell />
        </div>
      </div>
      <NocDenseDashboard />
      <div className="sr-only" aria-hidden="true">
        <DashboardMetricBoard />
      </div>
    </div>
  );
}

// Header vektor DASHBOARD grid-tile (ACC pengguna 26 Des 2026), tanpa teks kecil.
function DashboardVector() {
  return (
    <svg data-testid="dashboard-vector" role="img" aria-label="DASHBOARD NOC" viewBox="28 30 1052 280" className="h-11 w-auto shrink-0 overflow-visible sm:h-[52px]">
      <rect x="56" y="58" width="100" height="100" rx="24" fill="#22c55e" />
      <path d="M72 122 L90 122 L100 92 L114 134 L124 108 L140 108" fill="none" stroke="#0b1512" strokeWidth="10" strokeLinecap="round" strokeLinejoin="round" />
      <rect x="168" y="58" width="100" height="100" rx="24" fill="#1b2530" stroke="#3a4756" strokeWidth="5" />
      <circle cx="218" cy="108" r="27" fill="none" stroke="#f59e0b" strokeWidth="9" />
      <circle cx="218" cy="108" r="8" fill="#f59e0b" />
      <rect x="56" y="170" width="100" height="100" rx="24" fill="#1b2530" stroke="#3a4756" strokeWidth="5" />
      <rect x="76" y="220" width="15" height="32" rx="5" fill="#22c55e" />
      <rect x="99" y="202" width="15" height="50" rx="5" fill="#f5f8fa" />
      <rect x="122" y="186" width="15" height="66" rx="5" fill="#f59e0b" />
      <rect x="168" y="170" width="100" height="100" rx="24" fill="#f59e0b" />
      <circle cx="196" cy="198" r="11" fill="#111720" />
      <circle cx="240" cy="242" r="11" fill="#111720" />
      <circle cx="242" cy="196" r="8" fill="#111720" />
      <path d="M196 198 L240 242 M196 198 L242 196" stroke="#111720" strokeWidth="8" strokeLinecap="round" />
      <text x="312" y="172" fontFamily="Noto Sans, sans-serif" fontSize="112" fontWeight="900" fill="#f5f8fa" letterSpacing="3" textLength="688" lengthAdjust="spacingAndGlyphs">DASHBOARD</text>
      <text x="318" y="262" fontFamily="Noto Sans, sans-serif" fontSize="64" fontWeight="900" fill="#22c55e" letterSpacing="26" textLength="196" lengthAdjust="spacingAndGlyphs">NOC</text>
      <rect x="640" y="232" width="350" height="13" rx="6" fill="#26313d" />
      <rect x="640" y="232" width="230" height="13" rx="6" fill="#f59e0b" />
      <circle cx="1028" cy="238" r="11" fill="#22c55e" />
    </svg>
  );
}
