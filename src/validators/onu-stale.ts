import { z } from "zod";
import { DEFAULT_STALE_OFFLINE_DAYS } from "@/lib/dashboard/onu-stale";

// Batas "tidak aktif": ONU offline sekian hari atau lebih.
export const staleOfflineDaysSchema = z.coerce
  .number()
  .int()
  .min(1)
  .max(365)
  .default(DEFAULT_STALE_OFFLINE_DAYS);

export const unbindStaleOnuSchema = z
  .object({ offlineDays: staleOfflineDaysSchema })
  .strict();
