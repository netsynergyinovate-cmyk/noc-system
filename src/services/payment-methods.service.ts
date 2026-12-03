import "server-only";
import { asc, eq } from "drizzle-orm";
import { db } from "@/db";
import { paymentMethods } from "@/db/schema";
import type { CreatePaymentMethodInput } from "@/validators/payment-methods";

// Data bersama (bukan milik satu akun): membaca boleh semua sesi, mengubah dijaga billing:manage di API.
export const listPaymentMethods = () =>
  db
    .select({
      id: paymentMethods.id,
      kind: paymentMethods.kind,
      name: paymentMethods.name,
      accountNumber: paymentMethods.accountNumber,
      accountName: paymentMethods.accountName,
    })
    .from(paymentMethods)
    .orderBy(asc(paymentMethods.createdAt));

export async function createPaymentMethodAny(input: CreatePaymentMethodInput) {
  const [row] = await db.insert(paymentMethods).values(input).returning();
  return row;
}

export async function deletePaymentMethodAny(id: string) {
  const rows = await db.delete(paymentMethods).where(eq(paymentMethods.id, id)).returning({ id: paymentMethods.id });
  return rows.length > 0;
}
