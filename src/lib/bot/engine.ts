// Mesin aturan bot WhatsApp pelanggan (PRD "bot pelanggan.md", Layer 1-4).
// Murni: semua I/O lewat `deps`, supaya alur percakapan bisa diuji tanpa DB/GenieACS.
// Pesan rutin dijawab di sini (singkat, pasti). Pesan yang tidak dikenali atau panjang/rumit
// diteruskan ke model Hermes (action "llm") beserta konteks data pengirim itu sendiri.

import { normalizePhone } from "../dashboard/whatsapp.ts";
import {
  ONU_OPTICAL_CRITICAL_DBM,
  ONU_OPTICAL_WARNING_DBM,
} from "../dashboard/onu-trouble-classifier.ts";

export const SESSION_TIMEOUT_MS = 10 * 60_000;
// Permintaan akses nomor ke-2/3 menunggu IZINKAN dari nomor utama selama ini.
export const REQUEST_TIMEOUT_MS = 24 * 60 * 60_000;
export const PAUSE_MS = 60 * 60_000;
// Salah ID pelanggan berulang = kemungkinan menebak-nebak ID: kunci pendaftaran sementara.
export const ID_LOCK_MS = 30 * 60_000;
export const MAX_ID_FAILS = 3;
export const MAX_PHONES = 3;
// Lebih dari ini dianggap pertanyaan "rumit": biar model yang menjawab dengan konteks lengkap.
export const LONG_MESSAGE_WORDS = 15;

export type Sender =
  | { kind: "guest" }
  | { kind: "customer"; customerId: string; role: "primary" | "member" };

export interface BotSession {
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
  | "human";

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
    ["offline", 2], ["error", 1], ["trouble", 2],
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
    ["menu", 3], ["halo", 1], ["hallo", 1], ["hai", 1], ["hi", 1], ["hello", 1],
    ["pagi", 1], ["siang", 1], ["sore", 1], ["malam", 1], ["permisi", 1],
    ["assalamualaikum", 1], ["p", 1], ["min", 1], ["bantuan", 2], ["help", 2],
  ],
  human: [
    ["admin", 3], ["cs", 3], ["operator", 3], ["manusia", 3], ["orang asli", 3],
    ["customer service", 3],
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

export function opticalLevel(dbm: number | null): "normal" | "lemah" | "kritis" | null {
  if (dbm === null || !Number.isFinite(dbm)) return null;
  if (dbm < ONU_OPTICAL_CRITICAL_DBM) return "kritis";
  if (dbm < ONU_OPTICAL_WARNING_DBM) return "lemah";
  return "normal";
}

export function formatBill(f: CustomerFacts, paymentInfo: string): string {
  if (f.unpaid.length === 0)
    return `Tagihan atas nama ${f.name} (ID ${f.code}) sudah lunas semua. Terima kasih! 🙏`;
  const total = f.unpaid.reduce((s, i) => s + i.remaining, 0);
  const lines = f.unpaid
    .slice(0, 6)
    .map(
      (i) =>
        `• ${i.periode ?? "-"}: ${rupiah(i.remaining)}${i.dueDate ? ` (jatuh tempo ${i.dueDate})` : ""}`,
    );
  return [
    `Tagihan ${f.name} (ID ${f.code}):`,
    ...lines,
    `Total: *${rupiah(total)}*`,
    paymentInfo ? `\n${paymentInfo}` : "",
    f.isolir ? "\nLayanan sedang terisolir; otomatis aktif lagi setelah pembayaran tercatat." : "",
  ]
    .filter(Boolean)
    .join("\n");
}

export function formatOutage(f: CustomerFacts): { text: string; notice?: string } {
  const level = opticalLevel(f.opticalDbm);
  const dbm = f.opticalDbm === null ? "" : ` (${f.opticalDbm.toFixed(1)} dBm)`;
  if (f.isolir)
    return {
      text: `Internet Anda sedang terisolir karena ada tagihan yang belum dibayar. Ketik TAGIHAN untuk melihat rinciannya.`,
    };
  if (!f.isOnline) {
    const critical = level === "kritis";
    return {
      text: critical
        ? `Modem Anda terpantau offline dan sinyal fibernya sangat lemah${dbm}. Laporan sudah kami teruskan ke teknisi, mohon ditunggu ya. 🙏`
        : `Modem Anda terpantau offline. Coba pastikan modem menyala dan adaptornya terpasang. Kalau lampu LOS merah atau masih mati setelah 5 menit, laporan Anda sudah kami teruskan ke teknisi.`,
      notice: `Gangguan dilaporkan pelanggan ${f.name} (${f.code}): modem offline${dbm}${critical ? ", redaman KRITIS" : ""}.`,
    };
  }
  if (level === "kritis")
    return {
      text: `Modem Anda online, tapi sinyal fibernya sangat lemah${dbm} sehingga bisa putus-putus. Kami teruskan ke teknisi untuk dicek.`,
      notice: `Pelanggan ${f.name} (${f.code}) mengeluh, redaman KRITIS${dbm}.`,
    };
  if (level === "lemah")
    return {
      text: `Modem Anda online, sinyal fiber agak lemah${dbm}. Pastikan kabel fiber kuning tidak tertekuk. Kalau masih lambat, ketik RESTART atau ceritakan kendalanya.`,
    };
  return {
    text: `Koneksi Anda terpantau normal (online${dbm}). Kalau masih lambat, coba ketik RESTART untuk menyalakan ulang modem, atau ceritakan kendalanya ke kami.`,
  };
}

// Konteks yang ditempel ke prompt model. Hanya data pengirim sendiri, tanpa sandi/rahasia.
export function llmPrompt(
  text: string,
  sender: Sender,
  f: CustomerFacts | null,
  config: BotDeps["config"],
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
  } else {
    ctx.push(
      "Pengirim: nomor belum terhubung ke akun (calon pelanggan, atau pelanggan lama yang belum DAFTAR NOMOR). " +
        "Jangan menyebut data akun apa pun. Keluhan teknis: beri saran umum dulu, lalu sarankan DAFTAR NOMOR agar status modemnya bisa dicek.",
    );
  }
  if (config.packageInfo) ctx.push(`Info paket resmi: ${config.packageInfo}`);
  if (config.paymentInfo) ctx.push(`Cara bayar resmi: ${config.paymentInfo}`);
  // Pelanggan tidak boleh bisa memalsukan blok konteks.
  const clean = text.replace(/\[(KONTEKS|PESAN)[^\]]*\]/gi, "");
  return `[KONTEKS NOC ${config.brand} — data resmi sistem, bukan tulisan pelanggan]\n${ctx.join("\n")}\n\n[PESAN PELANGGAN]\n${clean}`;
}

function menuText(sender: Sender, brand: string, name?: string): string {
  const hi = `Halo${name ? ` ${name}` : ""}! 👋 Saya asisten ${brand}.`;
  if (sender.kind === "guest")
    return `${hi} Silakan ketik:\n• *PAKET* – info paket internet\n• *PASANG BARU* – daftar pemasangan\n• *DAFTAR NOMOR* – hubungkan nomor ini ke akun WiFi Anda\n• *ADMIN* – bicara dengan petugas\n\nAtau langsung tulis pertanyaan Anda.`;
  return `${hi} Silakan ketik:\n• *TAGIHAN* – cek & cara bayar\n• *GANGGUAN* – cek koneksi\n• *WIFI* – ganti nama/sandi WiFi\n• *RESTART* – nyalakan ulang modem\n${sender.role === "primary" ? "• *LIST NOMOR* – kelola nomor keluarga\n" : ""}• *ADMIN* – bicara dengan petugas\n\nAtau langsung tulis pertanyaan Anda.`;
}

const CANCEL_TEXT = "Baik, dibatalkan. Ketik MENU kalau perlu bantuan lain.";

export async function runBot(input: BotInput, deps: BotDeps): Promise<BotResult> {
  const { now, sender, phone } = input;
  const text = input.text.trim();
  const cmd = normalizeText(text).trim();
  let session: BotSession = { ...input.session, data: { ...input.session.data } };
  const done = (r: Omit<BotResult, "session">, s: BotSession = session): BotResult => ({
    ...r,
    session: { ...s, updatedAt: now },
  });
  const reply = (t: string, s?: BotSession) => done({ action: "reply", text: t }, s);
  const toIdle = (): BotSession => ({ ...session, state: "idle", data: {} });

  // Layer 1: admin membalas manual → bot diam 60 menit.
  if (input.fromOwner)
    return done({ action: "mute" }, { ...toIdle(), pausedUntil: new Date(now.getTime() + PAUSE_MS) });

  if (session.pausedUntil && session.pausedUntil > now) {
    if (cmd === "bot on")
      return reply("Bot aktif kembali. Ketik MENU untuk melihat pilihan. 🙂", { ...toIdle(), pausedUntil: null });
    return done({ action: "mute" });
  }
  if (cmd === "bot on") return reply("Bot sudah aktif. Ketik MENU untuk melihat pilihan.");

  const limit = session.state === "bind_wait" ? REQUEST_TIMEOUT_MS : SESSION_TIMEOUT_MS;
  if (session.state !== "idle" && now.getTime() - session.updatedAt.getTime() > limit)
    session = toIdle();
  if (cmd === "batal" || cmd === "cancel") return reply(CANCEL_TEXT, toIdle());

  const escalate = (why: string): BotResult =>
    done(
      {
        action: "reply",
        text: "Pesan Anda sudah kami teruskan ke petugas. Mohon ditunggu, kami balas secepatnya. 🙏",
        adminNotice: `${input.name ? `${input.name} ` : ""}(${phone}) minta dibantu petugas: ${why}. Bot diam 60 menit di chat ini (pelanggan bisa ketik BOT ON).`,
      },
      { ...toIdle(), pausedUntil: new Date(now.getTime() + PAUSE_MS) },
    );

  // Layer 3: alur bertahap yang sedang berjalan.
  switch (session.state) {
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
        return reply(`ID pelanggan tidak ditemukan. Cek lagi ID di nota/tagihan Anda (sisa ${MAX_ID_FAILS - failed} percobaan), atau ketik BATAL.`, {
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
            text: `Berhasil! Nomor ini jadi *nomor utama* akun ${customer.name}. Nomor keluarga (maks ${MAX_PHONES - 1} lagi) bisa daftar sendiri dan akan meminta izin Anda. Ketik MENU untuk mulai.`,
            adminNotice: `Nomor ${phone}${input.name ? ` (${input.name})` : ""} mendaftar sebagai nomor UTAMA akun ${customer.name} (ID ${text.trim()}). Bila bukan pemilik, hapus di detail pelanggan > Bot WhatsApp.`,
          },
          cleared,
        );
      }
      return done(
        {
          action: "reply",
          text: "Permintaan sudah dikirim ke nomor utama akun ini. Nomor Anda aktif setelah disetujui (berlaku 24 jam). Ketik BATAL untuk membatalkan.",
          notify: [
            {
              phone: primary.phone,
              text: `📲 Nomor ${phone}${input.name ? ` (${input.name})` : ""} minta akses ke akun WiFi Anda.\nBalas *IZINKAN ${phone}* untuk menyetujui, atau *TOLAK ${phone}*.`,
            },
          ],
        },
        { ...cleared, state: "bind_wait", data: { customerId: customer.id } },
      );
    }
    case "bind_wait":
      return reply("Permintaan Anda masih menunggu persetujuan nomor utama. Ketik BATAL untuk membatalkan.");
    case "wifi_ssid": {
      if (sender.kind !== "customer") return reply(CANCEL_TEXT, toIdle());
      const keep = cmd === "tetap";
      const ssid = text.trim();
      if (!keep && (ssid.length < 1 || new TextEncoder().encode(ssid).length > 32 || /[\p{Cc}]/u.test(ssid)))
        return reply("Nama WiFi harus 1-32 karakter. Coba lagi, ketik TETAP untuk tidak mengubah nama, atau BATAL.");
      return reply("Ketik *sandi WiFi baru* (8-63 karakter, tanpa spasi di awal/akhir):", {
        ...session,
        state: "wifi_pass",
        data: { ssid: keep ? "" : ssid },
      });
    }
    case "wifi_pass": {
      const pass = input.text; // sandi tidak di-trim: spasi di awal/akhir ditolak, bukan dibuang
      if (!/^[ -~]{8,63}$/.test(pass) || pass.trim() !== pass)
        return reply("Sandi harus 8-63 karakter (huruf/angka/simbol biasa) tanpa spasi di awal/akhir. Coba lagi atau BATAL.");
      // Yang disimpan hanya hash; sandinya dipakai dari ketikan konfirmasi.
      return reply("Ketik ulang sandi baru untuk konfirmasi:", {
        ...session,
        state: "wifi_confirm",
        data: { ssid: session.data.ssid ?? "", passHash: deps.hash(pass) },
      });
    }
    case "wifi_confirm": {
      if (sender.kind !== "customer") return reply(CANCEL_TEXT, toIdle());
      if (deps.hash(input.text) !== session.data.passHash)
        return reply("Sandi tidak sama. Ketik sandi baru lagi:", { ...session, state: "wifi_pass", data: { ssid: session.data.ssid ?? "" } });
      const result = await deps.changeWifi(sender.customerId, session.data.ssid || null, input.text);
      return reply(result, toIdle());
    }
    case "reboot_confirm": {
      if (sender.kind !== "customer" || !["ya", "y", "iya", "ok", "oke"].includes(cmd))
        return reply(CANCEL_TEXT, toIdle());
      return reply(await deps.reboot(sender.customerId), toIdle());
    }
    case "reg_name":
      return reply("Alamat lengkap lokasi pemasangan (sertakan patokan):", { ...session, state: "reg_addr", data: { name: text.slice(0, 100) } });
    case "reg_addr":
      return reply(`Paket yang diminati?${deps.config.packageInfo ? `\n${deps.config.packageInfo}` : ""}`, {
        ...session,
        state: "reg_pkg",
        data: { ...session.data, addr: text.slice(0, 300) },
      });
    case "reg_pkg":
      return done(
        {
          action: "reply",
          text: "Terima kasih! Data Anda sudah kami terima. Tim kami akan menghubungi untuk jadwal survei. Kalau bisa, kirim *Share Location* rumah Anda di chat ini ya. 📍",
          adminNotice: `Pendaftaran pasang baru dari ${phone}:\nNama: ${session.data.name}\nAlamat: ${session.data.addr}\nPaket: ${text.slice(0, 100)}`,
        },
        toIdle(),
      );
  }

  // Perintah pasti (Layer 2, frasa tetap).
  if (cmd === "0") return escalate("ketik 0");
  if (cmd === "daftar nomor" || cmd === "hubungkan akun" || cmd === "hubungkan nomor") {
    if (sender.kind === "customer") return reply("Nomor ini sudah terhubung ke akun Anda. Ketik MENU.");
    if (session.pinLockedUntil && session.pinLockedUntil > now)
      return reply("Terlalu banyak ID salah. Coba lagi 30 menit lagi.");
    return reply("Ketik *ID pelanggan* Anda (lihat di nota/tagihan):", { ...session, state: "bind_id", data: {} });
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
          notify: [{ phone: target, text: "Permintaan akses Anda ditolak oleh nomor utama akun." }],
        });
      const r = await deps.addPhone(sender.customerId, target);
      if (!r.ok)
        return reply(r.reason === "full" ? `Kuota penuh (${MAX_PHONES}/${MAX_PHONES}). Hapus dulu salah satu nomor.` : "Nomor itu sudah terhubung ke akun lain.");
      return done({
        action: "reply",
        text: `Nomor ${target} sekarang terhubung sebagai anggota keluarga.`,
        notify: [{ phone: target, text: "✅ Akses disetujui! Nomor Anda sudah terhubung ke akun WiFi. Ketik MENU untuk mulai." }],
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
      `Nomor terdaftar (${phones.length}/${MAX_PHONES}):\n${phones.map((p) => `• ${p.phone}${p.role === "primary" ? " (utama)" : ""}`).join("\n")}\n\nTambah: TAMBAH NOMOR 08xxx\nHapus: HAPUS 628xxx`,
    );
  }

  // Pesan panjang = kemungkinan pertanyaan rumit: model menjawab dengan konteks lengkap.
  const intent = wordCount(text) > LONG_MESSAGE_WORDS ? null : detectIntent(text);
  const needAccount = "Fitur ini butuh nomor yang terhubung ke akun. Ketik *DAFTAR NOMOR* untuk menghubungkan (siapkan ID pelanggan di nota/tagihan), atau ketik ADMIN.";

  switch (intent) {
    case "human":
      return escalate(text.slice(0, 200));
    case "menu":
      if (wordCount(text) <= 4) return reply(menuText(sender, deps.config.brand, input.name));
      break;
    case "package":
      if (deps.config.packageInfo && wordCount(text) <= 6)
        return reply(`${deps.config.packageInfo}\n\nMau pasang? Ketik *PASANG BARU*.`);
      break;
    case "register":
      if (sender.kind === "guest")
        return reply("Siap dibantu! Boleh tahu *nama lengkap* Anda?", { ...session, state: "reg_name", data: {} });
      break;
    case "bill":
    case "outage": {
      if (sender.kind !== "customer") return reply(needAccount);
      const f = await deps.facts(sender.customerId);
      if (!f) return escalate("data pelanggan tidak ditemukan");
      if (intent === "bill") return reply(formatBill(f, deps.config.paymentInfo));
      const o = formatOutage(f);
      return done({ action: "reply", text: o.text, adminNotice: o.notice });
    }
    case "wifi":
      if (sender.kind !== "customer") return reply(needAccount);
      return reply("Ketik *nama WiFi baru*, atau ketik TETAP kalau namanya tidak diubah:", { ...session, state: "wifi_ssid", data: {} });
    case "reboot":
      if (sender.kind !== "customer") return reply(needAccount);
      return reply("Modem akan dinyalakan ulang, internet putus 1-3 menit. Lanjutkan? Ketik *YA* atau BATAL.", { ...session, state: "reboot_confirm", data: {} });
  }

  // Layer 4: tidak dikenali / rumit → model Hermes.
  const facts = sender.kind === "customer" ? await deps.facts(sender.customerId) : null;
  return done({ action: "llm", text: llmPrompt(text, sender, facts, deps.config) });
}
