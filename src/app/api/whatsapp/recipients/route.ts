import {
  ApiError,
  readJson,
  withApiPermission,
  withApiSession,
} from "@/lib/api";
import {
  createRecipient,
  listRecipients,
  RecipientError,
} from "@/services/whatsapp.service";
import { createRecipientSchema } from "@/validators/whatsapp";


import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 30: sisipan GET saja; POST grup recipients.
  if (goFlag("whatsapp-read"))
    return proxyGo(request, "whatsapp-read", "/api/whatsapp/recipients");
  return withApiSession(request, async () =>
    Response.json({ data: await listRecipients() }),
  );
}

export function POST(request: Request) {
  // Batch 30: sisipan POST saja; GET grup baca utuh.
  if (goFlag("whatsapp-recipients"))
    return proxyGo(request, "whatsapp-recipients", "/api/whatsapp/recipients");
  return withApiPermission(request, { threshold: ["manage"] }, async () => {
    const input = createRecipientSchema.parse(await readJson(request));
    try {
      return Response.json(
        { data: await createRecipient(input) },
        { status: 201 },
      );
    } catch (error) {
      if (error instanceof RecipientError)
        throw new ApiError(error.status, "VALIDATION_ERROR", error.message);
      throw error;
    }
  });
}
