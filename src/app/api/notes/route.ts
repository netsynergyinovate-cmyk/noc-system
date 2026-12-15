import { readJson, withApiSession } from "@/lib/api";
import { goFlag, proxyGo } from "@/lib/go-proxy";
import { createNote, listNotes } from "@/services/notes.service";
import { createNoteSchema, listNotesSchema } from "@/validators/notes";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("notes")) return proxyGo(request, "notes", "/api/notes");
  return withApiSession(request, async (session) => {
    const query = listNotesSchema.parse(
      Object.fromEntries(new URL(request.url).searchParams),
    );
    return Response.json(await listNotes(session.user.id, query));
  });
}

export function POST(request: Request) {
  if (goFlag("notes")) return proxyGo(request, "notes", "/api/notes");
  return withApiSession(request, async (session) => {
    const input = createNoteSchema.parse(await readJson(request));
    const note = await createNote(session.user.id, input);
    return Response.json(
      { data: note },
      { status: 201, headers: { Location: `/api/notes/${note.id}` } },
    );
  });
}
