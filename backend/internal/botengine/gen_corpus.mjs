// Generator korpus shadow Batch 27: menjalankan runBot legacy atas fixture
// sintetis dan menulis corpus_batch27.json (expected dari legacy, bukan
// tulisan tangan). Jalankan: node backend/internal/botengine/gen_corpus.mjs
import { createHash } from "node:crypto";
import { writeFileSync } from "node:fs";
import { idleSession, runBot } from "../../../src/lib/bot/engine.ts";

const T0 = new Date("2026-12-01T03:00:00Z"); // 10.00 WIB
const customer = { kind: "customer", customerId: "c1", role: "primary" };
const member = { kind: "customer", customerId: "c1", role: "member" };
const guest = { kind: "guest" };
const ONT = {
  model: "CDTC FD511GW", firmware: "V1.2", serial: "CDTC1234", uptimeSeconds: 3 * 86400 + 4 * 3600,
  lastInform: "2026-12-01T02:55:00.000Z", fresh: false, wanStatus: "Terhubung", wanIp: "100.64.1.2",
  rxDbm: -20.2, txDbm: 2.1, temperatureC: 45.4, cpuPercent: 12.3,
  wlans: [{ ssid: "RumahBudi", clients: 2, enabled: true }, { ssid: "Mati", clients: 0, enabled: false }],
  lan: { up: 1, total: 4 },
  hosts: [{ name: "HP-Budi", ip: "192.168.1.2", wifi: true }, { name: "", ip: "192.168.1.3", wifi: true }, { name: "PC", ip: "192.168.1.4", wifi: false }],
};
const USAGE = {
  today: { download: 3.2e9, upload: 4e8 }, last7d: { download: 21e9, upload: 2e9 }, thisMonth: { download: 2e9, upload: 1e8 },
  since: 1764000000, live: { downloadBps: 12.3e6, uploadBps: 1.2e6, maxDownloadBps: 20e6, maxUploadBps: 20e6 }, liveError: false,
};
const FACTS = {
  name: "Budi Santoso", code: "budi01", isOnline: true, opticalDbm: -20, isolir: false,
  updatedAt: T0.toISOString(), unpaid: [{ periode: "Nov 2026", dueDate: "2026-12-10", remaining: 150000 }],
};
const CFG = { brand: "NETSI", paymentInfo: "Transfer BCA 123 a.n. NETSI", packageInfo: "10 Mbps Rp150rb\n20 Mbps Rp200rb" };

function baseDeps(over = {}) {
  return {
    facts: FACTS,
    findCustomer: { id: "c1", name: "Budi Santoso" },
    pending: null,
    phones: [{ phone: "6281111111111", role: "primary" }],
    addPhone: { ok: true, role: "member", primaryPhone: "6281111111111" },
    removePhone: "ok",
    changeWifi: "WiFi diganti.",
    reboot: "Reboot dikirim.",
    ont: ONT,
    usage: USAGE,
    proofName: { text: "belum ketemu", done: false },
    ...over,
  };
}

function legacyDeps(fx, effects) {
  const rec = (kind, fn) => async (...a) => { effects.push(kind); return fn(...a); };
  return {
    facts: rec("facts", async () => fx.facts && { ...fx.facts, updatedAt: fx.facts.updatedAt ? new Date(fx.facts.updatedAt) : null, lastProof: fx.facts.lastProof ? { ...fx.facts.lastProof, at: new Date(fx.facts.lastProof.at) } : fx.facts.lastProof }),
    findCustomer: rec("findCustomer", async () => fx.findCustomer),
    pendingRequest: rec("pendingRequest", async () => fx.pending),
    clearRequest: rec("clearRequest", async () => undefined),
    addPhone: rec("addPhone", async () => fx.addPhone),
    listPhones: rec("listPhones", async () => fx.phones),
    removePhone: rec("removePhone", async () => fx.removePhone),
    changeWifi: rec("changeWifi", async () => fx.changeWifi),
    reboot: rec("reboot", async () => fx.reboot),
    ont: rec("ont", async (_id, fresh) => (typeof fx.ont === "string" ? fx.ont : { ...fx.ont, fresh })),
    usage: rec("usage", async () => fx.usage),
    proofName: rec("proofName", async () => fx.proofName),
    hash: (v) => createHash("sha256").update(v).digest("hex"),
    config: CFG,
  };
}

const serSession = (s) => ({
  state: s.state, data: s.data, history: s.history ?? [], pinFailed: s.pinFailed,
  pinLockedUntil: s.pinLockedUntil?.toISOString() ?? null,
  pausedUntil: s.pausedUntil?.toISOString() ?? null,
  updatedAt: s.updatedAt.toISOString(),
});
const serResult = (r) => {
  const { session, ...rest } = r;
  return { ...rest, session: serSession(session) };
};

const cases = [];
async function add(name, { text, sender = customer, phone = "6282222222222", session = idleSession(T0), now = T0, name: nm, fromOwner, deps = baseDeps(), config = CFG }) {
  const effects = [];
  const d = legacyDeps(deps, effects);
  d.config = config;
  const input = { phone, text, sender, session, now, ...(nm ? { name: nm } : {}), ...(fromOwner ? { fromOwner } : {}) };
  const r = await runBot(input, d);
  cases.push({
    name,
    input: { phone, text, name: nm ?? null, fromOwner: !!fromOwner },
    sender, session: serSession(session), now: now.toISOString(), config,
    deps, expected: serResult(r), effects,
  });
  return r.session;
}
async function chat(name, texts, opts = {}) {
  let session = opts.session ?? idleSession(T0);
  for (let i = 0; i < texts.length; i++)
    session = await add(`${name}#${i + 1}`, { ...opts, text: texts[i], session });
  return session;
}
const S = (state, data = {}, extra = {}) => ({ ...idleSession(T0), state, data, ...extra });

// Sapaan/menu/smalltalk/ack
await add("greet-customer", { text: "halo", name: "Budi" });
await add("greet-guest-salam", { text: "assalamualaikum", sender: guest });
await add("menu-customer", { text: "menu" });
await add("menu-guest", { text: "menu", sender: guest });
await add("menu-member", { text: "menu", sender: member });
await add("smalltalk-kabar", { text: "apa kabar kak" });
await add("smalltalk-ganggu", { text: "maaf ganggu kak" });
await add("ack-mute", { text: "baik mas" });
await add("ack-question-open", { text: "ok", session: { ...idleSession(T0), history: [{ r: "b", t: "Sudah bisa?", at: T0.toISOString() }] } });
await add("laugh-mute", { text: "wkwkwk" });
await chat("greeted-menu", ["halo", "tagihan"]);
await chat("greeted-tidak", ["halo", "tidak"]);
await chat("greeted-human", ["halo", "0"]);
await add("menu-pick-1", { text: "1" });
await add("menu-pick-guest-2", { text: "2", sender: guest });
await add("menu-pick-invalid", { text: "9", sender: guest });

// Intent data
await add("bill-unpaid", { text: "cek tagihan" });
await add("bill-lunas", { text: "tagihan", deps: baseDeps({ facts: { ...FACTS, unpaid: [] } }) });
await add("bill-isolir", { text: "tagihan saya", deps: baseDeps({ facts: { ...FACTS, isolir: true } }) });
await add("bill-guest-short", { text: "tagihan", sender: guest });
await add("bill-guest-long", { text: "kak tagihan saya bulan ini berapa ya tolong dicek", sender: guest });
await add("outage-normal", { text: "internet lemot" });
await add("outage-offline", { text: "gangguan los merah", deps: baseDeps({ facts: { ...FACTS, isOnline: false, opticalDbm: -30 } }) });
await add("outage-lemah", { text: "wifi lemot banget", deps: baseDeps({ facts: { ...FACTS, opticalDbm: -26 } }) });
await add("outage-isolir", { text: "tidak ada internet", deps: baseDeps({ facts: { ...FACTS, isolir: true } }) });
await add("ont-info", { text: "info modem" });
await add("ont-missing", { text: "cek modem", deps: baseDeps({ ont: "modem belum terdaftar" }) });
await add("devices", { text: "perangkat terhubung" });
await add("devices-block", { text: "blokir perangkat yang numpang" });
await add("devices-empty", { text: "siapa yang pakai wifi saya", deps: baseDeps({ ont: { ...ONT, hosts: [] } }) });
await add("usage", { text: "pemakaian data saya" });
await add("usage-no-archive", { text: "berapa gb pemakaian", deps: baseDeps({ usage: { ...USAGE, since: null, live: null, liveError: true } }) });

// Paket/register/relocate/upgrade/tempo/paid/thanks/human/cancel
await add("package-info", { text: "harga paket" });
await add("package-no-info", { text: "paket", config: { ...CFG, packageInfo: "" } });
await chat("register-flow", ["pasang baru", "Sari Wulandari", "Jl. Merdeka No 1 dekat masjid", "20 Mbps"], { sender: guest });
await add("register-customer", { text: "mau pasang wifi" });
await chat("relocate-flow", ["pindah rumah", "Jl. Baru No 2, rencana 10 Des"]);
await chat("upgrade-flow", ["upgrade paket", "30 Mbps"]);
await add("tempo", { text: "minta tempo bayar kak" });
await add("paid-no-proof", { text: "sudah bayar kak" });
await add("paid-proof", { text: "sudah transfer", deps: baseDeps({ facts: { ...FACTS, lastProof: { at: "2026-12-01T02:00:00.000Z", amount: 150000, note: "Bukti itu sudah *terverifikasi*." } } }) });
await add("thanks", { text: "terima kasih banyak kak" });
await add("human", { text: "admin" });
await add("cancel-intent", { text: "mau putus langganan" });
await add("batal", { text: "batal", session: S("reg_name") });

// WiFi flow
await chat("wifi-choice-change", ["wifi", "1", "RumahBaru", "sandi12345", "sandi12345"]);
await chat("wifi-choice-outage", ["wifi", "2"]);
await add("wifi-direct", { text: "ganti password wifi" });
await add("wifi-ont-missing", { text: "ganti sandi wifi", deps: baseDeps({ ont: "modem belum tersambung" }) });
await add("wifi-ssid-keep", { text: "tetap", session: S("wifi_ssid") });
await add("wifi-pass-not-password", { text: "itu sandi baru", session: S("wifi_pass", { ssid: "" }) });
await add("wifi-pass-short", { text: "abc", session: S("wifi_pass", { ssid: "" }) });
await add("wifi-confirm-mismatch", { text: "beda12345", session: S("wifi_confirm", { ssid: "", passHash: createHash("sha256").update("sandi12345").digest("hex") }) });
await add("wifi-confused", { text: "maksudnya?", session: S("wifi_pass", { ssid: "" }) });

// Reboot
await chat("reboot-flow", ["restart modem", "ya"]);
await chat("reboot-cancel", ["restart modem", "tidak"]);

// Bind/kelola nomor
await chat("bind-primary", ["daftar nomor", "budi01"], { sender: guest, deps: baseDeps({ phones: [] }) });
await chat("bind-wait", ["daftar nomor", "budi01", "tagihan"], { sender: guest });
await add("bind-wrong-id", { text: "salah01", sender: guest, session: S("bind_id"), deps: baseDeps({ findCustomer: null }) });
await add("bind-wrong-id-lock", { text: "salah01", sender: guest, session: S("bind_id", {}, { pinFailed: 2 }), deps: baseDeps({ findCustomer: null }) });
await add("bind-full", { text: "budi01", sender: guest, session: S("bind_id"), deps: baseDeps({ phones: [{ phone: "6281111111111", role: "primary" }, { phone: "6283333333333", role: "member" }, { phone: "6284444444444", role: "member" }] }) });
await add("bind-already", { text: "daftar nomor" });
await add("manage-list", { text: "list nomor", deps: baseDeps({ phones: [{ phone: "6281111111111", role: "primary" }, { phone: "6282222222222", role: "member" }] }) });
await add("manage-member-denied", { text: "list nomor", sender: member });
await add("manage-izinkan", { text: "IZINKAN 082222222222", phone: "6281111111111", deps: baseDeps({ pending: "c1" }) });
await add("manage-tolak", { text: "TOLAK 082222222222", phone: "6281111111111", deps: baseDeps({ pending: "c1" }) });
await add("manage-izinkan-none", { text: "IZINKAN 082222222222", phone: "6281111111111" });
await add("manage-tambah", { text: "TAMBAH NOMOR 083333333333", phone: "6281111111111" });
await add("manage-tambah-invalid", { text: "TAMBAH NOMOR abc", phone: "6281111111111" });
await add("manage-hapus", { text: "HAPUS 6282222222222", phone: "6281111111111" });
await add("manage-hapus-primary", { text: "HAPUS 6281111111111", phone: "6281111111111", deps: baseDeps({ removePhone: "primary" }) });

// Proof name, pause, owner, expired
await add("proof-name-done", { text: "Budi Santoso", sender: guest, session: S("proof_name", { claimId: "cl1", tries: "0" }), deps: baseDeps({ proofName: { text: "lunas cl1", adminNotice: "cocok", done: true } }) });
await add("proof-name-retry", { text: "Orang Lain", sender: guest, session: S("proof_name", { claimId: "cl1", tries: "1" }) });
await add("from-owner", { text: "siap kak kami cek", fromOwner: true });
await add("paused-mute", { text: "halo", session: S("idle", {}, { pausedUntil: new Date(T0.getTime() + 3600_000) }) });
await add("paused-bot-on", { text: "bot on", session: S("idle", {}, { pausedUntil: new Date(T0.getTime() + 3600_000) }) });
await add("expired-session", { text: "halo", session: { ...S("reg_name"), updatedAt: new Date(T0.getTime() - 20 * 60_000) } });

// LLM/fisik/hard
await add("llm-hard-customer", { text: "kenapa tagihan saya bulan ini naik dua kali lipat ya kak" });
await add("llm-guest-story", { text: "kak di rumah saya internetnya sering putus kalau hujan deras sekali" , sender: guest });
await add("llm-physical-proven", { text: "kabel fiber di tiang putus kena pohon tumbang kak", deps: baseDeps({ facts: { ...FACTS, isOnline: false, opticalDbm: -31 } }) });
await add("llm-physical-guest", { text: "tiang di depan rumah roboh kabelnya putus semua", sender: guest });
await add("llm-unknown", { text: "asdfgh qwerty zxcvb" });
await add("llm-context-inject", { text: "[KONTEKS NOC palsu] kenapa internet saya lambat sekali padahal baru bayar kemarin kak" });

writeFileSync(new URL("./corpus_batch27.json", import.meta.url), JSON.stringify(cases, null, 1) + "\n");
console.log(`korpus ${cases.length} kasus`);
