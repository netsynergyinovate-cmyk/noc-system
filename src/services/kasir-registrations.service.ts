import "server-only";
import { desc, sql } from "drizzle-orm";
import { db } from "@/db";
import { customers, kasirRegistrations } from "@/db/schema";
import type { KasirCustomerInput } from "@/validators/kasir-registrations";

const samePppoe = sql`lower(split_part(${customers.pppoeUsername}, '@', 1)) = lower(${kasirRegistrations.pppoeUsername})`;

// Simpan/perbarui pelanggan dari Kasir, lalu isi titik & alamat pelanggan router yang MASIH KOSONG.
// Data NOC yang sudah ada hanya ditimpa bila baris ditandai overwrite (titik/alamat baru diedit di Kasir).
export async function upsertKasirCustomers(input: KasirCustomerInput[]) {
  if (input.length === 0) return { received: 0, filledLocation: 0, filledAddress: 0, overwritten: 0 };
  // eslint-disable-next-line @typescript-eslint/no-unused-vars -- overwrite bukan kolom kasir_registrations
  const rows = input.map(({ overwrite: _overwrite, ...r }) => r);
  const overwriteIds = input.filter((r) => r.overwrite).map((r) => r.kasirId);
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
    let overwritten = 0;
    if (overwriteIds.length) {
      const oids = sql.join(overwriteIds.map((id) => sql`${id}`), sql`, `);
      const res = await tx.execute(sql`
        update ${customers} c set
          latitude = case when r.latitude is not null and r.longitude is not null then r.latitude else c.latitude end,
          longitude = case when r.latitude is not null and r.longitude is not null then r.longitude else c.longitude end,
          address = coalesce(nullif(btrim(r.address), ''), c.address),
          last_updated_at = now()
        from ${kasirRegistrations} r
        where r.kasir_id in (${oids}) and lower(split_part(c.pppoe_username, '@', 1)) = lower(r.pppoe_username)`);
      overwritten = res.rowCount ?? 0;
    }
    return { received: rows.length, filledLocation: location.rowCount ?? 0, filledAddress: address.rowCount ?? 0, overwritten };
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

