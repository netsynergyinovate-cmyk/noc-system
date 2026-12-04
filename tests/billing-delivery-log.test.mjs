import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { randomBytes } from "node:crypto";
import { register } from "tsx/esm/api";

process.env.DATABASE_URL ??= "postgresql://x:x@127.0.0.1:5432/x";
process.env.BETTER_AUTH_SECRET ??= "s".repeat(32);
process.env.BETTER_AUTH_URL ??= "http://localhost:3101";

const require = createRequire(import.meta.url);
const so = require.resolve("server-only");
require.cache[so] = { id: so, filename: so, loaded: true, exports: {} };

register();

// Billing > Log Pengiriman harus menampilkan SEMUA invoice/bukti bayar WhatsApp yang benar-benar terkirim:
// pengingat otomatis (bot_invoice_notices) dan pesan wa_outbox bertanda invoice (struk Kasir, bukti transfer).
const withDb = process.env.STARTER_TEST_RUN?.startsWith("starter-pg-test-");

test(
  "Log Pengiriman: struk Kasir terkirim muncul, antrean/pesan biasa tidak, terbaru di atas, muat ulang selalu segar",
  { skip: !withDb && "jalankan lewat npm test" },
  async () => {
    const { db } = await import("../src/db/index.ts");
    const { eq } = await import("drizzle-orm");
    const { user, botInvoiceNotices, waOutbox, waReceipts } = await import("../src/db/schema/index.ts");
    const { createApiKey } = await import("../src/services/api-keys.service.ts");
    const { markWaOutboxAny } = await import("../src/services/wa-messages.service.ts");
    const sendRoute = await import("../src/app/api/v1/wa/messages/route.ts");
    const logRoute = await import("../src/app/api/billing/invoice-wa/route.ts");

    const suffix = randomBytes(4).toString("hex");
    const userId = `dlvlog-${suffix}`;
    await db.insert(user).values({ id: userId, name: "Uji Log", email: `${userId}@test.local`, role: "admin" });
    const phone = `62812${Number.parseInt(suffix.slice(0, 4), 16).toString().padStart(6, "0")}`;
    try {
      const { key } = await createApiKey(userId, { name: "kasir", access: "read-write" });
      const headers = { authorization: `Bearer ${key}`, "content-type": "application/json" };
      const post = (body) =>
        sendRoute.POST(new Request("http://localhost:3101/api/v1/wa/messages", { method: "POST", headers, body: JSON.stringify(body) }));
      const log = async () => {
        const res = await logRoute.GET(new Request("http://localhost:3101/api/billing/invoice-wa", { headers }));
        assert.equal(res.status, 200);
        return (await res.json()).data.sent.filter((r) => r.phone === phone);
      };

      // Sebelum ada pengiriman: kosong.
      const code = `KSR-${suffix}`;
      assert.equal((await log()).length, 0);

      // Kasir kirim struk: antre (pending) belum tampil di log, karena belum benar-benar terkirim.
      const res = await post({
        to: phone,
        receipt: { code, custName: "Budi Uji", amount: 250000, paidAt: "2026-12-03T04:42:00.000Z", method: "Cash" },
      });
      assert.equal(res.status, 202);
      const { id } = (await res.json()).data;
      const rows = await db.select().from(waOutbox);
      const queued = rows.find((r) => r.id === id);
      assert.equal(queued.invoiceCode, code);
      assert.equal(queued.invoiceKind, "cashier");
      assert.equal((await log()).length, 0);

      // Hermes menandai terkirim: langsung muncul (tanpa cache), lengkap dengan nama & nominal dari struk.
      assert.equal(await markWaOutboxAny(id, true), "sent");
      const first = await log();
      assert.equal(first.length, 1);
      assert.equal(first[0].kind, "cashier");
      assert.equal(first[0].custName, "Budi Uji");
      assert.equal(first[0].amount, 250000);

      // Pesan biasa (tanpa invoice) tidak masuk log; pengingat otomatis RunsNet tetap masuk dan urutannya terbaru dulu.
      const plain = (await (await post({ to: phone, text: "halo" })).json()).data.id;
      await markWaOutboxAny(plain, true);
      await db
        .insert(botInvoiceNotices)
        .values({ invoiceCode: `INV-${suffix}`, kind: "reminder", phone, sentAt: new Date(Date.now() + 60_000) });
      const after = await log();
      assert.deepEqual(
        after.map((r) => [r.invoiceCode, r.kind]),
        [
          [`INV-${suffix}`, "reminder"],
          [code, "cashier"],
        ],
      );
    } finally {
      // Database tes dipakai bersama: jangan tinggalkan baris yang menggeser hitungan tes lain.
      await db.delete(user).where(eq(user.id, userId));
      await db.delete(waOutbox).where(eq(waOutbox.phone, phone));
      await db.delete(waReceipts).where(eq(waReceipts.code, `KSR-${suffix}`));
      await db.delete(botInvoiceNotices).where(eq(botInvoiceNotices.invoiceCode, `INV-${suffix}`));
    }
  },
);
