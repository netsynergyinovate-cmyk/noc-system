# Log Pengiriman Billing kosong padahal ada yang terkirim

**Akar masalah.** Tab Billing > Log Pengiriman hanya membaca `bot_invoice_notices`, tabel yang ditulis Hermes untuk
pengingat H-3 / bukti lunas otomatis RunsNet (`POST /api/bot/invoices/notices`). Pengiriman nyata lain lewat
`POST /api/v1/wa/messages` (struk Kasir, invoice Kasir), bukti transfer bot, dan kirim ulang struk Telegram masuk antrean
`wa_outbox` (+ `wa_receipts`), jalur yang tidak pernah menulis ke tabel itu. Jadi log kosong selama NOC hanya mengirim
lewat Kasir/bot. Endpoint, cache, dan tombol "Muat ulang" sudah benar (`cache: "no-store"`, route dinamis).

**Perbaikan.**
- Migrasi `0059_wa_outbox_invoice_tag`: `wa_outbox.invoice_code` + `invoice_kind` (reminder/paid/cashier/transfer), dengan
  backfill pesan lama (ref = kode struk, atau `proof:<id klaim>`).
- `queueWaMessage(userId, input, invoice?)` menyimpan penanda; diisi di route `/api/v1/wa/messages` (struk = kind struk,
  invoice = paid/reminder dari status RunsNet), `settle` bot-payment (transfer), dan `resendReceiptAny`.
- `invoiceNoticeLogAny` menggabungkan `bot_invoice_notices` + `wa_outbox` berstatus `sent` bertanda invoice, urut `sentAt`
  menurun, 200 teratas. Pesan pending/failed dan pesan biasa tidak tampil. Nama/nominal dari `wa_receipts`, lalu `runsnet_invoices`.
- UI: label jenis baru (Struk Kasir, Bukti transfer); tombol Lihat disembunyikan untuk struk Kasir (kodenya bukan invoice RunsNet).

**Bukti.** `tests/billing-delivery-log.test.mjs` (Postgres sekali pakai): pending tidak tampil, setelah Hermes menandai sent
langsung tampil lewat GET `/api/billing/invoice-wa`, pesan biasa tidak tampil, urutan terbaru di atas. `npm run typecheck` 0 error,
eslint berkas yang diubah 0 error.

**Batas.** Pesan Kasir lama tanpa `ref` = kode struk tidak bisa dibackfill (media dan penanda tidak tersimpan); hanya tampil
bila cocok dengan aturan backfill. Kirim lewat jalur `wa_outbox` tanpa penanda (mis. teks bebas Kasir) memang bukan invoice.
