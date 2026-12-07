// Mesin aturan bot WhatsApp pelanggan (PRD "bot pelanggan.md", Layer 1-4).
// Murni: semua I/O lewat `deps`, supaya alur percakapan bisa diuji tanpa DB/GenieACS.
// Pesan rutin dijawab di sini (singkat, pasti). Pesan yang tidak dikenali atau panjang/rumit
// diteruskan ke model Hermes (action "llm") beserta konteks data pengirim itu sendiri.

import { normalizePhone } from "../dashboard/whatsapp.ts";
import {
  ONU_OPTICAL_CRITICAL_DBM,
  ONU_OPTICAL_WARNING_DBM,
} from "../dashboard/onu-trouble-classifier.ts";

export const SESSION_TIMEOUT_MS = 15 * 60_000;
// Permintaan akses nomor ke-2/3 menunggu IZINKAN dari nomor utama selama ini.
export const REQUEST_TIMEOUT_MS = 24 * 60 * 60_000;
export const PAUSE_MS = 60 * 60_000;
// Petugas membalas langsung dari HP bot: bot diam, lalu aktif lagi bila petugas tidak membalas 5 menit (bergeser tiap balasan).
export const OWNER_PAUSE_MS = 5 * 60_000;
// Salah ID pelanggan berulang = kemungkinan menebak-nebak ID: kunci pendaftaran sementara.
export const ID_LOCK_MS = 30 * 60_000;
export const MAX_ID_FAILS = 3;
export const MAX_PHONES = 3;
// Lebih dari ini dianggap pertanyaan "rumit": biar model yang menjawab dengan konteks lengkap.
export const LONG_MESSAGE_WORDS = 15;

export type Sender =
  | { kind: "guest" }
  | { kind: "customer"; customerId: string; role: "primary" | "member" };

/** Satu pesan di riwayat: u = pelanggan, b = bot/model, a = petugas (balasan manual). */
export interface Turn {
  r: "u" | "b" | "a";
  t: string;
  at: string;
}
export const HISTORY_MAX = 12;
// Kunci sesi percakapan 15 menit: bila tidak ada respon dari pelanggan > 15 menit,
// sesi dianggap selesai (off) dan percakapan berikutnya mulai dengan konteks baru.
export const HISTORY_TTL_MS = 15 * 60_000;
const HISTORY_TEXT_MAX = 500;

/** Riwayat sesi aktif (kunci sesi 15 menit sejak interaksi terakhir, maks 12 pesan). Lewat 15 menit = sesi off (konteks baru). */
export function recentHistory(history: Turn[] | undefined, now: Date): Turn[] {
  const list = history ?? [];
  if (!list.length) return [];
  const lastAt = new Date(list[list.length - 1].at).getTime();
  if (Number.isNaN(lastAt) || now.getTime() - lastAt > HISTORY_TTL_MS) return [];
  return list.slice(-HISTORY_MAX);
}

export function appendHistory(history: Turn[] | undefined, turns: Omit<Turn, "at">[], now: Date): Turn[] {
  const base = recentHistory(history, now);
  const at = now.toISOString();
  const added = turns.filter((t) => t.t.trim()).map((t) => ({ ...t, t: t.t.slice(0, HISTORY_TEXT_MAX), at }));
  return [...base, ...added].slice(-HISTORY_MAX);
}

export interface BotSession {
  history?: Turn[];
  state: string;
  data: Record<string, string>;
  pinFailed: number; // jumlah salah ID pelanggan (nama kolom lama)
  pinLockedUntil: Date | null;
  pausedUntil: Date | null;
  updatedAt: Date;
}

export const idleSession = (now: Date): BotSession => ({
  state: "idle",
  data: {},
  pinFailed: 0,
  pinLockedUntil: null,
  pausedUntil: null,
  updatedAt: now,
});

export interface Invoice {
  periode: string | null;
  dueDate: string | null;
  remaining: number;
}

export interface CustomerFacts {
  name: string;
  code: string; // ID pelanggan = username PPPoE tanpa @domain (sama dengan ID RunsNet)
  isOnline: boolean;
  opticalDbm: number | null;
  isolir: boolean;
  updatedAt: Date | null;
  unpaid: Invoice[];
  // Bukti transfer terakhir (24 jam): foto yang sudah diterima tidak boleh diminta ulang / dibilang belum masuk.
  lastProof?: { at: Date; amount: number | null; note: string } | null;
  // Diisi hanya untuk jawaban model (data modem & pemakaian milik pengirim sendiri).
  ont?: OntInfo | string;
  usage?: UsageInfo;
}

/** Perangkat yang sedang tersambung ke modem pelanggan. */
export interface OntHost {
  name: string;
  ip: string;
  wifi: boolean;
}

/** Rincian modem (ONT) pelanggan dari GenieACS, tanpa sandi atau data ACS. */
export interface OntInfo {
  model: string;
  firmware: string;
  serial: string;
  uptimeSeconds: number | null;
  lastInform: string | null; // ISO, laporan terakhir modem ke ACS
  fresh: boolean; // true = baru dibaca ulang dari modem barusan
  wanStatus: string;
  wanIp: string;
  rxDbm: number | null;
  txDbm: number | null;
  temperatureC: number | null;
  cpuPercent: number | null;
  wlans: { ssid: string; clients: number; enabled: boolean }[];
  lan: { up: number; total: number };
  hosts: OntHost[];
}

export interface ByteUse {
  download: number;
  upload: number;
}

/** Pemakaian dari arsip trafik 5 menitan + laju saat ini dari queue router. */
export interface UsageInfo {
  today: ByteUse;
  last7d: ByteUse;
  thisMonth: ByteUse;
  since: number | null; // detik epoch data tertua; null = belum ada arsip
  live: { downloadBps: number; uploadBps: number; maxDownloadBps: number; maxUploadBps: number } | null;
  liveError: boolean; // router tidak bisa dibaca (beda dengan sesi tidak aktif)
}

export type PhoneChange =
  | { ok: true; role: "primary" | "member"; primaryPhone: string | null }
  | { ok: false; reason: "full" | "taken" };

export interface BotDeps {
  facts(customerId: string): Promise<CustomerFacts | null>;
  findCustomer(code: string): Promise<{ id: string; name: string } | null>;
  // Pelanggan yang sedang diminta aksesnya oleh `phone` (state bind_wait), atau null.
  pendingRequest(phone: string): Promise<string | null>;
  clearRequest(phone: string): Promise<void>;
  addPhone(customerId: string, phone: string): Promise<PhoneChange>;
  listPhones(
    customerId: string,
  ): Promise<{ phone: string; role: "primary" | "member" }[]>;
  removePhone(
    customerId: string,
    phone: string,
  ): Promise<"ok" | "primary" | "notfound">;
  changeWifi(
    customerId: string,
    ssid: string | null,
    password: string,
  ): Promise<string>;
  reboot(customerId: string): Promise<string>;
  // string = alasan sopan bila modem tidak bisa dibaca. fresh = minta modem melapor ulang dulu.
  ont(customerId: string, fresh: boolean): Promise<OntInfo | string>;
  usage(customerId: string, live: boolean): Promise<UsageInfo>;
  // Nomor belum terdaftar yang mengirim bukti transfer menjawab nama pendaftaran WiFi (state proof_name).
  proofName(phone: string, text: string, claimId: string, tries: number): Promise<{ text: string; adminNotice?: string; done: boolean }>;
  hash(value: string): string;
  config: { brand: string; paymentInfo: string; packageInfo: string };
}

export interface BotInput {
  phone: string;
  text: string;
  name?: string;
  fromOwner?: boolean; // admin membalas manual dari HP/WA Web (FR-09)
  sender: Sender;
  session: BotSession;
  now: Date;
}

export interface BotResult {
  action: "reply" | "mute" | "llm";
  text?: string; // balasan, atau prompt untuk model bila action = "llm"
  fallback?: string; // action = "llm": balasan sesuai topik bila model gagal menjawab
  adminNotice?: string;
  notify?: { phone: string; text: string }[];
  session: BotSession;
}

type Intent =
  | "bill"
  | "outage"
  | "wifi"
  | "reboot"
  | "package"
  | "register"
  | "menu"
  | "human"
  | "cancel"
  | "relocate"
  | "upgrade"
  | "tempo"
  | "paid"
  | "thanks"
  | "ont"
  | "devices"
  | "usage";

// Permintaan yang butuh tindak lanjut petugas: tetap ditangani rule (dicatat & diteruskan) walau
// ditanyakan dengan kalimat tanya ("bagaimana kalau saya mau pindah rumah?").
const ACTION_INTENTS: Intent[] = ["human", "cancel", "relocate", "upgrade", "tempo", "paid"];
// Data modem/pemakaian dijawab rule walau ditanyakan dengan kalimat tanya: datanya sudah lengkap, model tidak perlu.
const DATA_INTENTS: Intent[] = ["ont", "devices", "usage"];

// Kamus sinonim berbobot (Layer 2). Frasa dicocokkan per kata utuh setelah normalisasi.
const DICTIONARY: Record<Intent, [string, number][]> = {
  bill: [
    ["tagihan", 3], ["tagian", 3], ["bayar", 2], ["pembayaran", 2], ["bill", 2],
    ["tunggakan", 3], ["invoice", 2], ["rekening", 1], ["berapa bayar", 3],
    ["jatuh tempo", 2], ["lunas", 2], ["isolir", 2], ["diblokir", 2],
  ],
  outage: [
    ["gangguan", 3], ["los", 3], ["merah", 2], ["kedip", 1], ["putus", 2],
    ["mati", 2], ["tidak ada internet", 3], ["gak ada internet", 3],
    ["ga ada internet", 3], ["no internet", 3], ["tidak konek", 3],
    ["gak konek", 3], ["ga konek", 3], ["lemot", 2], ["lelet", 2], ["lambat", 2],
    ["offline", 2], ["error", 1], ["trouble", 2], ["putus", 1],
    // Kerusakan fisik: "kabelnya kena eksavator" itu gangguan, bukan urusan ganti WiFi.
    ["kabel", 2], ["kabelnya", 2], ["tiang", 2], ["tiangnya", 2], ["eksavator", 3], ["ekskavator", 3],
    ["excavator", 3], ["beko", 3], ["ranting", 2], ["pohon", 2], ["roboh", 2], ["tumbang", 2], ["patah", 2], ["terbakar", 2], ["tersambar", 2],
  ],
  wifi: [
    ["wifi", 1], ["ganti password", 3], ["ganti pw", 3], ["ubah password", 3],
    ["ganti sandi", 3], ["sandi wifi", 3], ["password wifi", 3],
    ["pasword", 2], ["password", 2], ["sandi", 2], ["pw", 1], ["ssid", 3],
    ["nama wifi", 3], ["ganti wifi", 3], ["ubah wifi", 3], ["ganti nama", 2],
  ],
  reboot: [
    ["restart", 3], ["reboot", 3], ["hidupkan ulang", 3], ["nyalakan ulang", 3],
    ["reset modem", 2], ["matiin modem", 2], ["restart modem", 3],
  ],
  package: [
    ["paket", 2], ["harga", 2], ["tarif", 2], ["promo", 2], ["mbps", 2],
    ["biaya pasang", 3], ["biaya", 1], ["kecepatan", 1],
  ],
  register: [
    ["pasang baru", 3], ["pasang wifi", 3], ["mau pasang", 3], ["langganan", 2],
    ["berlangganan", 2], ["pemasangan", 3], ["pasang", 2],
  ],
  menu: [
    ["menu", 3], ["halo", 1], ["haloo", 1], ["hallo", 1], ["hlo", 1], ["helo", 1], ["hai", 1], ["hi", 1], ["hello", 1],
    ["selamat pagi", 2], ["selamat siang", 2], ["selamat sore", 2], ["selamat malam", 2],
    ["pagi", 1], ["pgi", 1], ["siang", 1], ["siank", 1], ["sore", 1], ["sre", 1], ["malam", 1], ["mlm", 1], ["permisi", 1],
    ["assalamualaikum", 1], ["asslm", 1], ["p", 1], ["min", 1], ["bantuan", 2], ["help", 2],
  ],
  human: [
    ["admin", 3], ["cs", 3], ["operator", 3], ["manusia", 3], ["orang asli", 3],
    ["customer service", 3], ["petugas", 3],
  ],
  cancel: [
    ["berhenti langganan", 5], ["berhenti berlangganan", 5], ["putus langganan", 5], ["ingin putus", 5],
    ["mau putus", 5], ["minta putus", 5], ["stop langganan", 5], ["cabut wifi", 5], ["cabut langganan", 5],
    ["tidak mau langganan", 5], ["gak mau langganan", 5], ["putus kontrak", 5], ["unsubscribe", 5],
    ["berhenti", 2],
  ],
  relocate: [
    ["pindah rumah", 5], ["pindah alamat", 5], ["pindah lokasi", 5], ["pindah titik", 5],
    ["geser modem", 5], ["pindah modem", 5], ["relokasi", 5], ["cabut pasang", 5],
  ],
  upgrade: [
    ["naik paket", 5], ["upgrade", 5], ["upgrade paket", 5], ["tambah kecepatan", 5], ["tambah mbps", 5],
    ["turun paket", 5], ["downgrade", 5], ["ganti paket", 5], ["pindah paket", 5],
  ],
  tempo: [
    ["minta tempo", 5], ["tempo bayar", 5], ["kasih tempo", 5], ["janji bayar", 5], ["tunda bayar", 5],
    ["minta waktu", 5], ["bayar nanti", 5], ["tanggal tua", 5], ["buka dulu", 5], ["minta keringanan", 5],
  ],
  paid: [
    ["sudah bayar", 5], ["udah bayar", 5], ["sudah transfer", 5], ["udah transfer", 5], ["bukti transfer", 5],
    ["bukti bayar", 5], ["konfirmasi pembayaran", 5], ["konfirmasi bayar", 5], ["sudah lunas", 5],
    // "TF wifi bln Desember" = sudah transfer, bukan soal WiFi.
    ["tf", 3], ["sudah tf", 5], ["udah tf", 5], ["barusan tf", 5],
  ],
  ont: [
    ["info modem", 5], ["detail modem", 5], ["status modem", 4], ["cek modem", 4], ["data modem", 4],
    ["info ont", 5], ["detail ont", 5], ["ont", 3], ["redaman", 3], ["suhu modem", 4], ["uptime", 3],
    ["ip modem", 4], ["ip saya", 3], ["firmware", 3], ["tipe modem", 4], ["merk modem", 4], ["sinyal fiber", 3],
  ],
  devices: [
    ["perangkat terhubung", 5], ["yang terhubung", 4], ["yang konek", 4], ["yang nyambung", 4],
    ["siapa yang pakai", 4], ["siapa saja yang", 4], ["berapa hp", 4], ["berapa perangkat", 4],
    ["berapa orang", 3], ["numpang", 4], ["maling wifi", 5], ["nyolong", 4], ["blokir", 5], ["kick", 4], ["device", 3], ["perangkat", 2],
  ],
  usage: [
    ["pemakaian", 4], ["penggunaan", 3], ["kuota", 4], ["trafik", 4], ["traffic", 4], ["berapa gb", 5],
    ["gb", 2], ["data terpakai", 5], ["speed sekarang", 4], ["kecepatan sekarang", 4], ["bandwidth", 3],
    ["pemakaian data", 5], ["download", 2], ["upload", 2],
  ],
  thanks: [
    ["terima kasih", 3], ["terimakasih", 3], ["makasih", 3], ["thanks", 3], ["thank you", 3],
    ["tq", 2], ["trims", 3], ["mksh", 3],
  ],
};

export function normalizeText(text: string): string {
  return ` ${text.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ").trim()} `;
}

export function detectIntent(text: string): Intent | null {
  const t = normalizeText(text);
  let best: Intent | null = null;
  let bestScore = 0;
  for (const [intent, phrases] of Object.entries(DICTIONARY) as [
    Intent,
    [string, number][],
  ][]) {
    let score = 0;
    for (const [phrase, weight] of phrases)
      if (t.includes(` ${phrase} `)) score += weight;
    if (score > bestScore) {
      best = intent;
      bestScore = score;
    }
  }
  return best;
}

const wordCount = (s: string) => s.trim().split(/\s+/).filter(Boolean).length;
const rupiah = (n: number) => `Rp${Math.round(n).toLocaleString("id-ID")}`;

// Kata tanya "kenapa/bagaimana/…": pelanggan minta penjelasan, bukan sekadar data. Model yang menjawab
// (dengan data akunnya), bukan template — mis. "kenapa tagihan saya dua bulan?".
const HARD_QUESTION = / (kenapa|knp|mengapa|kok|gimana|gmn|bagaimana|apakah|kapan|penyebab|sebabnya|maksudnya|bisakah|bolehkah) /;

/** Pertanyaan yang lebih baik dijawab model: panjang, atau kalimat tanya penjelasan (>= 4 kata). */
export function isHardQuestion(text: string): boolean {
  const words = wordCount(text);
  return words > LONG_MESSAGE_WORDS || (words >= 4 && HARD_QUESTION.test(normalizeText(text)));
}

/** Sapaan menurut jam WIB (UTC+7). */
export function greeting(now: Date): string {
  const h = (now.getUTCHours() + 7) % 24;
  if (h >= 4 && h < 11) return "Selamat pagi";
  if (h >= 11 && h < 15) return "Selamat siang";
  if (h >= 15 && h < 18) return "Selamat sore";
  return "Selamat malam";
}

// Sapaan sopan & santun tanpa "Halo" berulang: hanya dipakai bila pelanggan menyapa di awal sesi baru.
type Slot = "pagi" | "siang" | "sore" | "malam";
const OPENERS: Record<Slot, string[]> = {
  pagi: [
    "Selamat pagi, {k} 🙏",
    "Selamat pagi, {k}. Semoga aktivitas hari ini berjalan lancar 🙏",
    "Selamat pagi, {k}. Terima kasih telah menghubungi kami 🙏",
  ],
  siang: [
    "Selamat siang, {k} 🙏",
    "Selamat siang, {k}. Semoga aktivitas hari ini berjalan lancar 🙏",
    "Selamat siang, {k}. Terima kasih telah menghubungi kami 🙏",
  ],
  sore: [
    "Selamat sore, {k} 🙏",
    "Selamat sore, {k}. Semoga hari ini menyenangkan 🙏",
    "Selamat sore, {k}. Terima kasih telah menghubungi kami 🙏",
  ],
  malam: [
    "Selamat malam, {k} 🙏",
    "Selamat malam, {k}. Semoga waktu istirahatnya tenang 🙏",
    "Selamat malam, {k}. Terima kasih telah menghubungi kami 🙏",
  ],
};
// Pelanggan yang kembali menyapa di sesi yang sama (tanpa tanda tanya agar balasan "ok" tetap senyap).
const AGAIN = [
  "Selamat {w} lagi, {k} 🙏 Silakan sampaikan keperluannya.",
  "Selamat {w}, {k} 🙏 Senang bisa membantu lagi.",
];
const CLOSINGS = [
  "Terima kasih telah menggunakan layanan kami 🙏",
  "Silakan kabari kembali bila ada yang perlu dibantu 🙏",
];

/** Angka acak yang stabil per nomor per jam WIB (FNV-1a). */
export function seedOf(phone: string, now: Date): number {
  let h = 2166136261;
  for (const c of `${phone}|${Math.floor((now.getTime() + 7 * 3600_000) / 3600_000)}`) h = Math.imul(h ^ c.charCodeAt(0), 16777619);
  return h >>> 0;
}

/** Sapaan pembuka yang sopan dan santun menurut jam WIB. */
export function opener(now: Date, seed: number, name?: string, again = false): string {
  const w = greeting(now).slice(8).toLowerCase() as Slot;
  const pool = again ? AGAIN : OPENERS[w];
  const k = name ? `Kak ${name}` : "Bapak/Ibu";
  const base = pool[seed % pool.length].replace("{k}", k).replace("{w}", w);
  const wibDay = new Date(now.getTime() + 7 * 3600_000).getUTCDay();
  const dayNote =
    !again && (seed >>> 16) % 3 === 0
      ? wibDay === 5
        ? ". Jumat berkah"
        : wibDay === 0 || wibDay === 6
          ? ". Selamat berakhir pekan"
          : ""
      : "";
  return dayNote ? base.replace(" 🙏", `${dayNote} 🙏`) : base;
}

export const closing = (seed: number) => `\n\n${CLOSINGS[(seed >>> 8) % CLOSINGS.length]}`;

// Menu bernomor: rapi, ringkas, mudah dibaca di layar HP.
const CUSTOMER_MENU: [string, string, string][] = [
  ["1️⃣ 🧾 *Tagihan*", "cek & rekening bayar", "tagihan"],
  ["2️⃣ 📡 *Gangguan*", "cek koneksi & lapor", "gangguan"],
  ["3️⃣ 📶 *WiFi*", "ganti nama / sandi", "wifi"],
  ["4️⃣ 🔄 *Restart*", "restart modem", "restart"],
  ["5️⃣ 📟 *Info modem*", "status, sinyal, IP", "info modem"],
  ["6️⃣ 📱 *Perangkat*", "cek yang terhubung", "perangkat terhubung"],
  ["7️⃣ 📊 *Pemakaian*", "trafik & data", "pemakaian"],
  ["8️⃣ 👨‍👩‍👧 *Kelola nomor*", "HP keluarga", "list nomor"],
];
const GUEST_MENU: [string, string, string][] = [
  ["1️⃣ 📦 *Paket internet*", "harga & kecepatan", "paket"],
  ["2️⃣ 🏠 *Pasang baru*", "daftar pemasangan", "pasang baru"],
  ["3️⃣ 🔗 *Daftar nomor*", "hubungkan nomor pelanggan", "daftar nomor"],
];

function menuItems(sender: Sender) {
  if (sender.kind === "guest") return GUEST_MENU;
  return sender.role === "primary" ? CUSTOMER_MENU : CUSTOMER_MENU.slice(0, -1);
}

/** Angka dari menu -> kata kuncinya, atau null. */
function menuPick(sender: Sender, cmd: string): string | null {
  if (!/^[1-9]$/.test(cmd)) return null;
  return menuItems(sender)[Number(cmd) - 1]?.[2] ?? null;
}

export function opticalLevel(dbm: number | null): "normal" | "lemah" | "kritis" | null {
  if (dbm === null || !Number.isFinite(dbm)) return null;
  if (dbm < ONU_OPTICAL_CRITICAL_DBM) return "kritis";
  if (dbm < ONU_OPTICAL_WARNING_DBM) return "lemah";
  return "normal";
}

export function formatBill(f: CustomerFacts, paymentInfo: string): string {
  const who = `👤 ${f.name} · ID ${f.code}`;
  if (f.unpaid.length === 0)
    return `✅ *Tagihan Lunas*\n${who}\n\nTidak ada tagihan yang belum dibayar. Terima kasih telah membayar tepat waktu 🙏`;
  const total = f.unpaid.reduce((s, i) => s + i.remaining, 0);
  const lines = f.unpaid
    .slice(0, 6)
    .map((i) => `• ${i.periode ?? "-"} — *${rupiah(i.remaining)}*${i.dueDate ? `\n   📅 jatuh tempo ${i.dueDate}` : ""}`);
  return [
    `🧾 *Tagihan Internet*\n${who}\n`,
    ...lines,
    "──────────",
    `💰 *Total: ${rupiah(total)}*`,
    f.isolir ? "\n⚠️ Layanan sedang terisolir dan aktif lagi otomatis setelah pembayaran tercatat." : "",
    paymentInfo ? `\n💳 *Cara bayar*\n${paymentInfo}` : "",
    "\n_Ada pertanyaan soal tagihan? Silakan tulis di sini 🙏_",
  ]
    .filter(Boolean)
    .join("\n");
}

export function formatOutage(f: CustomerFacts): { text: string; notice?: string } {
  const level = opticalLevel(f.opticalDbm);
  const dbm = f.opticalDbm === null ? "" : ` (${f.opticalDbm.toFixed(1)} dBm)`;
  const head = [
    "📡 *Cek Koneksi Internet*",
    f.isOnline ? "🟢 Modem: *Online*" : "🔴 Modem: *Offline*",
    f.opticalDbm === null ? "" : `${level === "normal" ? "📶" : "⚠️"} Sinyal fiber: ${f.opticalDbm.toFixed(1)} dBm (${level})`,
  ]
    .filter(Boolean)
    .join("\n");
  const out = (body: string, notice?: string) => ({ text: `${head}\n\n${body}`, notice });
  if (f.isolir)
    return out("⛔ Internet Kakak sedang *terisolir* karena ada tagihan yang belum dibayar. Balas *1* atau ketik *TAGIHAN* untuk melihat rinciannya.");
  if (!f.isOnline) {
    const critical = level === "kritis";
    return out(
      critical
        ? "Sinyal fibernya sangat lemah, kemungkinan ada kabel yang bermasalah. 🔧 Laporan sudah kami teruskan ke *teknisi*, mohon ditunggu ya, Kak. 🙏"
        : "Coba cek dulu ya, Kak:\n1. Pastikan modem menyala dan adaptornya terpasang 🔌\n2. Lihat lampu *LOS*: kalau merah, kabel fiber bermasalah\n\n🔧 Laporan Kakak sudah kami teruskan ke *teknisi*. Kalau modem sudah menyala lagi, internet akan normal sendiri.",
      `Gangguan dilaporkan pelanggan ${f.name} (${f.code}): modem offline${dbm}${critical ? ", redaman KRITIS" : ""}.`,
    );
  }
  if (level === "kritis")
    return out(
      "Modem online, tapi sinyal fibernya sangat lemah sehingga bisa putus-putus. 🔧 Kami teruskan ke *teknisi* untuk dicek ya, Kak.",
      `Pelanggan ${f.name} (${f.code}) mengeluh, redaman KRITIS${dbm}.`,
    );
  if (level === "lemah")
    return out("Sinyal fiber agak lemah. Pastikan kabel fiber kuning tidak tertekuk ya, Kak. Kalau masih lambat, balas *4* untuk restart modem, atau ceritakan kendalanya. 🙏");
  return out("Koneksi Kakak terpantau *normal* ✅\nKalau masih terasa lambat, balas *4* untuk restart modem, atau ceritakan kendalanya (mis. lambat di HP/laptop, jam berapa) biar kami bantu cek. 😊");
}

const gb = (n: number) =>
  n >= 1e9 ? `${(n / 1e9).toLocaleString("id-ID", { maximumFractionDigits: 1 })} GB` : `${Math.round(n / 1e6).toLocaleString("id-ID")} MB`;
const mbps = (bps: number) => `${(bps / 1e6).toLocaleString("id-ID", { maximumFractionDigits: 1 })} Mbps`;

/** "3 hari 4 jam" / "2 jam 5 menit" / "7 menit". */
export function duration(seconds: number): string {
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d) return `${d} hari${h ? ` ${h} jam` : ""}`;
  if (h) return `${h} jam${m ? ` ${m} menit` : ""}`;
  return `${m} menit`;
}

/** Jam WIB "14.05 WIB, 03/12". */
export function wibTime(iso: string): string {
  const t = new Date(new Date(iso).getTime() + 7 * 3600_000);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(t.getUTCHours())}.${p(t.getUTCMinutes())} WIB, ${p(t.getUTCDate())}/${p(t.getUTCMonth() + 1)}`;
}

const ONT_MISSING = (why: string) =>
  `🙏 Mohon maaf, Kak, data modem belum bisa kami tampilkan saat ini: ${why}\nKetik *ADMIN* kalau ingin dibantu petugas ya.`;

export function formatOnt(f: CustomerFacts, o: OntInfo): string {
  const level = opticalLevel(o.rxDbm);
  const wifi = o.wlans.filter((w) => w.enabled && w.ssid);
  return [
    `📟 *Info Modem Kakak*\n👤 ${f.name} · ID ${f.code}\n`,
    `${f.isOnline ? "🟢 Status: *Online*" : "🔴 Status: *Offline*"}${o.uptimeSeconds !== null ? ` · menyala ${duration(o.uptimeSeconds)}` : ""}`,
    o.model ? `🏷️ Modem: ${o.model}${o.firmware ? ` (firmware ${o.firmware})` : ""}` : "",
    o.serial ? `🔢 SN: ${o.serial}` : "",
    o.wanStatus || o.wanIp ? `🌐 Internet: ${o.wanStatus || "-"}${o.wanIp ? ` · IP ${o.wanIp}` : ""}` : "",
    o.rxDbm !== null
      ? `${level === "normal" ? "💡" : "⚠️"} Sinyal fiber: ${o.rxDbm.toFixed(1)} dBm (${level})${o.txDbm !== null ? ` · kirim ${o.txDbm.toFixed(1)} dBm` : ""}`
      : "",
    o.temperatureC !== null ? `🌡️ Suhu modem: ${Math.round(o.temperatureC)}°C` : "",
    o.cpuPercent !== null ? `⚙️ Beban CPU: ${Math.round(o.cpuPercent)}%` : "",
    wifi.length ? `📶 WiFi: ${wifi.map((w) => `*${w.ssid}* (${w.clients} perangkat)`).join(", ")}` : "",
    o.lan.total ? `🔌 Port LAN terpakai: ${o.lan.up} dari ${o.lan.total}` : "",
    o.lastInform ? `\n🕒 _Data ${o.fresh ? "baru dibaca dari modem" : "laporan terakhir modem"}: ${wibTime(o.lastInform)}_` : "",
    "\nBalas *6* untuk lihat perangkat yang terhubung, *7* untuk pemakaian internet. 😊",
  ]
    .filter(Boolean)
    .join("\n");
}

export function formatDevices(f: CustomerFacts, o: OntInfo, askedBlock: boolean, seed = 0): string {
  const shown = o.hosts.slice(0, 15);
  const lines = shown.map((h, i) => `${i + 1}. ${h.wifi ? "📶" : "🔌"} ${h.name || "Tanpa nama"}${h.ip ? ` · ${h.ip}` : ""}`);
  const more = o.hosts.length > shown.length ? `\n… dan ${o.hosts.length - shown.length} perangkat lain` : "";
  const block = askedBlock
    ? "\n\n🔒 Untuk memutus perangkat yang tidak dikenal, cara paling ampuh adalah *ganti sandi WiFi*: semua perangkat terputus dan hanya yang tahu sandi baru yang bisa tersambung lagi. Balas *3* untuk ganti sandi ya, Kak."
    : "\n\nAda perangkat yang tidak Kakak kenali? Balas *3* untuk ganti sandi WiFi supaya aman. 🔒";
  return o.hosts.length === 0
    ? `📱 *Perangkat Terhubung*\n👤 ${f.name} · ID ${f.code}\n\nSaat ini modem tidak melaporkan perangkat yang tersambung, Kak.${o.lastInform ? `\n🕒 _${wibTime(o.lastInform)}_` : ""}${closing(seed)}`
    : `📱 *Perangkat Terhubung* (${o.hosts.length})\n👤 ${f.name} · ID ${f.code}\n\n${lines.join("\n")}${more}\n\n📶 WiFi · 🔌 kabel LAN${o.lastInform ? `\n🕒 _${o.fresh ? "Baru dibaca dari modem" : "Laporan terakhir modem"}: ${wibTime(o.lastInform)}_` : ""}${block}`;
}

export function formatUsage(f: CustomerFacts, u: UsageInfo, seed = 0): string {
  const row = (label: string, b: ByteUse) => `${label}: ⬇️ ${gb(b.download)} · ⬆️ ${gb(b.upload)}`;
  const live = u.live
    ? `⚡ Saat ini: ⬇️ ${mbps(u.live.downloadBps)} · ⬆️ ${mbps(u.live.uploadBps)}${u.live.maxDownloadBps ? ` (batas paket ${mbps(u.live.maxDownloadBps)})` : ""}`
    : u.liveError
      ? "⚡ Laju saat ini belum bisa dibaca dari router, Kak."
      : "⚡ Saat ini tidak ada sesi internet yang aktif.";
  if (u.since === null)
    return `📊 *Pemakaian Internet*\n👤 ${f.name} · ID ${f.code}\n\n${live}\n\nCatatan pemakaian Kakak belum tersedia di sistem kami. 🙏${closing(seed)}`;
  return [
    `📊 *Pemakaian Internet*\n👤 ${f.name} · ID ${f.code}\n`,
    live,
    "",
    row("📅 Hari ini", u.today),
    row("🗓️ 7 hari terakhir", u.last7d),
    row("📆 Bulan ini", u.thisMonth),
    `\n_Angka pemakaian adalah perkiraan dari catatan trafik tiap 5 menit (sejak ${wibTime(new Date(u.since * 1000).toISOString()).split(", ")[1]})._${closing(seed)}`,
  ].join("\n");
}

// Konteks yang ditempel ke prompt model. Hanya data pengirim sendiri, tanpa sandi/rahasia.
export function llmPrompt(
  text: string,
  sender: Sender,
  f: CustomerFacts | null,
  config: BotDeps["config"],
  history: Turn[] = [],
  reported = false,
): string {
  const ctx: string[] = [];
  if (sender.kind === "customer" && f) {
    const level = opticalLevel(f.opticalDbm);
    const total = f.unpaid.reduce((s, i) => s + i.remaining, 0);
    ctx.push(
      `Pengirim: pelanggan terdaftar (${sender.role === "primary" ? "nomor utama" : "anggota keluarga"})`,
      `Nama: ${f.name}`,
      `ID pelanggan: ${f.code}`,
      `Status layanan: ${f.isolir ? "TERISOLIR (tunggakan)" : "aktif"}`,
      `Modem: ${f.isOnline ? "online" : "offline"}${f.opticalDbm === null ? "" : `, redaman ${f.opticalDbm.toFixed(1)} dBm (${level})`}`,
      `Tagihan belum dibayar: ${f.unpaid.length === 0 ? "tidak ada" : `${rupiah(total)} (${f.unpaid.map((i) => i.periode ?? "-").join(", ")})`}`,
    );
    if (f.lastProof)
      ctx.push(
        `Bukti transfer: foto SUDAH diterima sistem ${wibTime(f.lastProof.at.toISOString())}${f.lastProof.amount ? ` (${rupiah(f.lastProof.amount)})` : ""}. ` +
          `Jangan minta kirim ulang dan jangan bilang fotonya belum masuk. Statusnya: ${f.lastProof.note}`,
      );
    const o = f.ont;
    if (typeof o === "string") ctx.push(`Detail modem: tidak bisa dibaca (${o})`);
    else if (o)
      ctx.push(
        `Detail modem: ${[
          o.model && `model ${o.model}`,
          o.firmware && `firmware ${o.firmware}`,
          o.uptimeSeconds !== null && `menyala ${duration(o.uptimeSeconds)}`,
          o.wanIp && `IP internet ${o.wanIp}`,
          o.rxDbm !== null && `RX ${o.rxDbm.toFixed(1)} dBm`,
          o.txDbm !== null && `TX ${o.txDbm.toFixed(1)} dBm`,
          o.temperatureC !== null && `suhu ${Math.round(o.temperatureC)}°C`,
          o.lastInform && `laporan terakhir ${wibTime(o.lastInform)}`,
        ]
          .filter(Boolean)
          .join(", ")}`,
        `WiFi: ${o.wlans.filter((w) => w.enabled).map((w) => `${w.ssid} (${w.clients} perangkat)`).join(", ") || "-"}`,
        `Perangkat terhubung (${o.hosts.length}): ${o.hosts.slice(0, 15).map((h) => `${h.name || "tanpa nama"} [${h.wifi ? "WiFi" : "LAN"}]`).join(", ") || "-"}`,
      );
    const u = f.usage;
    if (u)
      ctx.push(
        u.since === null
          ? "Pemakaian: belum ada catatan"
          : `Pemakaian (perkiraan): hari ini unduh ${gb(u.today.download)}/unggah ${gb(u.today.upload)}, 7 hari ${gb(u.last7d.download)}/${gb(u.last7d.upload)}, bulan ini ${gb(u.thisMonth.download)}/${gb(u.thisMonth.upload)}`,
      );
  } else {
    ctx.push(
      "Pengirim: nomor belum terhubung ke akun (calon pelanggan, atau pelanggan lama yang belum DAFTAR NOMOR). " +
        "Jangan menyebut data akun apa pun. Tanggapi dulu isi ceritanya sesuai topik dengan empati " +
        "(mis. kabel/tiang tertimpa atau putus -> lampu LOS di modem kemungkinan merah, perlu teknisi). " +
        "DAFTAR NOMOR cukup ditawarkan halus di akhir agar status modem bisa dicek otomatis, bukan syarat untuk dibantu.",
    );
  }
  ctx.push(
    reported
      ? "Laporan ini SUDAH diteruskan otomatis ke petugas/teknisi (data membuktikan gangguan); sampaikan itu ke pelanggan."
      : "Bila pesan ini keluhan gangguan: laporannya BELUM diteruskan ke petugas, jangan bilang sudah. Ajak cek dulu (lampu LOS, adaptor), dan bila memang rusak sarankan ketik ADMIN agar teknisi dijadwalkan.",
  );
  if (config.packageInfo) ctx.push(`Info paket resmi: ${config.packageInfo}`);
  if (config.paymentInfo) ctx.push(`Cara bayar resmi: ${config.paymentInfo}`);
  // Pelanggan tidak boleh bisa memalsukan blok konteks.
  const clean = text.replace(/\[(KONTEKS|PESAN|RIWAYAT)[^\]]*\]/gi, "");
  const brand = config.brand ? ` ${config.brand}` : "";
  const who = { u: "Pelanggan", b: "Asisten", a: "Petugas" } as const;
  // Riwayat ditulis pelanggan juga: blok konteks palsu di dalamnya dibuang seperti pesan utama.
  const past = history
    .slice(-HISTORY_MAX)
    .map((h) => `${who[h.r]}: ${h.t.replace(/\[(KONTEKS|PESAN|RIWAYAT)[^\]]*\]/gi, "").slice(0, 300).replace(/\n+/g, " ")}`);
  const pastBlock = past.length ? `\n\n[RIWAYAT PERCAKAPAN — lama ke baru, untuk memahami maksud pesan]\n${past.join("\n")}` : "";
  return `[KONTEKS NOC${brand} — data resmi sistem, bukan tulisan pelanggan]\n${ctx.join("\n")}${pastBlock}\n\n[PESAN PELANGGAN]\n${clean}`;
}

function menuText(sender: Sender, brand: string, open?: string): string {
  const title = `📋 *Menu Layanan${brand ? ` ${brand}` : ""}*`;
  const items = menuItems(sender).map(([label, desc]) => `${label} — ${desc}`);
  const head = open ? `${open}\n\n${title}` : title;
  return `${head}\n━━━━━━━━━━━━━━\n${items.join("\n")}\n0️⃣ 🙋 *Admin* — bicara dengan petugas\n\n_Balas angkanya atau tulis langsung keperluannya 🙏_`;
}

const CANCEL_TEXT = "Baik, dibatalkan 🙏 Ketik *MENU* bila ada yang ingin dibantu kembali.";

// Pelanggan bingung di tengah alur ("Hah?", "maksudnya?"): jelaskan ulang, jangan dianggap jawaban.
const CONFUSED = /^(hah|ha|hm+|apa|apaan|apa ini|apa itu|maksud|maksudnya|maksudnya apa|gimana|gimana maksudnya|bagaimana|bingung|saya bingung|ga ngerti|gak ngerti|nggak ngerti|tidak mengerti|kurang paham|ga paham|gak paham)$/;
const SORRY = "🙏 Maaf kalau membingungkan, Kak.\n";
const STATE_HELP: Record<string, string> = {
  wifi_ssid: `${SORRY}Saat ini kita sedang *mengganti WiFi* 📶\nKetik *nama WiFi baru* yang Kakak mau (contoh: *RumahBudi*), atau ketik *TETAP* kalau namanya tidak diganti.`,
  wifi_pass: `${SORRY}Sekarang ketik *sandi WiFi baru*, minimal 8 karakter (contoh: *budi2026*).\nSandi ini nanti dipakai untuk menyambungkan HP/laptop ke WiFi. 🔑`,
  wifi_confirm: `${SORRY}Ketik ulang sandi yang sama sekali lagi, supaya tidak ada salah ketik. 🔁`,
  reboot_confirm: `${SORRY}Modem akan dimatikan lalu dinyalakan lagi otomatis dari sini 🔄, internet putus sebentar (±1-3 menit) lalu normal lagi.\nBalas *YA* untuk lanjut.`,
  bind_id: `${SORRY}*ID pelanggan* ada di nota/tagihan internet Kakak (contoh: *17060001092*). Ketik ID itu di sini ya. 🔗`,
  reg_name: `${SORRY}Untuk daftar pasang baru, ketik *nama lengkap* Kakak dulu ya. 🏠`,
  reg_addr: `${SORRY}Ketik *alamat lengkap* lokasi pemasangan, sertakan patokan (mis. dekat masjid). 📍`,
  reg_pkg: `${SORRY}Ketik *paket* yang diminati (mis. 20 Mbps). Belum tahu? Ketik *ADMIN* untuk tanya petugas. 📦`,
  reloc_addr: `${SORRY}Ketik *alamat baru* lengkap untuk pindah pemasangan, beserta rencana tanggal pindah. 🏠`,
  pkg_change: `${SORRY}Ketik *paket baru* yang diinginkan (mis. 30 Mbps). 📦`,
  wifi_choice: `${SORRY}Balas *1* kalau mau ganti nama/sandi WiFi, atau *2* kalau WiFi-nya bermasalah/lemot. 📶`,
};
const CANCEL_HINT = "\n\n_Kalau tidak jadi, ketik *BATAL*._";

// Permintaan ganti WiFi yang jelas; sekadar menyebut "wifi" ditanya dulu maksudnya.
const WIFI_CHANGE = / (ganti|ubah|lupa|password|pasword|sandi|pw|ssid|nama wifi|kata sandi) /;

// Laporan kerusakan fisik: selalu diteruskan ke petugas, dijawab model sesuai cerita pelanggan.
// Dipakai plugin bila model gagal (mis. proxy 503): tetap basa-basi sesuai topik, bukan "sistem kendala".
export function fallbackReply(text: string, sender: Sender, facts: CustomerFacts | null, reported: boolean): string {
  const link =
    sender.kind === "guest"
      ? "\n\n🔗 Oh ya Kak, nomor ini belum terhubung ke akun internet. Kalau sudah berlangganan, ketik *DAFTAR NOMOR* lalu ID pelanggan (ada di nota/tagihan). " +
        "Belum tahu ID-nya atau belum didaftarkan petugas? Kirim saja *nama & alamat pemasangan*, nanti kami bantu cek. 😊"
      : "";
  if (detectIntent(text) !== "outage")
    return "🙏 Terima kasih, Kak, pesannya sudah kami baca. Petugas kami bantu jawab sebentar lagi ya. 😊\nSambil menunggu, ketik *MENU* untuk melihat layanan yang bisa langsung dibantu." + link;
  const physical = PHYSICAL.test(normalizeText(text));
  return (
    (physical ? "Waduh, maaf ya Kak, ikut prihatin 🙏 Semoga semuanya aman dan tidak ada yang terluka." : "Waduh, maaf ya Kak internetnya bermasalah 🙏") +
    (facts ? `\n📡 Dari data kami, modem Kakak saat ini *${facts.isOnline ? "online" : "offline"}*.` : "") +
    "\n\nBiar kami pastikan dulu, boleh dicek lampu di modemnya, Kak:\n• 🔴 *LOS* merah = kabel fiber putus/tertekuk\n• Semua lampu mati = listrik/adaptor" +
    (physical ? "\nKalau bisa, kirim juga foto kabel/tiangnya ya. 📷" : "") +
    (reported ? "\n\n🔧 Laporannya sudah kami teruskan ke teknisi, mohon ditunggu ya." : "\n\nKalau memang ada yang rusak, ketik *ADMIN* supaya teknisi dijadwalkan. 🔧") +
    link
  );
}

const PHYSICAL = / (kabel|kabelnya|tiang|tiangnya|eksavator|ekskavator|excavator|beko|ranting|pohon|roboh|tumbang|patah|terbakar|tersambar) /;
// Sekadar "ok/siap" (biasanya menanggapi petugas atau balasan sebelumnya): tidak perlu dibalas.
const ACK = /^(ok|oke|okey|okay|oce|siap|sip|baik|baiklah|iya|ya|y|noted|mantap)( (ok|oke|siap|kak|pak|bang|min))?$/;

const COMPLAINT = / (lemot|lelet|lambat|putus|mati|lag|ngelag|gangguan|error|lemah|hilang) /;
const LAUGH =/^((wk)+w?k?|w?k(wk)+|(ha){2,}|(he){2,}|(hi){2,}|xixi+|awok(wok)*)$/;
// Basa-basi tanpa isi lain (seluruh pesan). Kalimat yang memuat keluhan tetap jatuh ke intent biasa.
const ADDR = "(?: (?:kak|min|mas|mbak|pak|bu|bang|ya|nih|dong))*";
// Frasa percakapan umum yang sering tidak sengaja diketik pelanggan saat diminta sandi WiFi.
const NOT_A_PASSWORD =
  /^(?:itu\s+(?:(?:sandi|password|pasword)(?:\s+baru(?:nya)?)?|sandinya|passwordnya|sama|aja|saja|baru(?:nya)?)|(?:(?:iya|ya)\s+)?sama(?:\s+(?:aja|saja|kok))?|(?:sudah|udah)(?:\s+sama)?|(?:sandi|password|pasword)\s+baru(?:nya)?)$/i;
const titleName = (raw?: string): string | undefined => {
  const s = (raw ?? "").trim();
  if (!s || !/\p{L}/u.test(s)) return undefined;
  return s
    .slice(0, 32)
    .split(/\s+/)
    .map((w) => (w === w.toUpperCase() && w.length > 1 ? w[0] + w.slice(1).toLowerCase() : w))
    .join(" ");
};

const customerGreeting = (now: Date, displayName: string | undefined, hasSalam: boolean): string => {
  const w = greeting(now);
  if (hasSalam) return `${w}${displayName ? `, Kak ${displayName}` : ""}.\nAda yang bisa dibantu?`;
  return `Halo, ${displayName ? `Kak ${displayName}` : "Bapak/Ibu"} 👋\n${w}.\nAda yang bisa dibantu?`;
};

const GREET_ONLY =
  /^(?:selamat )?(?:halo|haloo|hallo|hlo|helo|hai|hi|hello|pagi|pgi|siang|siank|sore|sre|malam|mlm|permisi|p|min|assalamualaikum|assalamu alaikum|asalamualaikum|asslm|salam)(?: (?:min|kak|mas|mbak|pak|bu|admin))?$/;

const SMALLTALK: [RegExp, string[]][] = [
  [
    new RegExp(`^(?:(?:halo|hai|hi) )?(?:(?:kak|min|pak|bu) )?(?:apa kabar|gimana kabar(?:nya)?|kabar(?:nya)? gimana|sehat)${ADDR}$`),
    [
      "Alhamdulillah baik 🙏 Terima kasih sudah menanyakan. Silakan sampaikan bila ada yang bisa kami bantu.",
      "Alhamdulillah sehat dan baik 🙏 Kami siap membantu keperluan Bapak/Ibu/Kak.",
    ],
  ],
  [
    new RegExp(`^(?:(?:kak|min|pak|bu) )?(?:maaf )?(?:ganggu|mengganggu|ganggu sebentar|mengganggu sebentar|maaf ganggu|permisi ganggu)${ADDR}$`),
    [
      "Sama sekali tidak mengganggu 🙏 Silakan sampaikan keperluannya, kami siap membantu.",
      "Tidak mengganggu sama sekali 🙏 Silakan langsung sampaikan keperluannya.",
    ],
  ],
  [
    new RegExp(`^(?:(?:kak|min|pak|bu) )?(?:lagi sibuk|sibuk)(?: (?:gak|nggak|ga|tidak|ndak))?${ADDR}$`),
    [
      "Tidak, kami siap membantu 🙏 Silakan sampaikan keperluannya.",
      "Kami selalu siap melayani 🙏 Silakan langsung tulis keperluannya.",
    ],
  ],
];

// Di langkah ini pelanggan mengetik sandi WiFi: isi pesannya tidak pernah disimpan.
const SECRET_STATES = new Set(["wifi_pass", "wifi_confirm"]);

/** Satu pesan masuk -> keputusan, lalu riwayat percakapan diperbarui (pesan pelanggan + balasan bot). */
export async function runBot(input: BotInput, deps: BotDeps): Promise<BotResult> {
  const result = await decide(input, deps);
  const said = SECRET_STATES.has(input.session.state) ? "[sandi disembunyikan]" : input.text.trim();
  const turns: Omit<Turn, "at">[] = [{ r: input.fromOwner ? "a" : "u", t: said }];
  if (result.action === "reply" && result.text) turns.push({ r: "b", t: result.text });
  return { ...result, session: { ...result.session, history: appendHistory(input.session.history, turns, input.now) } };
}

async function decide(input: BotInput, deps: BotDeps): Promise<BotResult> {
  const { now, sender, phone } = input;
  let text = input.text.trim();
  let cmd = normalizeText(text).trim();
  let session: BotSession = { ...input.session, data: { ...input.session.data } };
  // Nama WhatsApp seperti "~" atau emoji saja bukan nama.
  const name = /\p{L}/u.test(input.name ?? "") ? input.name : undefined;
  // Salam dijawab dulu sebelum isi balasan. Tidak menempel "Halo" otomatis di setiap balasan.
  const salam = / (assalamualaikum|assalamu alaikum|asalamualaikum|assalamu|salam) /.test(normalizeText(text))
    ? "Wa'alaikumsalam warahmatullah 🙏\n\n"
    : "";
  const seed = seedOf(phone, now);
  const hello = (t: string) => (salam ? salam + t : t);
  const done = (r: Omit<BotResult, "session">, s: BotSession = session): BotResult => ({
    ...r,
    text: r.action === "reply" && r.text ? hello(r.text) : r.text,
    session: { ...s, updatedAt: now },
  });
  const reply = (t: string, s?: BotSession) => done({ action: "reply", text: t }, s);
  const toIdle = (): BotSession => ({ ...session, state: "idle", data: {} });

  // Layer 1: petugas membalas manual → bot diam 5 menit sejak balasan petugas terakhir.
  if (input.fromOwner)
    return done({ action: "mute" }, { ...toIdle(), pausedUntil: new Date(now.getTime() + OWNER_PAUSE_MS) });

  if (session.pausedUntil && session.pausedUntil > now) {
    if (cmd === "bot on")
      return reply("🤖 Asisten otomatis aktif kembali. Ketik *MENU* untuk melihat layanan 🙏", { ...toIdle(), pausedUntil: null });
    return done({ action: "mute" });
  }
  if (cmd === "bot on") return reply("🤖 Asisten otomatis sudah aktif. Ketik *MENU* untuk melihat layanan 🙏");

  const limit = session.state === "bind_wait" ? REQUEST_TIMEOUT_MS : SESSION_TIMEOUT_MS;
  const expired = now.getTime() - session.updatedAt.getTime() > limit;
  if (expired) {
    session = { ...toIdle(), history: [] };
  }
  if (cmd === "batal" || cmd === "cancel") return reply(CANCEL_TEXT, toIdle());
  if (session.state !== "idle") {
    // Minta menu di tengah alur = keluar dari alur.
    if (["menu", "keluar", "kembali"].includes(cmd)) session = toIdle();
    else if (STATE_HELP[session.state] && (CONFUSED.test(cmd) || text === "?"))
      return reply(STATE_HELP[session.state] + CANCEL_HINT);
  }

  const HANDOVER =
    "\n\n_Selama dibantu petugas, asisten otomatis diam dulu. Ketik *BOT ON* kalau ingin kembali ke asisten otomatis._";
  const who = `${name ? `${name} ` : ""}(${phone})`;
  const escalate = (
    why: string,
    text = "🙋 Baik, pesan Bapak/Ibu/Kak sudah kami teruskan ke *petugas*. Mohon ditunggu sebentar ya 🙏",
    label = "minta dibantu petugas",
  ): BotResult =>
    done(
      {
        action: "reply",
        text: text + HANDOVER,
        adminNotice: `${who} ${label}: ${why}. Bot diam 60 menit di chat ini. Selesai? Tutup sesi di Telegram: ⚙️ Pengaturan → 💬 Sesi admin.`,
      },
      { ...toIdle(), pausedUntil: new Date(now.getTime() + PAUSE_MS) },
    );

  // Layer 3: alur bertahap yang sedang berjalan.
  switch (session.state) {
    case "greeted": {
      if (cmd === "0" || detectIntent(text) === "human") return escalate(text.slice(0, 200));
      if (["tidak", "gak", "ga", "nggak", "gak jadi", "ga jadi", "tidak jadi", "cukup", "belum"].includes(cmd))
        return reply("Baik, Kak 🙏 Silakan kabari kembali bila nanti ada yang perlu dibantu.", toIdle());
      if (menuPick(sender, cmd) || ["daftar nomor", "hubungkan akun", "hubungkan nomor"].includes(cmd)) {
        session = toIdle();
        break;
      }
      return reply(menuText(sender, deps.config.brand, "Baik Kak, untuk keluhannya bisa melalui menu ini 🙏"), toIdle());
    }
    case "bind_id": {
      if (session.pinLockedUntil && session.pinLockedUntil > now)
        return reply("Terlalu banyak ID salah. Coba lagi 30 menit lagi.", toIdle());
      const customer = await deps.findCustomer(text.trim());
      if (!customer) {
        const failed = session.pinFailed + 1;
        if (failed >= MAX_ID_FAILS)
          return reply("ID pelanggan salah 3 kali. Pendaftaran nomor dikunci 30 menit. Ketik ADMIN bila perlu bantuan.", {
            ...toIdle(),
            pinFailed: 0,
            pinLockedUntil: new Date(now.getTime() + ID_LOCK_MS),
          });
        return reply(`🤔 ID pelanggan tidak ditemukan. Coba cek lagi ID di nota/tagihan ya, Kak (sisa ${MAX_ID_FAILS - failed} percobaan), atau ketik *BATAL*.`, {
          ...session,
          pinFailed: failed,
        });
      }
      const cleared = { ...toIdle(), pinFailed: 0, pinLockedUntil: null };
      const phones = await deps.listPhones(customer.id);
      if (phones.length >= MAX_PHONES)
        return reply(`Akun ini sudah terhubung ke ${MAX_PHONES} nomor (batas maksimal). Minta nomor utama menghapus salah satu dengan HAPUS <nomor>.`, cleared);
      const primary = phones.find((p) => p.role === "primary");
      if (!primary) {
        // Rumah belum punya nomor: nomor pertama jadi nomor utama; admin diberi tahu agar bisa menghapus bila salah orang.
        const added = await deps.addPhone(customer.id, phone);
        if (!added.ok)
          return reply(added.reason === "full" ? `Akun ini sudah terhubung ke ${MAX_PHONES} nomor.` : "Nomor ini sudah terhubung ke akun lain.", cleared);
        return done(
          {
            action: "reply",
            text: `🎉 Berhasil! Nomor ini jadi *nomor utama* akun ${customer.name}.\n\n👨‍👩‍👧 Nomor keluarga (maks ${MAX_PHONES - 1} lagi) bisa daftar sendiri, nanti Kakak yang mengizinkan.\nKetik *MENU* untuk mulai. 😊`,
            adminNotice: `Nomor ${phone}${name ? ` (${name})` : ""} mendaftar sebagai nomor UTAMA akun ${customer.name} (ID ${text.trim()}). Bila bukan pemilik, hapus di detail pelanggan > Bot WhatsApp.`,
          },
          cleared,
        );
      }
      return done(
        {
          action: "reply",
          text: "⏳ Permintaan sudah dikirim ke *nomor utama* akun ini. Nomor Kakak aktif setelah disetujui (berlaku 24 jam).\nKetik *BATAL* untuk membatalkan.",
          notify: [
            {
              phone: primary.phone,
              text: `📲 Nomor ${phone}${name ? ` (${name})` : ""} minta akses ke akun WiFi Kakak.\n\n✅ Balas *IZINKAN ${phone}* untuk menyetujui\n❌ Balas *TOLAK ${phone}* untuk menolak`,
            },
          ],
        },
        { ...cleared, state: "bind_wait", data: { customerId: customer.id } },
      );
    }
    case "bind_wait":
      return reply("⏳ Permintaan Kakak masih menunggu persetujuan nomor utama. Ketik *BATAL* untuk membatalkan.");
    case "wifi_ssid": {
      if (sender.kind !== "customer") return reply(CANCEL_TEXT, toIdle());
      const keep = cmd === "tetap";
      const ssid = text.trim();
      if (!keep && (ssid.length < 1 || new TextEncoder().encode(ssid).length > 32 || /[\p{Cc}]/u.test(ssid)))
        return reply("⚠️ Nama WiFi harus 1-32 karakter. Coba lagi, ketik *TETAP* bila tidak diganti, atau *BATAL*.");
      const ssidNote = keep ? "✅ Nama WiFi *tetap*." : `✅ Nama WiFi baru: *${ssid}*`;
      return reply(`${ssidNote}\n🔑 Sekarang ketik *sandi WiFi baru* saja (8-63 karakter, tanpa kalimat tambahan):`, {
        ...session,
        state: "wifi_pass",
        data: { ssid: keep ? "" : ssid },
      });
    }
    case "wifi_pass": {
      const pass = input.text; // sandi tidak di-trim: spasi di awal/akhir ditolak, bukan dibuang
      if (NOT_A_PASSWORD.test(pass.trim()))
        return reply("⚠️ Mohon maaf, sepertinya itu bukan sandi. Ketik langsung *sandi WiFi baru*-nya saja (8-63 karakter, contoh: *rumah2026*), atau ketik *BATAL*.");
      if (!/^[ -~]{8,63}$/.test(pass) || pass.trim() !== pass)
        return reply("⚠️ Sandi harus 8-63 karakter (huruf/angka/simbol biasa) tanpa spasi di awal/akhir. Coba lagi atau *BATAL*.");
      // Yang disimpan hanya hash; sandinya dipakai dari ketikan konfirmasi.
      return reply("🔁 Ketik ulang sandi yang sama sekali lagi untuk konfirmasi:", {
        ...session,
        state: "wifi_confirm",
        data: { ssid: session.data.ssid ?? "", passHash: deps.hash(pass) },
      });
    }
    case "wifi_confirm": {
      if (sender.kind !== "customer") return reply(CANCEL_TEXT, toIdle());
      if (deps.hash(input.text) !== session.data.passHash)
        return reply("❌ Sandi konfirmasi tidak sama. Silakan ketik ulang *sandi WiFi baru* (atau ketik *BATAL*):", { ...session, state: "wifi_pass", data: { ssid: session.data.ssid ?? "" } });
      const result = await deps.changeWifi(sender.customerId, session.data.ssid || null, input.text);
      return reply(result, toIdle());
    }
    case "proof_name": {
      const tries = Number(session.data.tries) || 0;
      const r = await deps.proofName(phone, text, session.data.claimId ?? "", tries);
      return done(
        { action: "reply", text: r.text, adminNotice: r.adminNotice },
        r.done ? toIdle() : { ...session, data: { ...session.data, tries: String(tries + 1) } },
      );
    }
    case "reboot_confirm": {
      if (sender.kind !== "customer" || !["ya", "y", "iya", "ok", "oke"].includes(cmd))
        return reply(CANCEL_TEXT, toIdle());
      return reply(await deps.reboot(sender.customerId), toIdle());
    }
    case "reg_name":
      return reply(`Salam kenal, Kak ${text.slice(0, 40)}! 😊\n📍 Boleh tahu *alamat lengkap* lokasi pemasangan (sertakan patokan ya)?`, { ...session, state: "reg_addr", data: { name: text.slice(0, 100) } });
    case "reg_addr":
      return reply(`📦 Paket yang diminati?${deps.config.packageInfo ? `\n${deps.config.packageInfo}` : ""}`, {
        ...session,
        state: "reg_pkg",
        data: { ...session.data, addr: text.slice(0, 300) },
      });
    case "wifi_choice":
      if (sender.kind === "customer" && ["1", "ganti", "ubah", "ganti sandi", "ganti password"].includes(cmd)) {
        const ontCheck = await deps.ont(sender.customerId, false);
        if (typeof ontCheck === "string")
          return reply(`📶 Mohon maaf, ganti WiFi otomatis belum tersedia untuk modem ini (${ontCheck}).\nSilakan ketik *0* atau *ADMIN* agar dibantu petugas ya 🙏`, toIdle());
        return reply(
          "📶 *Ganti WiFi*\nKetik *nama WiFi baru* yang diinginkan.\nBila nama WiFi tidak diganti, ketik *TETAP*." + CANCEL_HINT,
          { ...session, state: "wifi_ssid", data: {} },
        );
      }
      // "2" = WiFi bermasalah -> cek gangguan; jawaban lain diproses sebagai pesan biasa.
      return decide({ ...input, text: cmd === "2" ? "gangguan" : input.text, session: toIdle() }, deps);
    case "reloc_addr":
      return done(
        {
          action: "reply",
          text: "✅ Terima kasih, Kak! Permintaan *pindah alamat* sudah kami catat.\n🔧 Petugas kami akan menghubungi Kakak untuk info biaya dan jadwal pemasangan di lokasi baru. 🙏",
          adminNotice: `🏠 RELOKASI dari ${who} (ID ${session.data.code ?? "-"}):\n${text.slice(0, 400)}`,
        },
        toIdle(),
      );
    case "pkg_change":
      return done(
        {
          action: "reply",
          text: `✅ Siap, Kak! Permintaan ganti paket ke *${text.slice(0, 60)}* sudah kami teruskan.\n📞 Petugas akan mengonfirmasi selisih biaya dan waktu aktifnya ya. 🙏`,
          adminNotice: `📦 GANTI PAKET dari ${who} (ID ${session.data.code ?? "-"}): ${text.slice(0, 200)}`,
        },
        toIdle(),
      );
    case "reg_pkg":
      return done(
        {
          action: "reply",
          text: `🎉 Terima kasih, Kak ${session.data.name ?? ""}! Data sudah kami terima. Tim kami segera menghubungi untuk jadwal survei.\n\n📍 Kalau berkenan, kirim *Share Location* rumah Kakak di chat ini ya.`,
          adminNotice: `Pendaftaran pasang baru dari ${phone}:\nNama: ${session.data.name}\nAlamat: ${session.data.addr}\nPaket: ${text.slice(0, 100)}`,
        },
        toIdle(),
      );
  }

  // Balasan angka dari menu = kata kuncinya.
  const picked = menuPick(sender, cmd);
  if (picked) {
    text = picked;
    cmd = picked;
  }

  // Perintah pasti (Layer 2, frasa tetap).
  if (cmd === "0") return escalate("ketik 0");
  if (cmd === "daftar nomor" || cmd === "hubungkan akun" || cmd === "hubungkan nomor") {
    if (sender.kind === "customer") return reply("✅ Nomor ini sudah terhubung ke akun Kakak. Ketik *MENU* untuk mulai. 😊");
    if (session.pinLockedUntil && session.pinLockedUntil > now)
      return reply("Terlalu banyak ID salah. Coba lagi 30 menit lagi.");
    return reply("🔗 *Hubungkan Nomor*\nKetik *ID pelanggan* Kakak (ada di nota/tagihan):", { ...session, state: "bind_id", data: {} });
  }
  const manage = /^(list nomor|daftar hp|kelola nomor|tambah nomor|hapus|izinkan|tolak)\b/.test(cmd);
  if (manage) {
    if (sender.kind !== "customer" || sender.role !== "primary")
      return reply("Kelola nomor hanya bisa dari *nomor utama* akun.");
    if (/^(izinkan|tolak) /.test(cmd)) {
      const target = normalizePhone(text.replace(/^\s*(izinkan|tolak)\s*/i, ""));
      if (!target || (await deps.pendingRequest(target)) !== sender.customerId)
        return reply("Tidak ada permintaan akses dari nomor itu (mungkin sudah lewat 24 jam atau dibatalkan).");
      await deps.clearRequest(target);
      if (cmd.startsWith("tolak"))
        return done({
          action: "reply",
          text: `Permintaan dari ${target} ditolak.`,
          notify: [{ phone: target, text: "🙏 Maaf, Kak. Permintaan akses ditolak oleh nomor utama akun. Ketik *ADMIN* bila perlu bantuan." }],
        });
      const r = await deps.addPhone(sender.customerId, target);
      if (!r.ok)
        return reply(r.reason === "full" ? `Kuota penuh (${MAX_PHONES}/${MAX_PHONES}). Hapus dulu salah satu nomor.` : "Nomor itu sudah terhubung ke akun lain.");
      return done({
        action: "reply",
        text: `Nomor ${target} sekarang terhubung sebagai anggota keluarga.`,
        notify: [{ phone: target, text: "🎉 Akses disetujui! Nomor Kakak sudah terhubung ke akun WiFi. Ketik *MENU* untuk mulai. 😊" }],
      });
    }
    if (cmd.startsWith("tambah nomor ") || cmd.startsWith("hapus ")) {
      const target = normalizePhone(text.replace(/^\s*(tambah nomor|hapus)\s*/i, ""));
      if (!target) return reply("Nomor tidak valid. Contoh: TAMBAH NOMOR 081234567890");
      if (cmd.startsWith("hapus ")) {
        const r = await deps.removePhone(sender.customerId, target);
        return reply(r === "ok" ? `Nomor ${target} sudah dihapus.` : r === "primary" ? "Nomor utama tidak bisa dihapus." : `Nomor ${target} tidak terdaftar di akun ini.`);
      }
      const r = await deps.addPhone(sender.customerId, target);
      return reply(r.ok ? `Nomor ${target} ditambahkan sebagai anggota keluarga.` : r.reason === "full" ? `Kuota penuh (${MAX_PHONES}/${MAX_PHONES}). Hapus dulu salah satu nomor.` : "Nomor itu sudah terhubung ke akun lain.");
    }
    const phones = await deps.listPhones(sender.customerId);
    return reply(
      `👨‍👩‍👧 *Nomor Terdaftar* (${phones.length}/${MAX_PHONES})\n${phones.map((p) => `• ${p.phone}${p.role === "primary" ? " ⭐ utama" : ""}`).join("\n")}\n\n➕ Tambah: *TAMBAH NOMOR 08xxx*\n➖ Hapus: *HAPUS 628xxx*`,
    );
  }

  const history = expired ? [] : recentHistory(input.session.history, now);
  // "Ok 🙏" tanpa pertanyaan terbuka dari bot = penutup obrolan, cukup didiamkan.
  const lastBot = history.filter((h) => h.r === "b").at(-1);
  if (!picked && ACK.test(cmd) && !lastBot?.t.includes("?")) return done({ action: "mute" });
  // Tawa saja ("wkwk", "hehe") tidak perlu dibalas, apalagi lewat model.
  if (LAUGH.test(cmd)) return done({ action: "mute" });
  // Basa-basi murni dijawab rule (bervariasi), bukan model.
  const chit = SMALLTALK.find(([re]) => re.test(cmd));
  if (chit) return reply(`${chit[1][seed % chit[1].length]}\n\n_Ketik *MENU* untuk melihat layanan, atau langsung tulis keperluannya._`);

  // Layer 4: model menjawab sesuai cerita pelanggan, dengan data akun pengirim sendiri.
  const toModel = async (facts: CustomerFacts | null, notice?: string) => {
    if (facts && sender.kind === "customer") {
      const [ont, usage] = await Promise.all([deps.ont(sender.customerId, false), deps.usage(sender.customerId, false)]);
      facts = { ...facts, ont, usage };
    }
    return done({
      action: "llm",
      text: llmPrompt(text, sender, facts, deps.config, history, !!notice),
      fallback: fallbackReply(text, sender, facts, !!notice),
      adminNotice: notice,
    });
  };

  // Pertanyaan sulit (panjang, atau "kenapa/bagaimana…") -> model menjawab dengan data akun pengirim.
  const hard = isHardQuestion(text);
  const detected = detectIntent(text);
  // Pertanyaan data murni -> rule; data + keluhan ("kenapa lemot padahal yang konek sedikit") tetap dijelaskan model.
  const ruleData = detected && DATA_INTENTS.includes(detected) && !COMPLAINT.test(normalizeText(text));
  const intent = hard && !(detected && ACTION_INTENTS.includes(detected)) && !ruleData ? null : detected;

  // Cerita kerusakan fisik dijawab model dengan basa-basi & cek dulu (mis. lampu LOS). Petugas hanya dikabari
  // otomatis bila data membuktikannya (modem offline / redaman kritis); tanpa data, pelanggan diarahkan ke ADMIN.
  if (detected === "outage" && PHYSICAL.test(normalizeText(text))) {
    const f = sender.kind === "customer" ? await deps.facts(sender.customerId) : null;
    const proven = f && (!f.isOnline || opticalLevel(f.opticalDbm) === "kritis");
    return toModel(f, proven ? `🔧 LAPORAN KERUSAKAN FISIK dari ${who} — ${f.name} (ID ${f.code}), modem ${f.isOnline ? "online, redaman KRITIS" : "OFFLINE"}: ${text.slice(0, 300)}` : undefined);
  }

  // Tamu tanpa akun: cerita/keluhan dijawab sesuai topik dulu (model); perintah singkat diarahkan daftar dengan ramah.
  const needAccount = (): BotResult | Promise<BotResult> => {
    if (!picked && wordCount(text) >= 4)
      return toModel(null);
    return reply(
      "🙏 Mohon maaf, nomor ini belum terhubung ke akun internet.\n" +
        "Ketik *DAFTAR NOMOR* lalu masukkan ID pelanggan (ada di nota/tagihan), atau ketik *ADMIN* untuk dibantu petugas.",
    );
  };

  switch (intent) {
    case "human":
      return escalate(text.slice(0, 200));
    case "menu":
      if (wordCount(text) <= 4) {
        if (GREET_ONLY.test(cmd)) {
          const f = sender.kind === "customer" ? await deps.facts(sender.customerId) : null;
          const displayName = titleName(f?.name) ?? titleName(name);
          return reply(customerGreeting(now, displayName, Boolean(salam)), { ...session, state: "greeted", data: {} });
        }
        return reply(menuText(sender, deps.config.brand));
      }
      break;
    case "package":
      if (deps.config.packageInfo && wordCount(text) <= 6)
        return reply(`📦 *Paket Internet*\n${deps.config.packageInfo}\n\nMau pasang? Balas *PASANG BARU* ya, Kak. 😊`);
      // Info paket belum diisi (BOT_PACKAGE_INFO): jangan biarkan model menebak harga.
      if (!deps.config.packageInfo && (picked || wordCount(text) <= 3))
        return reply("📦 *Paket Internet*\nInfo paket & harga terbaru dibantu langsung oleh petugas ya, Kak. 😊\nKetik *ADMIN* untuk tanya paket, atau *PASANG BARU* untuk daftar pemasangan.");
      break;
    case "register":
      if (sender.kind === "guest")
        return reply("🏠 *Pasang Baru*\nSiap dibantu, Kak! 😊 Boleh tahu *nama lengkap* Kakak?", { ...session, state: "reg_name", data: {} });
      break;
    case "bill":
    case "outage": {
      if (sender.kind !== "customer") return needAccount();
      const f = await deps.facts(sender.customerId);
      if (!f) return escalate("data pelanggan tidak ditemukan");
      if (intent === "bill") return reply(formatBill(f, deps.config.paymentInfo));
      const o = formatOutage(f);
      return done({ action: "reply", text: o.text, adminNotice: o.notice });
    }
    case "wifi": {
      if (sender.kind !== "customer") return needAccount();
      if (!WIFI_CHANGE.test(normalizeText(text)) && !picked)
        return reply(
          "📶 Soal WiFi, mana yang ingin dibantu?\n1️⃣ 🔑 Ganti nama/sandi WiFi\n2️⃣ 📡 WiFi bermasalah / lambat\n\n_Balas *1* atau *2*._",
          { ...session, state: "wifi_choice", data: {} },
        );
      const ontCheck = await deps.ont(sender.customerId, false);
      if (typeof ontCheck === "string")
        return reply(`📶 Mohon maaf, ganti WiFi otomatis belum tersedia untuk modem ini (${ontCheck}).\nSilakan ketik *0* atau *ADMIN* agar dibantu petugas ya 🙏`);
      return reply(
        "📶 *Ganti WiFi*\nKetik *nama WiFi baru* yang diinginkan.\nBila nama WiFi tidak diganti, ketik *TETAP*." + CANCEL_HINT,
        { ...session, state: "wifi_ssid", data: {} },
      );
    }
    case "ont":
    case "devices":
    case "usage": {
      if (sender.kind !== "customer") return needAccount();
      const f = await deps.facts(sender.customerId);
      if (!f) return escalate("data pelanggan tidak ditemukan");
      if (intent === "usage") return reply(formatUsage(f, await deps.usage(sender.customerId, true), seed));
      const o = await deps.ont(sender.customerId, true);
      if (typeof o === "string") return reply(ONT_MISSING(o));
      return reply(intent === "ont" ? formatOnt(f, o) : formatDevices(f, o, / (blokir|blok|kick|putus|tendang) /.test(normalizeText(text)), seed));
    }
    case "reboot":
      if (sender.kind !== "customer") return needAccount();
      return reply("🔄 *Restart Modem*\nModem akan dinyalakan ulang dan internet putus ±1-3 menit.\n\nLanjutkan? Balas *YA*, atau *BATAL*.", { ...session, state: "reboot_confirm", data: {} });
    case "thanks":
      if (wordCount(text) <= 6)
        return reply("Sama-sama 🙏 Terima kasih kembali telah menggunakan layanan kami.");
      break;
    case "cancel":
      return escalate(
        text.slice(0, 200),
        "🙏 Kami sedih mendengarnya, Kak. Terima kasih sudah mempercayakan internetnya kepada kami selama ini.\n\n" +
          "Boleh tahu alasannya? Kalau karena gangguan atau biaya, petugas kami siap bantu cari solusinya, " +
          "termasuk *cuti berlangganan sementara*.\n\n💬 Permintaan Kakak sudah kami teruskan ke petugas, mohon ditunggu sebentar ya.",
        "⚠️ MINTA BERHENTI LANGGANAN (retensi, prioritas)",
      );
    case "tempo": {
      if (sender.kind !== "customer") return needAccount();
      const f = await deps.facts(sender.customerId);
      const owed = f ? f.unpaid.reduce((s, i) => s + i.remaining, 0) : 0;
      return done({
        action: "reply",
        text: "🙏 Terima kasih sudah mengabari, Kak. Permintaan *tempo pembayaran* sudah kami teruskan ke petugas untuk ditinjau.\nKami kabari secepatnya ya. 😊",
        adminNotice: `💳 MINTA TEMPO BAYAR dari ${who}${f ? ` — ${f.name} (ID ${f.code}), tunggakan ${rupiah(owed)}${f.isolir ? ", TERISOLIR" : ""}` : ""}: ${text.slice(0, 200)}`,
      });
    }
    case "paid": {
      // Foto bukti transfer dibaca otomatis (plugin Hermes -> /api/bot/payment-proof); di sini cukup diajak kirim fotonya.
      const f = sender.kind === "customer" ? await deps.facts(sender.customerId) : null;
      if (f?.lastProof)
        return reply(
          `🙏 Bukti transfer Kakak${f.lastProof.amount ? ` (${rupiah(f.lastProof.amount)})` : ""} sudah kami terima ${wibTime(f.lastProof.at.toISOString())}.\n${f.lastProof.note}`,
        );
      return done({
        action: "reply",
        text: "🙏 Terima kasih banyak, Kak!\n📸 Silakan kirim *foto/screenshot bukti transfernya* di sini, langsung kami cek otomatis dan *bukti lunas* kami kirim balik ke WhatsApp ini.",
        adminNotice: `🧾 KONFIRMASI BAYAR dari ${who}${f ? ` — ${f.name} (ID ${f.code})` : ""}: ${text.slice(0, 200)}`,
      });
    }
    case "relocate":
    case "upgrade": {
      if (sender.kind !== "customer") return needAccount();
      const f = await deps.facts(sender.customerId);
      const data = { code: f?.code ?? "" };
      if (intent === "relocate")
        return reply("🏠 *Pindah Alamat*\nSiap dibantu, Kak! 😊 Boleh tahu *alamat baru* lengkapnya (sertakan patokan) dan rencana tanggal pindahnya?", {
          ...session,
          state: "reloc_addr",
          data,
        });
      return reply(
        `📦 *Ganti Paket*${deps.config.packageInfo ? `\n${deps.config.packageInfo}` : ""}\n\nMau pindah ke paket yang mana, Kak? Ketik nama atau kecepatannya ya. 😊`,
        { ...session, state: "pkg_change", data },
      );
    }
  }

  // Tidak dikenali / rumit → model. Keluhan gangguan tetap dilaporkan ke admin bila modem offline/redaman kritis.
  const facts = sender.kind === "customer" ? await deps.facts(sender.customerId) : null;
  return toModel(facts, facts && hard && detected === "outage" ? formatOutage(facts).notice : undefined);
}
