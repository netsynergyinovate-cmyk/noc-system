import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { waSendSchema, waInboxCreateSchema, WA_MEDIA_MAX_BYTES } = await import("../src/validators/wa-messages.ts");

const png = Buffer.from("89504e470d0a1a0a", "hex").toString("base64");

test("kirim WA dari Kasir: nomor dinormalkan, teks atau media wajib", () => {
  assert.equal(waSendSchema.parse({ to: "0812-3456-7890", text: "Struk #12" }).to, "6281234567890");
  assert.equal(waSendSchema.parse({ to: "+62 812 3456 7890", media: { base64: png, mime: "image/png" } }).to, "6281234567890");
  assert.throws(() => waSendSchema.parse({ to: "12345", text: "x" }), /Nomor HP tidak valid/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890" }), /Isi text atau media/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890", text: "x", extra: 1 }));
});

test("media Kasir: hanya base64 murni, jenis yang diizinkan, maksimal 5 MB", () => {
  const ok = { to: "081234567890", media: { base64: png, mime: "application/pdf", fileName: "nota.pdf" } };
  assert.equal(waSendSchema.parse(ok).media.fileName, "nota.pdf");
  assert.throws(() => waSendSchema.parse({ ...ok, media: { base64: `data:image/png;base64,${png}`, mime: "image/png" } }), /base64/);
  assert.throws(() => waSendSchema.parse({ ...ok, media: { base64: png, mime: "text/html" } }));
  const big = "A".repeat(Math.ceil(((WA_MEDIA_MAX_BYTES + 1) * 4) / 3));
  assert.throws(() => waSendSchema.parse({ ...ok, media: { base64: big, mime: "image/png" } }), /5 MB/);
});

test("salinan pesan masuk dari Hermes: nomor digit saja", () => {
  assert.equal(waInboxCreateSchema.parse({ phone: "6281234567890", text: "" }).text, "");
  assert.throws(() => waInboxCreateSchema.parse({ phone: "+62812", text: "x" }));
});
