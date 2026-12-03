import "server-only";
import { desc, sql } from "drizzle-orm";
import { db } from "@/db";
import { customers, kasirRegistrations } from "@/db/schema";
import type { KasirCustomerInput } from "@/validators/kasir-registrations";

const samePppoe = sql`lower(split_part(${customers.pppoeUsername}, '@', 1)) = lower(${kasirRegistrations.pppoeUsername})`;

// Simpan/perbarui pelanggan dari Kasir, lalu isi titik & alamat pelanggan router yang MASIH KOSONG.
// Data NOC yang sudah ada tidak pernah ditimpa: peta NOC adalah sumber titik.
export async function upsertKasirCustomers(rows: KasirCustomerInput[]) {
  if (rows.length === 0) return { received: 0, filledLocation: 0, filledAddress: 0 };
  return db.transaction(async (tx) => {
    await tx
      .insert(kasirRegistrations)
      .values(rows)
      .onConflictDoUpdate({
        target: kasirRegistrations.kasirId,
        set: {
          name: sql`excluded.name`,
          phone: sql`excluded.phone`,
          address: sql`excluded.address`,
          packageName: sql`excluded.package_name`,
          price: sql`excluded.price`,
          pppoeUsername: sql`excluded.pppoe_username`,
          latitude: sql`excluded.latitude`,
          longitude: sql`excluded.longitude`,
          kasirStatus: sql`excluded.kasir_status`,
          updatedAt: sql`now()`,
        },
      });
    const ids = sql.join(rows.map((r) => sql`${r.kasirId}`), sql`, `);
    const location = await tx.execute(sql`
      update ${customers} c set latitude = r.latitude, longitude = r.longitude, last_updated_at = now()
      from ${kasirRegistrations} r
      where r.kasir_id in (${ids}) and r.latitude is not null and r.longitude is not null
        and c.latitude is null and lower(split_part(c.pppoe_username, '@', 1)) = lower(r.pppoe_username)`);
    const address = await tx.execute(sql`
      update ${customers} c set address = r.address, last_updated_at = now()
      from ${kasirRegistrations} r
      where r.kasir_id in (${ids}) and coalesce(btrim(r.address), '') <> ''
        and coalesce(btrim(c.address), '') = '' and lower(split_part(c.pppoe_username, '@', 1)) = lower(r.pppoe_username)`);
    return { received: rows.length, filledLocation: location.rowCount ?? 0, filledAddress: address.rowCount ?? 0 };
  });
}

/** Daftar untuk halaman NOC: pendaftaran Kasir + pelanggan router yang sudah tersambung (bila ada). */
export const listKasirRegistrations = () =>
  db
    .select({
      kasirId: kasirRegistrations.kasirId,
      name: kasirRegistrations.name,
      phone: kasirRegistrations.phone,
      address: kasirRegistrations.address,
      packageName: kasirRegistrations.packageName,
      price: kasirRegistrations.price,
      pppoeUsername: kasirRegistrations.pppoeUsername,
      latitude: kasirRegistrations.latitude,
      longitude: kasirRegistrations.longitude,
      kasirStatus: kasirRegistrations.kasirStatus,
      updatedAt: kasirRegistrations.updatedAt,
      customerId: customers.id,
    })
    .from(kasirRegistrations)
    .leftJoin(customers, samePppoe)
    .orderBy(desc(kasirRegistrations.receivedAt));

