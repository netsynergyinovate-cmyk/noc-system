import test from "node:test";
import assert from "node:assert/strict";
import { checkProof, invoicesForAmount, recipientMatches, wibToDate } from "../src/lib/bot/payment-proof.ts";

const BRI = { accountName: "JEFRI AFRIANSYAH MAULANA", accountNumber: "110101001552568" };
const NOW = new Date("2026-11-18T09:00:00Z"); // 16.00 WIB
// Isi struk SeaBank dari contoh pemilik (Mas Adi / Ningsih, 18 Nov 2026 15.02).
const SEA = {
  success: true, amount: 250000, recipientName: "Jefri Afriansyah Mau", recipientAccount: "***********2568",
  senderName: "Ningsih", bank: "SeaBank", reference: "20261118435009860125085O7", paidAt: "2026-11-18T15:02",
};
const ctx = (over = {}) => ({ accounts: [BRI], unpaid: [{ code: "INV-NOV", remaining: 250000 }], now: NOW, referenceUsed: false, ...over });

test("struk sah: penerima, nominal, waktu, no. transaksi cocok -> lunas otomatis", () => {
  const r = checkProof(SEA, ctx());
  assert.equal(r.ok, true);
  assert.deepEqual(r.invoices, ["INV-NOV"]);
  assert.equal(r.paidAt.toISOString(), "2026-11-18T08:02:00.000Z");
});

test("penerima: nama boleh terpotong, 4 digit akhir harus sama; nama lain ditolak", () => {
  assert.equal(recipientMatches({ ...SEA, recipientAccount: "1101 0100 1552 568" }, BRI), true, "BRI BRImo");
  assert.equal(recipientMatches({ ...SEA, recipientName: "JEFRI AFRIANSYAH MAU", recipientAccount: "110101001552568" }, BRI), true, "ATM");
  assert.equal(recipientMatches({ ...SEA, recipientAccount: "***********9999" }, BRI), false, "rekening lain");
  assert.equal(recipientMatches({ ...SEA, recipientName: "Budi Santoso" }, BRI), false, "nama lain");
  assert.equal(recipientMatches({ ...SEA, recipientName: "Jef" }, BRI), false, "nama terlalu pendek untuk dipercaya");
  assert.equal(recipientMatches({ ...SEA, recipientAccount: "" }, BRI), true, "struk tanpa nomor: cukup nama");
});

test("nominal harus pas tagihan tertua (bisa beberapa bulan sekaligus)", () => {
  const unpaid = [{ code: "OKT", remaining: 150000 }, { code: "NOV", remaining: 150000 }];
  assert.deepEqual(invoicesForAmount(150000, unpaid), ["OKT"]);
  assert.deepEqual(invoicesForAmount(300000, unpaid), ["OKT", "NOV"]);
  assert.equal(invoicesForAmount(200000, unpaid), null);
  const r = checkProof({ ...SEA, amount: 200000 }, ctx({ unpaid }));
  assert.equal(r.ok, false);
  assert.match(r.reasons.join(), /Rp200\.000 tidak sama dengan tagihan/);
});

test("ditolak ke petugas: gagal, lama, masa depan, no. transaksi dipakai ulang, rekening belum diatur", () => {
  const why = (read, over) => checkProof({ ...SEA, ...read }, ctx(over)).reasons?.join(" | ") ?? "";
  assert.match(why({ success: false }), /tidak menyatakan transaksi berhasil/);
  assert.match(why({ paidAt: "2026-11-01T10:00" }), /lebih dari 7 hari/);
  assert.match(why({ paidAt: "2026-11-19T10:00" }), /masa depan/);
  assert.match(why({}, { referenceUsed: true }), /sudah pernah dipakai/);
  assert.match(why({ reference: "" }), /no\. transaksi tidak terbaca/);
  assert.match(why({}, { accounts: [] }), /belum diatur di Metode bayar/);
  assert.match(why({}, { unpaid: [] }), /tidak ada tagihan/);
  assert.match(why({ amount: null }), /nominal tidak terbaca/);
});

test("waktu WIB tanpa jam = siang hari itu; teks rusak = null", () => {
  assert.equal(wibToDate("2026-10-18")?.toISOString(), "2026-10-18T05:00:00.000Z");
  assert.equal(wibToDate("18/10/26"), null);
  assert.equal(wibToDate(null), null);
});

test("selisih nominal: kurang/lebih dari tagihan tertua, hanya alasan nominal yang boleh digabung", async () => {
  const { amountGap, amountOnly, gapText } = await import("../src/lib/bot/payment-proof.ts");
  const unpaid = [{ code: "DES", remaining: 250000 }, { code: "JAN", remaining: 250000 }];
  assert.equal(amountGap(200000, unpaid), 50000);
  assert.equal(amountGap(250000, unpaid), null);
  assert.equal(amountGap(300000, unpaid), -50000); // 1 bulan + lebih Rp50.000
  assert.equal(amountGap(600000, unpaid), -100000);
  assert.equal(amountGap(null, unpaid), null);
  assert.equal(amountGap(1000, []), null);
  assert.match(gapText(200000, 50000), /Rp200\.000.*Rp250\.000.*kurang Rp50\.000/);
  assert.match(gapText(600000, -100000), /lebih Rp100\.000/);
  const r = checkProof({ ...SEA, amount: 200000 }, ctx({ unpaid: [{ code: "DES", remaining: 250000 }] }));
  assert.ok(!r.ok && amountOnly(r.reasons));
  assert.equal(amountOnly(["nominal Rp1 tidak sama dengan tagihan", "no. transaksi sudah pernah dipakai"]), false);
  assert.equal(amountOnly([]), false);
});

test("triggerKasirPayment: kirim action noc-verified-payment ke Kasir dan tangani sukses/gagal/belum dikonfigurasi", async () => {
  const { triggerKasirPayment, formatKasirSyncNotice } = await import("../src/lib/bot/kasir-payment.ts");
  const payload = {
    claimId: "claim-1",
    customerCode: "17060001721",
    customerName: "SUPRIYONO",
    nocCustomerId: "cid-1",
    phone: "6285268034072",
    invoices: [{ code: "INVRT202612001721", amount: 200000 }],
    amount: 200000,
    bank: "BRImo",
    bankRef: "REF999999",
    paidAt: "2026-12-07T04:52:00.000Z",
  };

  const uncfg = await triggerKasirPayment(payload, { url: "", secret: "" });
  assert.equal(uncfg.configured, false);
  assert.equal(uncfg.allPaid, false);
  assert.match(formatKasirSyncNotice(uncfg), /belum aktif/);

  let seenUrl = "";
  let seenSecret = "";
  let seenBody = null;
  const fakeFetch = async (url, init) => {
    seenUrl = String(url);
    seenSecret = init.headers["x-noc-secret"];
    seenBody = JSON.parse(init.body);
    return new Response(
      JSON.stringify({
        ok: true,
        allPaid: true,
        results: [{ invoiceCode: "INVRT202612001721", runsnetStatus: "success", runsnetRef: "INVRT202612001721" }],
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    );
  };
  const okRes = await triggerKasirPayment(payload, { url: "https://kasirnetsi.vercel.app/", secret: "sec-1" }, fakeFetch);
  assert.equal(seenUrl, "https://kasirnetsi.vercel.app/api/whatsapp");
  assert.equal(seenSecret, "sec-1");
  assert.equal(seenBody.action, "noc-verified-payment");
  assert.deepEqual(seenBody.invoiceCodes, ["INVRT202612001721"]);
  assert.equal(okRes.allPaid, true);
  assert.match(formatKasirSyncNotice(okRes), /LUNAS otomatis di Kasir \+ RunsNet/);

  const failFetch = async () => new Response(JSON.stringify({ ok: false, error: "Secret salah" }), { status: 401 });
  const failRes = await triggerKasirPayment(payload, { url: "https://kasirnetsi.vercel.app", secret: "bad" }, failFetch);
  assert.equal(failRes.allPaid, false);
  assert.match(failRes.message, /Secret salah/);
});
