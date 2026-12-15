import { ApiError, withApiPermission } from "@/lib/api";
import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { deleteAnyNote } from "@/services/notes.service";
import { noteIdSchema } from "@/validators/notes";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Deletes another account's note. The Origin check in withApiSession still
// applies, so a permitted role cannot be used from a cross-site request.
export async function DELETE(request: Request, context: Context) {
  if (goFlag("notes"))
    return proxyGo(
      request,
      "notes",
      `/api/admin/notes/${encodeGoPathSegment((await context.params).id)}`,
    );
  return withApiPermission(request, { notes: ["delete-any"] }, async () => {
    const id = noteIdSchema.parse((await context.params).id);
    if (!(await deleteAnyNote(id)))
      throw new ApiError(404, "NOT_FOUND", "Note not found.");
    return new Response(null, { status: 204 });
  });
}
