// Tahap sinkron RunsNet, urut sesuai runRunsnetSyncOnce. Service melaporkan tiap tahap lewat onStep; route
// POST /api/billing/runsnet/sync meneruskannya sebagai baris NDJSON ke tombol "Sinkronkan".
export const runsnetSyncSteps = [
  { id: "login", label: "Login RunsNet" },
  { id: "customers", label: "Ambil data pelanggan" },
  { id: "invoices", label: "Ambil invoice" },
  { id: "payments", label: "Ambil pembayaran" },
  { id: "save", label: "Simpan ke database" },
  { id: "sessions", label: "Baca IP/MAC & nomor HP" },
] as const;

export type RunsnetSyncStepId = (typeof runsnetSyncSteps)[number]["id"];
export type RunsnetSyncStepStatus = "running" | "done" | "error";
export type RunsnetSyncStepEvent = { step: RunsnetSyncStepId; status: RunsnetSyncStepStatus; detail?: string };

/** Baris stream NDJSON dari route sinkron. */
export type RunsnetSyncStreamLine =
  | ({ type: "step" } & RunsnetSyncStepEvent)
  | { type: "done"; message: string }
  | { type: "error"; error: string };
