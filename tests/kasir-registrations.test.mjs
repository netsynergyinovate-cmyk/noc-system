import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { kasirCustomersSchema } = await import("../src/validators/kasir-registrations.ts");

test("pelanggan Kasir: kosong jadi null, PPPoE tanpa @domain", () => {
  const { customers } = kasirCustomersSchema.parse({
    customers: [{ kasirId: "c1", name: " Budi ", phone: "", pppoeUsername: "budi@net.si", latitude: -6.2, longitude: 106.8, price: 150000 }],
  });
  assert.deepEqual(customers[0], {
    kasirId: "c1", name: "Budi", phone: null, address: null, packageName: null, price: 150000,
    pppoeUsername: "budi", latitude: -6.2, longitude: 106.8, kasirStatus: null,
  });
});

test("pelanggan Kasir: koordinat di luar batas, field asing, dan > 500 baris ditolak", () => {
  assert.throws(() => kasirCustomersSchema.parse({ customers: [{ kasirId: "c1", name: "A", latitude: 91 }] }));
  assert.throws(() => kasirCustomersSchema.parse({ customers: [{ kasirId: "c1", name: "A", extra: 1 }] }));
  const many = Array.from({ length: 501 }, (_, i) => ({ kasirId: `c${i}`, name: "A" }));
  assert.throws(() => kasirCustomersSchema.parse({ customers: many }));
});

test("pelanggan Kasir: tanda overwrite diteruskan, bukan boolean ditolak", () => {
  const { customers } = kasirCustomersSchema.parse({ customers: [{ kasirId: "c1", name: "A", overwrite: true }] });
  assert.equal(customers[0].overwrite, true);
  assert.throws(() => kasirCustomersSchema.parse({ customers: [{ kasirId: "c1", name: "A", overwrite: "ya" }] }));
});
