// Kandidat ONU basi: binding yang masih tercatat di OLT padahal modemnya sudah
// diganti atau lama mati. Murni (tanpa DB), supaya aturannya bisa diuji.
// Aturan, hanya untuk ONU yang TIDAK online dan punya MAC (MAC dicek ulang di
// OLT sebelum dihapus):
//   replaced: kode di nama ONU (onuNameCode, 4 digit ekor PPPoE) sama dengan
//     ONU lain di OLT yang sama yang sedang online. "confirmed" bila ONU online
//     itu terpetakan ke pelanggan yang nomor PPPoE-nya berekor kode tersebut.
//   inactive: offline_since (diisi poller) sudah >= offlineDays hari.
// Ini hanya daftar saran: penghapusan tetap per ONU atas persetujuan operator.

import { onuNameCode } from "./onu-matcher";

export const DEFAULT_STALE_OFFLINE_DAYS = 30;

export type StaleOnuInput = {
  id: string;
  oltId: string;
  ponIndex: number;
  onuIndex: number;
  description: string | null;
  serialNumber: string | null;
  status: string;
  offlineSince: Date | string | null;
  customerPppoe: string | null;
};

export type StaleReason =
  | {
      kind: "replaced";
      code: string;
      byPon: number;
      byOnu: number;
      byDescription: string | null;
      byCustomerPppoe: string | null;
      confirmed: boolean;
    }
  | { kind: "inactive"; days: number };

export type StaleOnu = {
  id: string;
  oltId: string;
  pon: number;
  onu: number;
  mac: string;
  description: string | null;
  offlineSince: string | null;
  customerPppoe: string | null;
  reasons: StaleReason[];
};

const DAY_MS = 86_400_000;
const pppoeEndsWith = (pppoe: string | null, code: string) =>
  !!pppoe &&
  /^\d+$/.test(pppoe.split("@")[0]) &&
  pppoe.split("@")[0].endsWith(code);

export function findStaleOnus(
  onus: StaleOnuInput[],
  opts: { now: Date; offlineDays: number },
): StaleOnu[] {
  const online = onus.filter((o) => o.status === "online");
  const out: StaleOnu[] = [];
  for (const o of onus) {
    if (o.status === "online" || !o.serialNumber) continue;
    const reasons: StaleReason[] = [];
    const code = onuNameCode(o.description);
    if (code) {
      const twins = online.filter(
        (y) => y.oltId === o.oltId && onuNameCode(y.description) === code,
      );
      // Pengganti terpetakan ke pelanggan pemilik kode didahulukan.
      twins.sort(
        (a, b) =>
          Number(pppoeEndsWith(b.customerPppoe, code)) -
          Number(pppoeEndsWith(a.customerPppoe, code)),
      );
      const by = twins[0];
      if (by)
        reasons.push({
          kind: "replaced",
          code,
          byPon: by.ponIndex,
          byOnu: by.onuIndex,
          byDescription: by.description,
          byCustomerPppoe: by.customerPppoe,
          confirmed: pppoeEndsWith(by.customerPppoe, code),
        });
    }
    const since = o.offlineSince ? new Date(o.offlineSince) : null;
    if (since && !Number.isNaN(since.getTime())) {
      const days = Math.floor((opts.now.getTime() - since.getTime()) / DAY_MS);
      if (days >= opts.offlineDays) reasons.push({ kind: "inactive", days });
    }
    if (reasons.length === 0) continue;
    out.push({
      id: o.id,
      oltId: o.oltId,
      pon: o.ponIndex,
      onu: o.onuIndex,
      mac: o.serialNumber,
      description: o.description,
      offlineSince: since ? since.toISOString() : null,
      customerPppoe: o.customerPppoe,
      reasons,
    });
  }
  return out.sort((a, b) => a.pon - b.pon || a.onu - b.onu);
}
