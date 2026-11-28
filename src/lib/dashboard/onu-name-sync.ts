// Sinkron nama ONU di OLT dengan pelanggan di aplikasi. Murni: tanpa DB.
// Nama aplikasi yang menang; formatnya mengikuti konvensi OLT "KODE-NAMA"
// ("1115-WIDODO"), KODE = 4 digit terakhir nomor PPPoE. Kode itu dipakai
// onu-matcher (code_suffix) untuk memetakan ONU baru, jadi jangan dibuang.
import {
  codeContradictsPppoe,
  matchOnuToCustomer,
  onuNameCode,
} from "./onu-matcher";

export const ONU_NAME_MAX = 32;

/** Cermin SanitizeDescription (backend/internal/olt/hsgq_desc.go); harus sama persis. */
export function sanitizeOnuName(raw: string): string {
  const s = raw
    .trim()
    .replace(/[^a-zA-Z0-9_\-. ]/g, "")
    .split(/\s+/)
    .filter(Boolean)
    .join(" ");
  return s.slice(0, ONU_NAME_MAX).trim();
}

const pppoeLocal = (u: string) => u.trim().toLowerCase().split("@")[0];

/** Nama yang seharusnya ada di OLT, atau null bila pelanggan belum punya nama asli. */
export function targetOnuName(
  customerName: string,
  pppoeUsername: string,
): string | null {
  const name = customerName.trim();
  const local = pppoeLocal(pppoeUsername);
  const lower = name.toLowerCase();
  // Pelanggan hasil impor router bernama sama dengan username PPPoE: bukan nama orang.
  if (!name || lower === pppoeUsername.trim().toLowerCase() || lower === local)
    return null;
  const code = /^\d{8,}$/.test(local) ? local.slice(-4) : null;
  const clean = sanitizeOnuName(code ? `${code}-${name}` : name);
  const rest = code ? clean.slice(code.length + 1) : clean;
  return /[a-z]/i.test(rest) ? clean : null;
}

export type OnuNameRow = {
  onuId: string;
  pon: number;
  onu: number;
  currentName: string | null;
  serialNumber: string | null;
  status: string;
  customerId: string;
  customerName: string;
  pppoeUsername: string;
};

// Dasar ONU ini milik pelanggan tersebut. "stored" = pemetaan tersimpan di
// database (dipetakan petugas atau lewat MAC sesi PPPoE), tanpa bukti di nama/SN.
export type OnuNameBasis =
  | "exact_sn"
  | "exact_pppoe"
  | "exact_name"
  | "name_pppoe"
  | "code_suffix"
  | "stored";

export const basisLabel: Record<OnuNameBasis, string> = {
  exact_sn: "SN/MAC sama",
  exact_pppoe: "Nama ONU = username PPPoE",
  exact_name: "Nama sama",
  name_pppoe: "Nama ONU memuat nomor PPPoE",
  code_suffix: "Kode ONU = ekor nomor PPPoE",
  stored: "Pemetaan tersimpan (petugas / MAC sesi PPPoE)",
};

export type OnuNamePlanItem = OnuNameRow & {
  target: string | null;
  basis: OnuNameBasis;
  state: "sesuai" | "beda" | "lewati";
  reason: string | null;
};

export function planOnuName(
  row: OnuNameRow,
  /** Status billing pemilik kode di nama OLT; "Terminate" = label basi, boleh ditimpa. */
  labelOwnerBilling: string | null = null,
): OnuNamePlanItem {
  const m = matchOnuToCustomer(
    { serialNumber: row.serialNumber, description: row.currentName },
    [
      {
        id: row.customerId,
        name: row.customerName,
        pppoeUsername: row.pppoeUsername,
      },
    ],
  );
  const basis: OnuNameBasis =
    m.status === "ambiguous" || m.status === "unmatched" ? "stored" : m.status;
  const target = targetOnuName(row.customerName, row.pppoeUsername);
  const base = { ...row, target, basis };
  if (target === null)
    return {
      ...base,
      state: "lewati",
      reason: "Nama pelanggan belum diisi (masih username PPPoE).",
    };
  if ((row.currentName ?? "") === target)
    return { ...base, state: "sesuai", reason: null };
  // Bukti bertentangan: kode di nama OLT milik nomor PPPoE lain. Pemetaan mungkin
  // salah; menimpa nama akan menghapus bukti itu.
  if (
    codeContradictsPppoe(row.currentName, row.pppoeUsername) &&
    labelOwnerBilling?.trim().toLowerCase() !== "terminate"
  )
    return {
      ...base,
      state: "lewati",
      reason: `Kode ${onuNameCode(row.currentName)} di nama OLT bukan ekor nomor PPPoE pelanggan; periksa pemetaan dulu.`,
    };
  return { ...base, state: "beda", reason: null };
}

export type OnuNameSyncSummary = {
  total: number;
  mismatched: number;
  attempted: number;
  updated: number;
  failed: number;
  skipped: number;
  saved: boolean;
};
