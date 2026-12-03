import { sql } from "drizzle-orm";
import { customers } from "@/db/schema";

// Nomor WhatsApp terdaftar (bot_phones) milik pelanggan, nomor utama dulu. Satu sumber
// untuk semua API pelanggan agar bot, Hermes, dan aplikasi luar membaca nomor yang sama.
export const customerPhonesSql = sql<string[]>`coalesce((select array_agg(bp.phone order by bp.role = 'member', bp.created_at) from bot_phones bp where bp.customer_id = ${customers.id}), '{}')`;
