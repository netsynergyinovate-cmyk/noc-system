// ONU yang belum terpetakan: pelanggan baru, ONT pengganti, atau konflik. Murni: tanpa DB.
// Bukti utama = sesi PPPoE yang caller-id-nya satu blok MAC dengan ONU (onu-caller-id).
import { callerIdLookupAllowed } from "./onu-caller-id";
import { codeContradictsPppoe, onuNameCode } from "./onu-matcher";

export type OnuChangeKind =
  "pelanggan_baru" | "ont_diganti" | "konflik" | "tanpa_bukti";

export const onuChangeLabel: Record<OnuChangeKind, string> = {
  pelanggan_baru: "Pelanggan baru",
  ont_diganti: "ONT diganti",
  konflik: "Perlu dicek",
  tanpa_bukti: "Belum ada bukti",
};

export type OnuChangeCustomer = {
  id: string;
  name: string;
  pppoeUsername: string;
  /** ONU yang saat ini dipetakan ke pelanggan ini, bila ada. */
  currentOnu: { id: string; pon: number; onu: number; status: string } | null;
};

export type OnuChangeVerdict = {
  kind: OnuChangeKind;
  /** Boleh dipetakan tanpa operator: model sudah terukur aman untuk bukti MAC. */
  autoSafe: boolean;
  reason: string;
};

export function classifyOnuChange(
  onu: { id: string; description: string | null; model: string | null },
  sessionUser: string | null,
  customer: OnuChangeCustomer | null,
  /** Status billing pemilik kode di nama ONU ("1569-OJAN" -> pelanggan ...1569), bila diketahui. */
  labelOwnerBilling: string | null = null,
): OnuChangeVerdict {
  if (!sessionUser)
    return {
      kind: "tanpa_bukti",
      autoSafe: false,
      reason: "Tidak ada sesi PPPoE yang MAC-nya cocok dengan ONU ini.",
    };
  if (!customer)
    return {
      kind: "tanpa_bukti",
      autoSafe: false,
      reason: `Sesi ${sessionUser} belum ada di data pelanggan.`,
    };
  // Label di OLT milik nomor PPPoE lain: modem bekas dipakai ulang, atau label salah.
  // Pemilik label sudah Terminate di billing = modem bekas yang dipasang ulang: label basi.
  const contradicts = codeContradictsPppoe(
    onu.description,
    customer.pppoeUsername,
  );
  const reused =
    contradicts && labelOwnerBilling?.trim().toLowerCase() === "terminate";
  if (contradicts && !reused)
    return {
      kind: "konflik",
      autoSafe: false,
      reason: `Nama ONU berkode ${onuNameCode(onu.description)} (pelanggan lain), tetapi sesi PPPoE-nya milik ${customer.name}. Modem bekas dipakai ulang atau label salah.`,
    };
  const safe = callerIdLookupAllowed(onu.model);
  const modelNote =
    (reused
      ? ` Modem bekas pelanggan ${onuNameCode(onu.description)} (Terminate di billing).`
      : "") +
    (safe
      ? ""
      : ` Model ${onu.model ?? "?"} belum terukur aman untuk bukti MAC: konfirmasi dulu.`);
  const cur = customer.currentOnu;
  if (!cur)
    return {
      kind: "pelanggan_baru",
      autoSafe: safe,
      reason: `${customer.name} belum punya ONU; sesi PPPoE-nya lewat modem ini.${modelNote}`,
    };
  if (cur.id === onu.id)
    return {
      kind: "tanpa_bukti",
      autoSafe: false,
      reason: "Sudah terpetakan.",
    };
  if (cur.status !== "online")
    return {
      kind: "ont_diganti",
      autoSafe: safe,
      reason: `ONU lama ${cur.pon}/${cur.onu} ${cur.status}; sesi PPPoE ${customer.name} sekarang lewat modem ini.${modelNote}`,
    };
  return {
    kind: "konflik",
    autoSafe: false,
    reason: `${customer.name} sudah punya ONU online ${cur.pon}/${cur.onu}; dua modem untuk satu pelanggan.`,
  };
}

export type BillingInfo = {
  custId: string;
  name: string;
  status: string;
  connectivity: string | null;
};

export type OnuChangeRow = {
  onuId: string;
  pon: number;
  onu: number;
  currentName: string | null;
  model: string | null;
  mac: string | null;
  verdict: OnuChangeVerdict;
  customer: { id: string; name: string; pppoeUsername: string } | null;
  oldOnu: { id: string; pon: number; onu: number; status: string } | null;
  billing: BillingInfo | null;
  labelOwner: BillingInfo | null;
};

export type OnuChangeHistoryItem = {
  at: string;
  kind: "pelanggan_baru" | "ont_diganti";
  auto: boolean;
  onu: string | null;
  oldOnu: string | null;
  customerName: string | null;
  pppoeUsername: string | null;
};

export type OnuChangesData = {
  rows: OnuChangeRow[];
  recent: OnuChangeHistoryItem[];
  billingSyncedAt: string | null;
  sessionsRead: boolean;
};
