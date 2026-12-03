import "server-only";
import { desc, eq } from "drizzle-orm";
import { db } from "@/db";
import { billingCredentials } from "@/db/schema";
import type { RunsnetSettingsInput } from "@/validators/billing-ops";
import { decryptCredential, encryptCredential } from "./device-credentials.service";

export interface RunsnetConfig {
  url: string;
  username: string;
  password: string;
  target: string;
}

// shortcut: bawaan akun lama tetap ada karena produksi belum punya env RUNSNET_*; hapus setelah Pengaturan RunsNet diisi.
export const runsnetEnvConfig = (): RunsnetConfig => ({
  url: (process.env.RUNSNET_URL || "https://app.runsnet.id").replace(/\/+$/, ""),
  username: process.env.RUNSNET_USERNAME || "netsynergyinovate@yahoo.com",
  password: process.env.RUNSNET_PASSWORD || "netsynergyinovate@yahoo.com",
  target: process.env.RUNSNET_TARGET || "ID00000000024",
});

const activeRow = async () =>
  (
    await db
      .select()
      .from(billingCredentials)
      .where(eq(billingCredentials.isActive, true))
      .orderBy(desc(billingCredentials.updatedAt))
      .limit(1)
  )[0];

/** Pengaturan di database dulu, env sebagai cadangan. Kata sandi asli: server saja. */
export async function resolveRunsnetConfig(): Promise<RunsnetConfig> {
  const row = await activeRow();
  const envCfg = runsnetEnvConfig();
  if (!row) return envCfg;
  return { url: row.url.replace(/\/+$/, ""), username: row.username, password: decryptCredential(row.passwordEnc), target: row.target || envCfg.target };
}

/** Untuk layar Pengaturan: tanpa kata sandi. */
export async function getRunsnetSettingsAny() {
  const row = await activeRow();
  if (!row) {
    const { url, username, target } = runsnetEnvConfig();
    return { source: "env" as const, url, username, target, hasPassword: true, updatedAt: null };
  }
  return { source: "database" as const, url: row.url, username: row.username, target: row.target ?? "", hasPassword: true, updatedAt: row.updatedAt };
}

/** Simpan (satu baris aktif). Kata sandi kosong = pakai yang tersimpan. */
export async function saveRunsnetSettingsAny(input: RunsnetSettingsInput) {
  const row = await activeRow();
  const values = { url: input.url, username: input.username, target: input.target, updatedAt: new Date() };
  if (row) {
    await db
      .update(billingCredentials)
      .set(input.password ? { ...values, passwordEnc: encryptCredential(input.password) } : values)
      .where(eq(billingCredentials.id, row.id));
    return;
  }
  // Belum ada baris: kata sandi wajib, atau pakai sandi env yang sedang berjalan.
  const password = input.password || runsnetEnvConfig().password;
  await db.insert(billingCredentials).values({ ...values, passwordEnc: encryptCredential(password) });
}
