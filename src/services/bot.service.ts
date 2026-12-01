import "server-only";
import {
  createHash,
  randomInt,
  randomBytes,
  scryptSync,
  timingSafeEqual,
} from "node:crypto";
import { and, asc, count, eq, gt, ne, sql } from "drizzle-orm";
import { db } from "@/db";
import {
  auditLog,
  botPhones,
  botPins,
  botSessions,
  cpeTasks,
  customers,
  runsnetInvoices,
} from "@/db/schema";
import {
  idleSession,
  MAX_PHONES,
  runBot,
  type BotDeps,
  type BotResult,
  type BotSession,
  type PhoneChange,
  type Sender,
} from "@/lib/bot/engine";
import { GenieAcsClient } from "@/lib/genieacs/client";
import { getGenieacsConfig } from "@/lib/genieacs/config";
import { WifiChangeError } from "@/lib/genieacs/device-detail";
import { changeDeviceWifi } from "./cpe-detail.service";
import { enqueueDiagnosticTask, resolveDeviceId } from "./cpe.service";
import { isolirSql } from "./customer-isolir";

const REBOOT_GAP_MS = 5 * 60_000;
const env = (k: string) => (process.env[k] ?? "").replace(/\\n/g, "\n").trim();

function hashPin(pin: string): string {
  const salt = randomBytes(16);
  return `${salt.toString("hex")}:${scryptSync(pin, salt, 32).toString("hex")}`;
}

function pinMatches(pin: string, stored: string): boolean {
  const [salt, hash] = stored.split(":");
  if (!salt || !hash) return false;
  const got = scryptSync(pin, Buffer.from(salt, "hex"), 32);
  return timingSafeEqual(got, Buffer.from(hash, "hex"));
}

async function addPhone(customerId: string, phone: string): Promise<PhoneChange> {
  return db.transaction(async (tx) => {
    // Kunci per pelanggan: dua pendaftaran bersamaan tidak boleh melewati batas 3 nomor.
    await tx.execute(sql`select pg_advisory_xact_lock(hashtext(${customerId}))`);
    const rows = await tx
      .select({ phone: botPhones.phone, role: botPhones.role, customerId: botPhones.customerId })
      .from(botPhones)
      .where(eq(botPhones.customerId, customerId));
    const [taken] = await tx
      .select({ customerId: botPhones.customerId })
      .from(botPhones)
      .where(eq(botPhones.phone, phone));
    if (taken) return { ok: false, reason: "taken" } as const;
    if (rows.length >= MAX_PHONES) return { ok: false, reason: "full" } as const;
    const role = rows.some((r) => r.role === "primary") ? "member" : "primary";
    await tx.insert(botPhones).values({ phone, customerId, role });
    return {
      ok: true,
      role,
      primaryPhone: rows.find((r) => r.role === "primary")?.phone ?? null,
    } as const;
  });
}

function deps(userId: string): BotDeps {
  return {
    async facts(customerId) {
      const [c] = await db
        .select({
          name: customers.name,
          pppoe: customers.pppoeUsername,
          isOnline: customers.isOnline,
          opticalDbm: customers.opticalPower,
          isolir: isolirSql,
          updatedAt: customers.lastUpdatedAt,
        })
        .from(customers)
        .where(eq(customers.id, customerId))
        .limit(1);
      if (!c) return null;
      const code = c.pppoe.split("@")[0];
      const unpaid = await db
        .select({
          periode: runsnetInvoices.periode,
          dueDate: runsnetInvoices.dueDate,
          remaining: runsnetInvoices.remainingAmount,
        })
        .from(runsnetInvoices)
        .where(and(eq(runsnetInvoices.custId, code), ne(runsnetInvoices.status, "paid")))
        .orderBy(asc(runsnetInvoices.dueDate));
      return { ...c, code, unpaid: unpaid.filter((i) => i.remaining > 0) };
    },
    async findCustomer(code) {
      const clean = code.trim().toLowerCase();
      if (!/^[\w.\-]{2,64}$/.test(clean)) return null;
      const rows = await db
        .select({ id: customers.id })
        .from(customers)
        .where(sql`lower(split_part(${customers.pppoeUsername}, '@', 1)) = ${clean}`)
        .limit(2);
      // Dua pelanggan dengan ID sama (beda @domain) = ambigu: jangan tebak.
      return rows.length === 1 ? rows[0] : null;
    },
    async checkPin(customerId, pin) {
      const [row] = await db
        .select({ pinHash: botPins.pinHash })
        .from(botPins)
        .where(eq(botPins.customerId, customerId));
      return !!row && pinMatches(pin, row.pinHash);
    },
    addPhone,
    listPhones: listBotPhonesAny,
    async removePhone(customerId, phone) {
      const [row] = await db
        .select({ role: botPhones.role })
        .from(botPhones)
        .where(and(eq(botPhones.customerId, customerId), eq(botPhones.phone, phone)));
      if (!row) return "notfound";
      if (row.role === "primary") return "primary";
      await db.delete(botPhones).where(eq(botPhones.phone, phone));
      return "ok";
    },
    async changeWifi(customerId, ssid, password) {
      const config = getGenieacsConfig();
      if (config.mode === "simulator")
        return "Maaf, ganti WiFi otomatis belum tersambung ke sistem modem kami. Ketik ADMIN agar dibantu petugas.";
      const client = new GenieAcsClient(config);
      const deviceId = await resolveDeviceId(client, false, customerId);
      if (!deviceId)
        return "Modem Anda belum terdaftar di sistem pengelolaan jarak jauh kami. Ketik ADMIN agar dibantu petugas.";
      const input = { ssid: ssid ?? undefined, password };
      try {
        const r = await changeDeviceWifi(deviceId, { index: 1, ...input }, client);
        if (!r) return "Modem tidak ditemukan. Ketik ADMIN agar dibantu petugas.";
        // 5 GHz (WLAN 5 pada ZTE/Huawei dual-band): best-effort, modem single-band tidak punya.
        if (r.status === "applied")
          await changeDeviceWifi(deviceId, { index: 5, ...input }, client).catch((e) => {
            if (!(e instanceof WifiChangeError)) throw e;
          });
        await db.insert(auditLog).values({
          userId,
          action: "bot_wifi_changed",
          target: customerId,
          detail: { fields: ssid ? ["ssid", "sandi"] : ["sandi"], status: r.status },
        });
        return r.status === "queued"
          ? "Perintah sudah tersimpan, tapi modem sedang tidak merespons. Perubahan diterapkan otomatis saat modem online lagi."
          : `Selesai! ✅ ${ssid ? `Nama WiFi: *${ssid}*. ` : ""}Sandi WiFi sudah diganti. Perangkat Anda akan terputus, sambungkan ulang dengan sandi baru.`;
      } catch (e) {
        if (e instanceof WifiChangeError)
          return "Modem Anda belum mendukung ganti WiFi jarak jauh. Ketik ADMIN agar dibantu petugas.";
        return "Gagal menghubungi modem (mungkin sedang offline). Coba lagi nanti atau ketik ADMIN.";
      }
    },
    async reboot(customerId) {
      if (getGenieacsConfig().mode === "simulator")
        return "Maaf, restart otomatis belum tersambung ke sistem modem kami. Ketik ADMIN agar dibantu petugas.";
      const [recent] = await db
        .select({ n: count() })
        .from(cpeTasks)
        .where(
          and(
            eq(cpeTasks.customerId, customerId),
            eq(cpeTasks.action, "reboot_device"),
            gt(cpeTasks.createdAt, new Date(Date.now() - REBOOT_GAP_MS)),
          ),
        );
      if (recent.n > 0)
        return "Modem baru saja di-restart. Tunggu 5 menit sebelum restart lagi ya.";
      const task = await enqueueDiagnosticTask(
        { customerId, action: "reboot_device", parameters: {} },
        userId,
      );
      return task.status === "success"
        ? "Perintah restart terkirim. 🔄 Modem menyala ulang 1-3 menit; tunggu lampu indikator stabil lalu coba lagi."
        : "Modem tidak bisa dihubungi untuk restart (mungkin offline). Ketik GANGGUAN untuk cek, atau ADMIN.";
    },
    hash: (v) => createHash("sha256").update(v).digest("hex"),
    config: {
      brand: env("BOT_BRAND") || "kami",
      paymentInfo: env("BOT_PAYMENT_INFO"),
      packageInfo: env("BOT_PACKAGE_INFO"),
    },
  };
}

export async function handleInbound(
  input: { phone: string; text: string; name?: string; fromOwner?: boolean },
  userId: string,
): Promise<Omit<BotResult, "session">> {
  const now = new Date();
  const [bound] = await db
    .select({ customerId: botPhones.customerId, role: botPhones.role })
    .from(botPhones)
    .where(eq(botPhones.phone, input.phone));
  const sender: Sender = bound ? { kind: "customer", ...bound } : { kind: "guest" };
  const [row] = await db.select().from(botSessions).where(eq(botSessions.phone, input.phone));
  const session: BotSession = row ?? idleSession(now);

  const { session: next, ...result } = await runBot({ ...input, sender, session, now }, deps(userId));
  const values = { ...next, phone: input.phone };
  await db
    .insert(botSessions)
    .values(values)
    .onConflictDoUpdate({ target: botSessions.phone, set: values });
  return result;
}

// --- Admin (dipanggil dari route ber-izin cpe:manage) ---

export async function listBotPhonesAny(customerId: string) {
  return db
    .select({ phone: botPhones.phone, role: botPhones.role })
    .from(botPhones)
    .where(eq(botPhones.customerId, customerId))
    .orderBy(asc(botPhones.createdAt));
}

export async function botAccessAny(customerId: string) {
  const [pin] = await db
    .select({ createdAt: botPins.createdAt })
    .from(botPins)
    .where(eq(botPins.customerId, customerId));
  return { pinCreatedAt: pin?.createdAt ?? null, phones: await listBotPhonesAny(customerId) };
}

/** PIN baru 6 digit; nilai asli hanya dikembalikan sekali, yang disimpan hash. Null = pelanggan tidak ada. */
export async function resetBotPinAny(customerId: string, userId: string): Promise<string | null> {
  const [c] = await db.select({ id: customers.id }).from(customers).where(eq(customers.id, customerId));
  if (!c) return null;
  const pin = String(randomInt(0, 1_000_000)).padStart(6, "0");
  const values = { customerId, pinHash: hashPin(pin), createdAt: new Date() };
  await db.insert(botPins).values(values).onConflictDoUpdate({ target: botPins.customerId, set: values });
  await db.insert(auditLog).values({ userId, action: "bot_pin_reset", target: customerId, detail: {} });
  return pin;
}

export async function removeBotPhoneAny(customerId: string, phone: string, userId: string) {
  const deleted = await db
    .delete(botPhones)
    .where(and(eq(botPhones.customerId, customerId), eq(botPhones.phone, phone)))
    .returning({ phone: botPhones.phone });
  if (!deleted.length) return false;
  // Nomor utama dihapus admin: anggota tertua naik jadi utama agar rumah tetap bisa kelola nomor.
  await db.execute(sql`
    update bot_phones set role = 'primary'
    where phone = (select phone from bot_phones where customer_id = ${customerId} order by created_at limit 1)
      and not exists (select 1 from bot_phones where customer_id = ${customerId} and role = 'primary')`);
  await db.insert(auditLog).values({ userId, action: "bot_phone_removed", target: customerId, detail: { phone } });
  return true;
}
