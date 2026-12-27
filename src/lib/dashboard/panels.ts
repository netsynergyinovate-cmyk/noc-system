"use client";

// Panel dashboard rev1325 data nyata: agregat Go GET /api/v1/dashboard/panels
// (tiket realtime, cache backend 5 detik) + RunsNet overview/delinquent
// untuk card Tagihan & Pelanggan Menunggak. Polling panel 5 detik dan
// RunsNet 60 detik, bukan per detik; yang per detik tetap trafik WebSocket.

import { useEffect, useState } from "react";
import { backendGet, BackendError } from "./backend-api";

export interface PanelBucket {
  at: number;
  masuk: number;
  dibalas: number;
  terkirim: number;
  alert: number;
}

export interface DashboardPanels {
  generatedAt: number;
  timezone: string;
  botPelanggan: {
    masukHariIni: number;
    dibalasHariIni: number;
    dibalasAdminHariIni: number;
    menungguBalasan: number;
    chatAktif15Menit: number;
    rataResponsDetik: number | null;
    balasanTerakhirAt: number | null;
    gangguanHariIni: number | null;
    buckets24Jam: PanelBucket[];
    buckets24Menit?: PanelBucket[];
  };
  botOperator: {
    perintahMasukHariIni: number | null;
    sudahDijawabHariIni: number | null;
    rataResponsDetik: number | null;
    alertDiteruskanHariIni: number;
    alertGagalHariIni: number;
    alertAntre: number;
    operatorAktif: number;
    alertTerakhirAt: number | null;
    sumberTerhubung: boolean;
    buckets12Jam: PanelBucket[];
  };
  whatsapp: {
    outboxTerkirimHariIni: number;
    outboxAntre: number;
    outboxGagalHariIni: number;
    tagihanTerkirimHariIni: number;
    buktiLunasHariIni: number;
    alertOperatorHariIni: number;
    alertOperatorGagalHariIni: number;
    alertOperatorAntre: number;
    kirimTerakhirAt: number | null;
    rataKirimDetik: number | null;
    dibacaHariIni: number | null;
    gatewayTerhubung: boolean;
    gatewayTerakhirAt: number | null;
    gatewayRttMs: number | null;
  };
  telegram: {
    terkirimHariIni: number | null;
    antre: number | null;
    gagalHariIni: number | null;
    alertTerkirimHariIni: number | null;
    paymentTertahan: number | null;
    operatorMenerima: number | null;
    sudahDibacaHariIni: number | null;
    alertTerakhirAt: number | null;
    rataKirimDetik: number | null;
    terhubung: boolean;
    sumberTerakhirAt: number | null;
  } | null;
  sectionErrors?: Record<string, string>;
  aktivitas: {
    buckets12Jam: PanelBucket[];
    alertHariIni: number;
    alertAktif: number;
    alertKritisHariIni: number;
    tagihanHariIni: number;
    infoHariIni: number;
    gagalHariIni: number;
    antreSekarang: number;
    terkirimHariIni: number;
    terbaru: { jenis: string; label: string; status: string; at: number }[];
  };
  pingPlatform: {
    id: string;
    name: string;
    latencyMs: number | null;
    status: string;
    gangguan: boolean;
  }[];
  pingLabel: string;
  telegramTerhubung: boolean;
}

export interface RunsnetTagihan {
  unpaidCount: number;
  paidCount: number;
  unpaidAmount: number;
}

export interface MenunggakItem {
  custName: string;
  status: string;
  unpaidCount: number;
  totalDebt: number;
  oldestDueDate: string | null;
}

const PANELS_POLL_MS = 5_000;
const RUNSNET_POLL_MS = 60_000;

export interface DashboardPanelsState {
  data: DashboardPanels | null;
  // Alasan jujur bila data belum masuk (loading / backend gagal), supaya
  // card BOT/Ping tampil "— beralasan", bukan kosong tanpa keterangan.
  error: string | null;
  loading: boolean;
}

export function useDashboardPanels(): DashboardPanelsState {
  const [state, setState] = useState<DashboardPanelsState>({
    data: null,
    error: null,
    loading: true,
  });
  useEffect(() => {
    let alive = true;
    const load = async () => {
      try {
        const data = await backendGet<DashboardPanels>(
          "/api/v1/dashboard/panels",
        );
        if (alive) setState({ data, error: null, loading: false });
      } catch (err) {
        // Data terakhir tetap tampil bila ada; alasan kegagalan dicatat
        // untuk ditampilkan, trafik WebSocket tidak ikut terganggu.
        if (alive)
          setState((prev) => ({
            data: prev.data,
            loading: false,
            error:
              err instanceof BackendError
                ? `backend panels HTTP ${err.status}`
                : "backend panels belum terjangkau",
          }));
      }
    };
    void load();
    const timer = setInterval(load, PANELS_POLL_MS);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);
  return state;
}

async function readData<T>(res: Response | null): Promise<T | null> {
  if (!res || !res.ok) return null;
  const body: { data?: T | null } | null = await res.json().catch(() => null);
  return body?.data ?? null;
}

export function useRunsnetTagihan(): {
  tagihan: RunsnetTagihan | null;
  menunggak: MenunggakItem[] | null;
  error: string | null;
  loading: boolean;
} {
  const [tagihan, setTagihan] = useState<RunsnetTagihan | null>(null);
  const [menunggak, setMenunggak] = useState<MenunggakItem[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    let alive = true;
    const load = async () => {
      try {
        const [ov, del] = await Promise.allSettled([
          fetch("/api/billing/runsnet?tab=overview", {
            signal: AbortSignal.timeout(10_000),
          }),
          fetch("/api/billing/runsnet?tab=delinquent", {
            signal: AbortSignal.timeout(10_000),
          }),
        ]).then((r) =>
          r.map((x) => (x.status === "fulfilled" ? x.value : null)),
        );
        const overview = await readData<{
          invoices: RunsnetTagihan;
        }>(ov);
        const items = await readData<MenunggakItem[]>(del);
        if (!alive) return;
        if (overview?.invoices) setTagihan(overview.invoices);
        if (items) setMenunggak(items);
        setError(
          overview?.invoices && items
            ? null
            : "RunsNet belum terbaca (overview/delinquent kosong)",
        );
        setLoading(false);
      } catch {
        // Card Tagihan/Menunggak tetap — beralasan sampai RunsNet terbaca.
        if (alive) {
          setError("RunsNet belum terjangkau");
          setLoading(false);
        }
      }
    };
    void load();
    const timer = setInterval(load, RUNSNET_POLL_MS);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);
  return { tagihan, menunggak, error, loading };
}
