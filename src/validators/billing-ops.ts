import { z } from "zod";

export const runsnetSettingsSchema = z
  .object({
    url: z.string().trim().url().max(200).refine((u) => /^https?:\/\//i.test(u), "URL harus http(s)"),
    username: z.string().trim().min(1).max(120),
    password: z.string().max(200).optional().transform((v) => v || null), // kosong = tetap
    target: z.string().trim().regex(/^[A-Za-z0-9_-]{1,40}$/, "ID target hanya huruf/angka"),
  })
  .strict();

export type RunsnetSettingsInput = z.infer<typeof runsnetSettingsSchema>;
