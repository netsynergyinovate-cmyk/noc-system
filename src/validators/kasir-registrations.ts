import { z } from "zod";

const opt = (max: number) =>
  z.string().trim().max(max).nullish().transform((v) => v || null);
const coord = (min: number, max: number) => z.number().min(min).max(max).nullish().transform((v) => v ?? null);

// Satu pelanggan Kasir. Kunci = id pelanggan di Kasir; PPPoE tanpa @domain dipakai mencocokkan ke pelanggan router.
const kasirCustomer = z
  .object({
    kasirId: z.string().trim().min(1).max(100),
    name: z.string().trim().min(1).max(160),
    phone: opt(30),
    address: opt(500),
    packageName: opt(100),
    price: z.number().int().min(0).nullish().transform((v) => v ?? null),
    pppoeUsername: opt(100).transform((v) => (v ? v.split("@")[0] : null)),
    latitude: coord(-90, 90),
    longitude: coord(-180, 180),
    kasirStatus: opt(30),
    // true = titik/alamat baru saja diedit di Kasir: timpa data pelanggan router di NOC.
    overwrite: z.boolean().optional(),
  })
  .strict();

export const kasirCustomersSchema = z.object({ customers: z.array(kasirCustomer).max(500) }).strict();
export type KasirCustomerInput = z.infer<typeof kasirCustomer>;
