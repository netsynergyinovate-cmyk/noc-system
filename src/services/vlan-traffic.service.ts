import "server-only";
import { asc, eq, sql } from "drizzle-orm";
import { db } from "@/db";
import {
  olts as oltsTable,
  oltPonPorts,
  routers as routersTable,
  vlanTrafficSamples,
} from "@/db/schema";
import { env } from "@/lib/env";
import { decryptAES256GCM } from "@/lib/encryption";
import {
  MikrotikRestClient,
  type MikrotikInterface,
} from "@/lib/mikrotik/client";
import type { TrafficRangeId } from "@/lib/dashboard/ranges";

export type VlanTrafficRange = TrafficRangeId;

export interface GetVlanTrafficOptions {
  range?: VlanTrafficRange;
  nowSec?: number;
}

export interface VlanPonTrafficPoint {
  timestamp: number;
  timeLabel: string;
  downloadMbps: number;
  uploadMbps: number;
}

export interface VlanPonTrafficItem {
  ponIndex: number;
  ponName: string;
  vlanName: string;
  vlanId: number;
  oltName: string;
  running: boolean;
  disabled: boolean;
  onuCount: number;
  rxPowerDbm: number | null;
  // null = laju belum terhitung dari counter router (tampil — +
  // rateReason), bukan 0/estimasi. 27 Des 2026.
  currentDownloadMbps: number | null;
  currentUploadMbps: number | null;
  peakDownloadMbps: number | null;
  peakUploadMbps: number | null;
  avgDownloadMbps: number | null;
  avgUploadMbps: number | null;
  rateReason?: string;
  rxTotalBytes: number;
  txTotalBytes: number;
  // Arsip rollup Go 1 menit (rentang histori); live/legacy = null.
  coveragePct?: number | null;
  gapTerpanjangMenit?: number | null;
  volumeBytes?: number | null;
  series: VlanPonTrafficPoint[];
}

export interface VlanPonTrafficSummary {
  polledAt: string;
  mode: "live" | "demo";
  range: VlanTrafficRange;
  totalActivePon: number;
  totalOnuOnline: number;
  totalDownloadMbps: number | null;
  totalUploadMbps: number | null;
  items: VlanPonTrafficItem[];
}

interface VlanPrevReading {
  rxByte: number;
  txByte: number;
  timestamp: number;
}

// Konfigurasi spesifikasi rentang waktu (sama dengan dashboard utama)
export const VLAN_RANGE_SPECS: Record<
  VlanTrafficRange,
  { seconds: number; stepSeconds: number }
> = {
  live: { seconds: 300, stepSeconds: 1 },
  "1h": { seconds: 3600, stepSeconds: 60 },
  "6h": { seconds: 6 * 3600, stepSeconds: 300 },
  "12h": { seconds: 12 * 3600, stepSeconds: 300 },
  "24h": { seconds: 24 * 3600, stepSeconds: 300 },
  "3d": { seconds: 3 * 24 * 3600, stepSeconds: 900 },
  "7d": { seconds: 7 * 24 * 3600, stepSeconds: 1800 },
};

// Cache pembacaan byte sebelumnya per VLAN untuk menghitung delta bandwidth secara presisi
const vlanPrevCache = new Map<string, VlanPrevReading>();

// Buffer histori titik grafik per VLAN (menyimpan 60 titik streaming per detik untuk live mode)
const vlanHistoryBuffer = new Map<string, VlanPonTrafficPoint[]>();

const MAX_LIVE_POINTS = 60;

function formatTimeLabel(
  timestampSec: number,
  range: VlanTrafficRange,
): string {
  const d = new Date((timestampSec + 7 * 3600) * 1000); // Waktu Indonesia Barat (UTC+7)
  const p = (n: number) => String(n).padStart(2, "0");
  const hh = p(d.getUTCHours());
  const mm = p(d.getUTCMinutes());
  const ss = p(d.getUTCSeconds());

  if (range === "live") {
    return `${hh}.${mm}.${ss}`;
  }
  if (range === "7d") {
    const day = p(d.getUTCDate());
    const mon = p(d.getUTCMonth() + 1);
    return `${day}/${mon} ${hh}.${mm}`;
  }
  return `${hh}.${mm}`;
}

/**
 * Menyimpan sampel telemetri live ke database PostgreSQL vlan_traffic_samples
 */
async function persistLiveVlanSamples(
  samples: Array<{
    vlanName: string;
    vlanId: number;
    ponIndex: number;
    sampledAt: Date;
    downloadMbps: number;
    uploadMbps: number;
    rxBytes: number;
    txBytes: number;
  }>,
): Promise<void> {
  if (samples.length === 0) return;
  try {
    await db.insert(vlanTrafficSamples).values(samples).onConflictDoNothing();
  } catch (err) {
    console.error("Gagal menyimpan sampel live vlan_traffic_samples:", err);
  }
}

/**
 * Membaca histori grafik trafik VLAN per PON dari PostgreSQL dengan agregasi waktu (time bucketing)
 */
async function queryHistoricalVlanSeries(
  range: VlanTrafficRange,
  nowSec: number,
): Promise<Map<string, VlanPonTrafficPoint[]>> {
  const spec = VLAN_RANGE_SPECS[range];
  const fromSec = nowSec - spec.seconds;
  const toSec = nowSec;
  const fromTs = new Date(fromSec * 1000).toISOString();
  const toTs = new Date(toSec * 1000).toISOString();
  const step = spec.stepSeconds;

  const map = new Map<string, VlanPonTrafficPoint[]>();

  try {
    const result = await db.execute(sql`
      SELECT
        vlan_name,
        (floor(extract(epoch FROM sampled_at))::bigint / ${step}::bigint) * ${step}::bigint AS bucket,
        round(avg(download_mbps)::numeric, 1) AS avg_dl,
        round(avg(upload_mbps)::numeric, 1) AS avg_ul
      FROM vlan_traffic_samples
      WHERE sampled_at >= ${fromTs}::timestamptz
        AND sampled_at <= ${toTs}::timestamptz
        AND download_mbps <= 600
        AND upload_mbps <= 150
      GROUP BY vlan_name, bucket
      ORDER BY bucket ASC
    `);

    const rows = (result as { rows?: unknown[] }).rows ?? [];

    for (const row of rows as Array<Record<string, unknown>>) {
      const vlan = String(row.vlan_name);
      const bucket = Number(row.bucket);
      const dl = Number(row.avg_dl);
      const ul = Number(row.avg_ul);
      if (!map.has(vlan)) {
        map.set(vlan, []);
      }
      map.get(vlan)!.push({
        timestamp: bucket,
        timeLabel: formatTimeLabel(bucket, range),
        downloadMbps: isNaN(dl) ? 0 : dl,
        uploadMbps: isNaN(ul) ? 0 : ul,
      });
    }
  } catch (err) {
    console.error("Gagal melakukan query arsip vlan_traffic_samples:", err);
  }

  return map;
}

/**
 * Membaca rekaman riil live terakhir dari PostgreSQL saat buffer memori kosong (misal setelah refresh browser)
 * agar grafik langsung melanjutkan rekaman database yang kontinu tanpa membuat data tiruan.
 */
async function queryRecentLiveVlanSamples(
  vlanName: string,
  count = 60,
): Promise<{
  points: VlanPonTrafficPoint[];
  lastSample: { rxBytes: number; txBytes: number; timestampMs: number } | null;
}> {
  try {
    const res = await db.execute(sql`
      SELECT
        floor(extract(epoch FROM sampled_at))::bigint AS ts,
        download_mbps,
        upload_mbps,
        rx_bytes,
        tx_bytes
      FROM vlan_traffic_samples
      WHERE vlan_name = ${vlanName}
        AND download_mbps <= 600
        AND upload_mbps <= 150
      ORDER BY sampled_at DESC
      LIMIT ${count}
    `);

    const rawRows = ((res as { rows?: unknown[] }).rows ?? []) as Array<{
      ts: number;
      download_mbps: number;
      upload_mbps: number;
      rx_bytes: number;
      tx_bytes: number;
    }>;

    if (rawRows.length === 0) {
      return { points: [], lastSample: null };
    }

    const last = rawRows[0];
    const lastSample = {
      rxBytes: Number(last.rx_bytes),
      txBytes: Number(last.tx_bytes),
      timestampMs: Number(last.ts) * 1000,
    };

    const sorted = [...rawRows].reverse();
    const points: VlanPonTrafficPoint[] = sorted.map((r) => ({
      timestamp: Number(r.ts),
      timeLabel: formatTimeLabel(Number(r.ts), "live"),
      downloadMbps: Number(r.download_mbps),
      uploadMbps: Number(r.upload_mbps),
    }));

    return { points, lastSample };
  } catch (err) {
    console.error(
      `Gagal membaca rekaman riil vlan ${vlanName} dari database:`,
      err,
    );
    return { points: [], lastSample: null };
  }
}

/**
 * Mengambil ringkasan telemetri dan grafik trafik VLAN per PON OLT dari MikroTik Core CIARA & PostgreSQL.
 */
export async function getVlanPonTraffic(
  options: GetVlanTrafficOptions = {},
): Promise<VlanPonTrafficSummary> {
  const range: VlanTrafficRange = options.range ?? "live";
  const nowMs = Date.now();
  const nowSec = options.nowSec ?? Math.floor(nowMs / 1000);

  // Mode demo tidak mengarang angka PON (27 Des 2026): kosong
  // berlabel demo, frontend menampilkan — + alasan.
  if (env.DASHBOARD_DATA === "demo") {
    return {
      polledAt: new Date(nowMs).toISOString(),
      mode: "demo",
      range,
      totalActivePon: 0,
      totalOnuOnline: 0,
      totalDownloadMbps: null,
      totalUploadMbps: null,
      items: [],
    };
  }

  // 1. Ambil data OLT aktif & PON Ports dari database PostgreSQL
  const [activeOlt] = await db
    .select({
      id: oltsTable.id,
      name: oltsTable.name,
      status: oltsTable.status,
    })
    .from(oltsTable)
    .where(eq(oltsTable.status, "aktif"))
    .limit(1);

  const ponPortRows = activeOlt
    ? await db
        .select({
          ponIndex: oltPonPorts.ponIndex,
          rxPower: oltPonPorts.rxPower,
          onuOnlineCount: oltPonPorts.onuOnlineCount,
        })
        .from(oltPonPorts)
        .where(eq(oltPonPorts.oltId, activeOlt.id))
        .orderBy(asc(oltPonPorts.ponIndex))
    : [];

  const ponMap = new Map<
    number,
    { rxPower: number | null; onuCount: number }
  >();
  for (const p of ponPortRows) {
    ponMap.set(p.ponIndex, {
      rxPower: p.rxPower !== null ? Number(p.rxPower) : null,
      onuCount: p.onuOnlineCount ?? 0,
    });
  }

  // 2. Ambil data Router aktif (Core CIARA) untuk membaca /rest/interface
  const [activeRouter] = await db
    .select({
      id: routersTable.id,
      name: routersTable.name,
      host: routersTable.host,
      username: routersTable.username,
      passwordEnc: routersTable.passwordEnc,
      status: routersTable.status,
    })
    .from(routersTable)
    .where(eq(routersTable.status, "aktif"))
    .limit(1);

  let rawInterfaces: MikrotikInterface[] = [];
  if (activeRouter) {
    try {
      const client = new MikrotikRestClient({
        host: activeRouter.host,
        username: activeRouter.username,
        password: decryptAES256GCM(activeRouter.passwordEnc),
        routerId: activeRouter.id,
        mode: "real",
      });
      rawInterfaces = await client.getInterfaces();
    } catch {
      // Pembacaan router gagal sementara
    }
  }

  // Petakan interface VLAN MikroTik berdasarkan nama (vlan1101..vlan1106)
  const vlanInterfaceMap = new Map<string, MikrotikInterface>();
  for (const iface of rawInterfaces) {
    if (iface.type === "vlan" || iface.name.startsWith("vlan110")) {
      vlanInterfaceMap.set(iface.name.toLowerCase(), iface);
    }
  }

  // Ambil histori arsip dari database jika rentang non-live dipilih
  const historicalSeriesMap =
    range !== "live" ? await queryHistoricalVlanSeries(range, nowSec) : null;

  // Bangun data untuk 6 port PON (PON 1 sampai PON 6)
  const items: VlanPonTrafficItem[] = [];
  const samplesToPersist: Array<{
    vlanName: string;
    vlanId: number;
    ponIndex: number;
    sampledAt: Date;
    downloadMbps: number;
    uploadMbps: number;
    rxBytes: number;
    txBytes: number;
  }> = [];

  let totalDl: number | null = null;
  let totalUl: number | null = null;
  let totalOnu = 0;
  let activePonCount = 0;

  for (let pon = 1; pon <= 6; pon++) {
    const vlanName = `vlan110${pon}`;
    const vlanId = 1100 + pon;
    // Nama nyata di router: vlan1101-PON1 (sufiks label PON).
    const iface =
      vlanInterfaceMap.get(vlanName) ??
      [...vlanInterfaceMap.entries()].find(([name]) =>
        name.startsWith(`${vlanName}-`),
      )?.[1];
    const ponData = ponMap.get(pon);

    const onuCount = ponData?.onuCount ?? 0;
    const rxPowerDbm = ponData?.rxPower ?? null;
    const isRunning = iface ? iface.running : false;
    const isDisabled = iface ? iface.disabled : false;

    if (isRunning) {
      activePonCount++;
    }
    totalOnu += onuCount;

    // Standar Batas Fisik: Port GPON memiliki kapasitas maksimum downstream 2.5 Gbps & upstream 1.25 Gbps.
    // Pada trunk uplink MikroTik Core CIARA (1 Gbps), batas operasional realistis per VLAN PON adalah maksimal 500-600 Mbps.
    const MAX_PHYSICAL_DL_MBPS = 600;
    const MAX_PHYSICAL_UL_MBPS = 150;

    const currRx = iface ? iface.rxByte : 0;
    const currTx = iface ? iface.txByte : 0;
    const cacheKey = `vlan:${vlanName}`;
    let prev = vlanPrevCache.get(cacheKey);

    // Ambil histori streaming dari buffer memori
    let liveHistory = (vlanHistoryBuffer.get(cacheKey) ?? []).filter(
      (pt) =>
        pt.downloadMbps <= MAX_PHYSICAL_DL_MBPS &&
        pt.uploadMbps <= MAX_PHYSICAL_UL_MBPS,
    );

    // JIKA BUFFER MEMORI KOSONG (setelah refresh browser atau restart worker):
    // Muat 60 titik rekaman riil terakhir langsung dari tabel PostgreSQL vlan_traffic_samples!
    if (liveHistory.length === 0) {
      const { points: dbLivePoints, lastSample } =
        await queryRecentLiveVlanSamples(vlanName, MAX_LIVE_POINTS);
      if (dbLivePoints.length > 0) {
        liveHistory = dbLivePoints;
      }
      if (!prev && lastSample) {
        prev = {
          rxByte: lastSample.rxBytes,
          txByte: lastSample.txBytes,
          timestamp: lastSample.timestampMs,
        };
        vlanPrevCache.set(cacheKey, prev);
      }
    }

    let dlMbps: number | null = null;
    let ulMbps: number | null = null;
    let rateReason = "";
    if (!iface) {
      rateReason = "interface VLAN tidak terbaca dari router";
    } else if (!prev || prev.txByte <= 0 || prev.rxByte <= 0) {
      rateReason = "menunggu sampel counter router berikutnya";
    } else {
      const deltaSec = (nowMs - prev.timestamp) / 1000;
      if (deltaSec < 0.4 || deltaSec > 30) {
        rateReason = "selang sampel counter tidak valid";
      } else if (currTx < prev.txByte || currRx < prev.rxByte) {
        rateReason = "counter router reset, menunggu sampel berikutnya";
      } else {
        const calcDl = ((currTx - prev.txByte) * 8) / (deltaSec * 1_000_000);
        const calcUl = ((currRx - prev.rxByte) * 8) / (deltaSec * 1_000_000);
        if (calcDl <= MAX_PHYSICAL_DL_MBPS && calcUl <= MAX_PHYSICAL_UL_MBPS) {
          dlMbps = Math.max(0, Math.round(calcDl * 10) / 10);
          ulMbps = Math.max(0, Math.round(calcUl * 10) / 10);
        } else {
          rateReason = "laju di luar batas wajar, sampel ditolak";
        }
      }
    }

    // Selalu perbarui cache dengan nilai pembacaan terakhir
    vlanPrevCache.set(cacheKey, {
      rxByte: currRx,
      txByte: currTx,
      timestamp: nowMs,
    });

    if (dlMbps !== null && ulMbps !== null) {
      totalDl = (totalDl ?? 0) + dlMbps;
      totalUl = (totalUl ?? 0) + ulMbps;
    }

    // Simpan pembacaan sekarang ke daftar persistensi database jika valid
    if (dlMbps !== null && ulMbps !== null) {
      samplesToPersist.push({
        vlanName,
        vlanId,
        ponIndex: pon,
        sampledAt: new Date(nowMs),
        downloadMbps: dlMbps,
        uploadMbps: ulMbps,
        rxBytes: currRx,
        txBytes: currTx,
      });
    }

    // 1. Perbarui buffer streaming real-time per detik (1 DTK)
    if (dlMbps !== null && ulMbps !== null && liveHistory.length === 0) {
      liveHistory.push({
        timestamp: nowSec,
        timeLabel: formatTimeLabel(nowSec, "live"),
        downloadMbps: dlMbps,
        uploadMbps: ulMbps,
      });
    } else {
      const lastPoint = liveHistory[liveHistory.length - 1];
      if (
        dlMbps !== null &&
        ulMbps !== null &&
        lastPoint &&
        nowSec > lastPoint.timestamp
      ) {
        liveHistory.push({
          timestamp: nowSec,
          timeLabel: formatTimeLabel(nowSec, "live"),
          downloadMbps: dlMbps,
          uploadMbps: ulMbps,
        });
        if (liveHistory.length > MAX_LIVE_POINTS) {
          liveHistory = liveHistory.slice(liveHistory.length - MAX_LIVE_POINTS);
        }
      }
    }
    vlanHistoryBuffer.set(cacheKey, liveHistory);

    // 2. Pilih deret titik grafik berdasarkan rentang yang diminta pengguna
    let series: VlanPonTrafficPoint[] = [];

    if (range === "live") {
      series = liveHistory;
    } else {
      // Arsip hanya vlan_traffic_samples nyata; kosong = kosong.
      series = historicalSeriesMap?.get(vlanName) ?? [];
    }

    const downloads = series.map((h) => h.downloadMbps);
    const uploads = series.map((h) => h.uploadMbps);
    const peakDl = downloads.length > 0 ? Math.max(...downloads) : dlMbps;
    const peakUl = uploads.length > 0 ? Math.max(...uploads) : ulMbps;
    const avgDl =
      downloads.length > 0
        ? Math.round(
            (downloads.reduce((a, b) => a + b, 0) / downloads.length) * 10,
          ) / 10
        : dlMbps;
    const avgUl =
      uploads.length > 0
        ? Math.round(
            (uploads.reduce((a, b) => a + b, 0) / uploads.length) * 10,
          ) / 10
        : ulMbps;

    items.push({
      ponIndex: pon,
      ponName: `PON ${pon}`,
      vlanName,
      vlanId,
      oltName: activeOlt?.name ?? "HSGQ OLT",
      running: isRunning,
      disabled: isDisabled,
      onuCount,
      rxPowerDbm,
      currentDownloadMbps: dlMbps,
      currentUploadMbps: ulMbps,
      peakDownloadMbps: peakDl,
      peakUploadMbps: peakUl,
      avgDownloadMbps: avgDl,
      avgUploadMbps: avgUl,
      rateReason,
      rxTotalBytes: currRx,
      txTotalBytes: currTx,
      series,
    });
  }

  // Simpan sampel live ke PostgreSQL secara persisten dan pastikan tersimpan sebelum respons selesai
  await persistLiveVlanSamples(samplesToPersist);

  return {
    polledAt: new Date(nowMs).toISOString(),
    mode: "live",
    range,
    totalActivePon: activePonCount,
    totalOnuOnline: totalOnu,
    totalDownloadMbps: totalDl === null ? null : Math.round(totalDl * 10) / 10,
    totalUploadMbps: totalUl === null ? null : Math.round(totalUl * 10) / 10,
    items,
  };
}

let backgroundCollectorTimer: NodeJS.Timeout | null = null;
let isCollectorRunning = false;

/**
 * Background collector daemon untuk memastikan telemetri trafik VLAN per detik
 * terus tersimpan ke database PostgreSQL secara kontinyu 24/7 meskipun browser ditutup.
 */
export function startVlanBackgroundCollector() {
  // Batch 14: GO_TRAFFIC_VLANS=1 = collector Go pemilik tick;
  // kedua pintu start (instrumentation + auto-start modul)
  // lewat fungsi ini, jadi gerbang di sini menutup keduanya.
  // Dibaca literal agar tidak ter-inline saat build.
  if (process.env.GO_TRAFFIC_VLANS === "1") return;
  if (backgroundCollectorTimer) return;
  // Polling tiap 2 detik di background untuk menjaga aliran data database selalu kontinu
  backgroundCollectorTimer = setInterval(async () => {
    if (isCollectorRunning) return;
    isCollectorRunning = true;
    try {
      await getVlanPonTraffic({ range: "live" });
    } catch {
      // Abaikan error pada polling background berkala
    } finally {
      isCollectorRunning = false;
    }
  }, 2000);
  backgroundCollectorTimer.unref();
}

// Inisialisasi background poller otomatis saat runtime Node.js dimuat
if (typeof window === "undefined" && process.env.NODE_ENV !== "test") {
  startVlanBackgroundCollector();
}
