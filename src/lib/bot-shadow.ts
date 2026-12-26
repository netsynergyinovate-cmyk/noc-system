// Batch 27 fondasi dedupe + shadow bot (0 endpoint publik baru).
// Flag literal "1" fail-closed: GO_BOT_DEDUPE app-saja, GO_BOT_SHADOW
// app+backend. Modul murni tanpa server-only agar bisa dites Node langsung;
// pemanggil (bot.service) membaca process.env literal.
import { createHash } from "node:crypto";

export function botFlagEnabled(value: string | undefined): boolean {
  return value === "1";
}

/** Kunci dedupe: hash saja, nol nomor/id mentah tersimpan (PII minimal). */
export function dedupeHash(phone: string, messageId: string): string {
  return createHash("sha256").update(`${phone}\0${messageId}`).digest("hex");
}

export const BOT_SHADOW_PATH = "/internal/bot/shadow";
export const BOT_SHADOW_CAP_BYTES = 64 * 1024;
export const BOT_SHADOW_TIMEOUT_MS = 2000;

// State tempat pelanggan mengetik sandi WiFi polos: pesan state ini TIDAK
// di-tap sama sekali (lebih ketat dari redaksi; sandi tidak menyeberang ke
// backend/log shadow). Cakupan shadow hidup mengecualikan 2 state ini;
// korpus fixture tetap menutup engine-nya (Q6).
export const BOT_SECRET_STATES = new Set(["wifi_pass", "wifi_confirm"]);

/**
 * Hanya Authorization api-key gateway (`Bearer noc_…`, persis jalur api-key
 * src/lib/api.ts) yang boleh diteruskan ke shadow. Bearer sesi JWT admin /
 * header karangan pada sesi cookie tidak men-tap.
 */
export function isApiKeyAuthorization(value: string | null | undefined): boolean {
  return typeof value === "string" && /^Bearer noc_\S+$/.test(value);
}

/**
 * Target tap shadow atau null (tidak tap). Fail-closed semua syarat:
 * flag literal "1", Authorization api-key, BACKEND_INTERNAL_URL eksplisit
 * terisi (pemanggil membaca process.env apa adanya — kosong = tidak tap,
 * TIDAK jatuh ke BACKEND_URL publik/browser), dan sesi pra-keputusan
 * bukan state rahasia sandi WiFi.
 */
export function botShadowTapTarget(opts: {
  flag: string | undefined;
  authorization: string | null | undefined;
  internalUrl: string | undefined;
  sessionState: string;
}): string | null {
  if (!botFlagEnabled(opts.flag)) return null;
  if (!isApiKeyAuthorization(opts.authorization)) return null;
  const base = opts.internalUrl?.trim();
  if (!base) return null;
  if (BOT_SECRET_STATES.has(opts.sessionState)) return null;
  return base;
}

export interface BotShadowTap {
  baseUrl: string;
  authorization: string;
  payload: unknown;
  fetchImpl?: typeof fetch;
  timeoutMs?: number;
}

/**
 * Kirim salinan shadow fire-and-forget: tanpa retry, kegagalan/timeout/404
 * ditelan (false), tidak pernah melempar ke jalur pelanggan. Payload di atas
 * cap dilewati. Prefix path baseUrl dipertahankan (pola buildGoUrl).
 * Log hanya hash pendek, nol nomor/teks/id.
 */
export async function sendBotShadow(tap: BotShadowTap): Promise<boolean> {
  try {
    const body = JSON.stringify(tap.payload);
    if (new TextEncoder().encode(body).length > BOT_SHADOW_CAP_BYTES) return false;
    const url = `${tap.baseUrl.replace(/\/+$/, "")}${BOT_SHADOW_PATH}`;
    const res = await (tap.fetchImpl ?? fetch)(url, {
      method: "POST",
      headers: { "content-type": "application/json", authorization: tap.authorization },
      body,
      signal: AbortSignal.timeout(tap.timeoutMs ?? BOT_SHADOW_TIMEOUT_MS),
      redirect: "error",
    });
    await res.body?.cancel().catch(() => undefined);
    return res.ok;
  } catch {
    return false;
  }
}
