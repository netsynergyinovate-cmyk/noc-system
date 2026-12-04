import "server-only";
import { paymentMethodsText } from "@/lib/bot/invoice";
import { listPaymentMethods } from "./payment-methods.service";
import { createHash } from "node:crypto";
import { and, asc, count, eq, gt, ne, sql } from "drizzle-orm";
import { db } from "@/db";
import {
  auditLog,
  botPhones,
  botSessions,
  cpeTasks,
  customers,
  runsnetInvoices,
} from "@/db/schema";
import {
  appendHistory,
  idleSession,
  MAX_PHONES,
  PAUSE_MS,
  REQUEST_TIMEOUT_MS,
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
import { changeDeviceWifi, getCpeDetail, refreshCpeRealtime } from "./cpe-detail.service";
import { customerExists, getCustomerLiveTraffic, getCustomerTrafficHistory } from "./customer-traffic.service";
import { ontInfo } from "@/lib/bot/ont";
import { enqueueDiagnosticTask, resolveDeviceId } from "./cpe.service";
import { isolirSql } from "./customer-isolir";
import { botBrand } from "./bot-admin.service";
import { lastProofAny, proofByNameAny } from "./bot-payment.service";

const REBOOT_GAP_MS = 5 * 60_000;
const env = (k: string) => (process.env[k] ?? "").replace(/\\n/g, "\n").trim();

/** Pelanggan dari ID pelanggan (username PPPoE tanpa @domain). Null bila tidak ada atau ambigu. */
export async function findCustomerByCodeAny(code: string) {
  const clean = code.trim().toLowerCase();
  if (!/^[\w.\-]{2,64}$/.test(clean)) return null;
  const rows = await db
    .select({ id: customers.id, name: customers.name })
    .from(customers)
    .where(sql`lower(split_part(${customers.pppoeUsername}, '@', 1)) = ${clean}`)
    .limit(2);
  // Dua pelanggan dengan ID sama (beda @domain) = ambigu: jangan tebak.
  return rows.length === 1 ? rows[0] : null;
}

export { addPhone as addBotPhoneAny };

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

function deps(userId: string, paymentInfo: string, brand: string): BotDeps {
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
      const lastProof = await lastProofAny(customerId, new Date(Date.now() - 24 * 60 * 60_000));
      return { ...c, code, unpaid: unpaid.filter((i) => i.remaining > 0), lastProof };
    },
    findCustomer: findCustomerByCodeAny,
    async pendingRequest(phone) {
      const [row] = await db
        .select({ data: botSessions.data })
        .from(botSessions)
        .where(
          and(
            eq(botSessions.phone, phone),
            eq(botSessions.state, "bind_wait"),
            gt(botSessions.updatedAt, new Date(Date.now() - REQUEST_TIMEOUT_MS)),
          ),
        );
      return row?.data.customerId ?? null;
    },
    async clearRequest(phone) {
      await db
        .update(botSessions)
        .set({ state: "idle", data: {}, updatedAt: new Date() })
        .where(and(eq(botSessions.phone, phone), eq(botSessions.state, "bind_wait")));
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
    async ont(customerId, fresh) {
      const config = getGenieacsConfig();
      if (config.mode === "simulator") return "modem belum tersambung ke sistem pemantauan jarak jauh kami.";
      const client = new GenieAcsClient(config);
      const deviceId = await resolveDeviceId(client, false, customerId);
      if (!deviceId) return "modem Kakak belum terdaftar di sistem pemantauan jarak jauh kami.";
      // Minta modem melapor ulang (maks ±15 dtk); gagal/offline = pakai laporan terakhir dan bilang begitu.
      const refreshed = fresh ? (await refreshCpeRealtime(deviceId, client).catch((e) => {
        console.warn("[bot] refresh modem gagal", customerId, e instanceof Error ? e.message : e);
        return null;
      }))?.refreshed === true : false;
      const detail = await getCpeDetail(deviceId, client);
      return detail ? ontInfo(detail, refreshed) : "modem tidak ditemukan di sistem pemantauan.";
    },
    async usage(customerId, live) {
      const [history, customer] = await Promise.all([getCustomerTrafficHistory(customerId, "24h"), live ? customerExists(customerId) : null]);
      let now = null;
      let liveError = false;
      if (customer)
        now = await getCustomerLiveTraffic(customer).catch((e) => {
          console.warn("[bot] laju pelanggan gagal dibaca", customerId, e instanceof Error ? e.message : e);
          liveError = true;
          return null;
        });
      return { ...history.usage, since: history.since, live: now, liveError };
    },
    proofName: (phone, text, claimId, tries) => proofByNameAny(phone, text, claimId, tries, userId),
    hash: (v) => createHash("sha256").update(v).digest("hex"),
    config: {
      brand,
      paymentInfo, // tabel payment_methods (halaman Billing), sama dengan invoice WhatsApp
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

  const { session: next, ...result } = await runBot({ ...input, sender, session, now }, deps(userId, paymentMethodsText(await listPaymentMethods()), await botBrand()));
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


/** Catat jawaban model ke riwayat percakapan nomor itu (model dipanggil di Hermes, bukan di sini). */
export async function appendBotReplyAny(phone: string, text: string) {
  const now = new Date();
  await db.transaction(async (tx) => {
    const [row] = await tx
      .select({ history: botSessions.history })
      .from(botSessions)
      .where(eq(botSessions.phone, phone))
      .for("update");
    // Tanpa sesi (mis. foto bukti transfer = pesan pertama hari itu) sesi dibuat: dulu balasan ini hilang dan model
    // mengira fotonya belum masuk.
    const history = appendHistory(row?.history, [{ r: "b", t: text }], now);
    await tx
      .insert(botSessions)
      .values({ phone, history, updatedAt: now })
      .onConflictDoUpdate({ target: botSessions.phone, set: { history } });
  });
}

/** Chat yang sedang ditangani petugas (bot diam), terbaru dulu. Nama = pelanggan bila nomornya terhubung. */
export async function listPausedSessionsAny() {
  return db
    .select({ phone: botSessions.phone, pausedUntil: botSessions.pausedUntil, name: customers.name })
    .from(botSessions)
    .leftJoin(botPhones, eq(botPhones.phone, botSessions.phone))
    .leftJoin(customers, eq(customers.id, botPhones.customerId))
    .where(gt(botSessions.pausedUntil, new Date()))
    .orderBy(asc(botSessions.pausedUntil));
}

/** pause: bot diam `PAUSE_MS` di chat itu (petugas mengambil alih). resume: bot aktif lagi seketika. */
export async function setSessionPauseAny(phone: string, action: "pause" | "resume", userId: string) {
  const pausedUntil = action === "pause" ? new Date(Date.now() + PAUSE_MS) : null;
  const values = { phone, state: "idle", data: {}, pausedUntil, updatedAt: new Date() };
  await db
    .insert(botSessions)
    .values(values)
    .onConflictDoUpdate({ target: botSessions.phone, set: { pausedUntil, state: "idle", data: {}, updatedAt: values.updatedAt } });
  await db.insert(auditLog).values({ userId, action: `bot_session_${action}`, target: phone, detail: {} });
  return { phone, pausedUntil };
}

/** Hapus nomor dari akun mana pun ia terhubung. False bila nomor tidak terdaftar. */
export async function removeBotPhoneByPhoneAny(phone: string, userId: string) {
  const [row] = await db
    .select({ customerId: botPhones.customerId })
    .from(botPhones)
    .where(eq(botPhones.phone, phone));
  return row ? removeBotPhoneAny(row.customerId, phone, userId) : false;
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

/**
 * Calon nomor bot untuk diverifikasi pemilik di Telegram: pelanggan yang belum punya nomor bot, dengan nomor HP
 * dari RunsNet yang belum dipakai akun lain. Pelanggan Terminate dilewati.
 */
export async function botPhoneCandidatesAny() {
  const { rows } = await db.execute<{ code: string; name: string; phone: string; status: string }>(sql`
    select split_part(c.pppoe_username, '@', 1) as code, c.name, rc.phone, rc.status
    from customers c
    join runsnet_customers rc on lower(rc.cust_id) = lower(split_part(c.pppoe_username, '@', 1))
    where rc.phone ~ '^[0-9]{8,15}$' and rc.status <> 'Terminate'
      and not exists (select 1 from bot_phones b where b.customer_id = c.id or b.phone = rc.phone)
    union
    -- Nomor belum terdaftar yang mengirim bukti transfer lalu cocok ke pelanggan lewat nama pendaftaran.
    select split_part(c.pppoe_username, '@', 1), c.name, p.phone, 'Bukti bayar'
    from bot_payment_claims p join customers c on c.id = p.customer_id
    where not exists (select 1 from bot_phones b where b.phone = p.phone)
    order by 2`);
  return rows;
}
