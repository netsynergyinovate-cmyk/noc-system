import { z } from "zod";
import { paymentMethodKinds } from "@/db/schema/payment-methods";

const optional = (max: number) =>
  z.string().trim().max(max).optional().transform((v) => v || null);

export const createPaymentMethodSchema = z
  .object({
    kind: z.enum(paymentMethodKinds),
    name: z.string().trim().min(1).max(40),
    accountNumber: optional(40),
    accountName: optional(60),
  })
  .strict();

export const paymentMethodIdSchema = z.string().uuid();

export type CreatePaymentMethodInput = z.infer<typeof createPaymentMethodSchema>;
