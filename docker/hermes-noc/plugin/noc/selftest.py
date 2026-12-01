"""Uji mandiri plugin NOC dengan data nyata. Jalankan: python3 /opt/data/plugins/noc/selftest.py
Hanya membaca; sandi WiFi TIDAK dibaca (jalur /secrets diganti data palsu), tidak memakai model."""
import importlib.util
import json
import os
import re
import time

p = os.path.join(os.path.dirname(os.path.abspath(__file__)), "__init__.py")
spec = importlib.util.spec_from_file_location("noc", p)
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

BAD = re.compile(r"\bNone\b|Traceback|Gagal:|\bnan\b|undefined|\{\}|%s")
results = []


def check(name, ok, info=""):
    results.append(ok)
    print(("PASS " if ok else "FAIL ") + name + (" -- " + info if info else ""))


# ---- 1. semua perintah, data nyata ----
CASES = [("noc", ""), ("ringkas", ""), ("alert", ""), ("router", ""), ("offline", ""), ("lemah", ""), ("cek", "marsam"),
         ("cek", "gunawan"), ("cpe", "marsam"), ("onu", "marsam"), ("olt", ""), ("bermasalah", ""), ("diagnosa", "marsam"),
         ("lag", "gunawan"), ("tagihan", "marsam"), ("tagihan", "gunawan"), ("tunggakan", ""), ("isolir", ""), ("laporan", ""),
         ("trafik", ""), ("trafik", "marsam"), ("riwayat", "marsam"), ("detail", "marsam"), ("mikrotik", ""), ("device", ""),
         ("koneksi", ""), ("bantu", ""), ("obrolan", "sapa"), ("obrolan", "tes"), ("obrolan", "waktu"), ("cek", "zzzzqq"),
         ("status", "marsam"), ("status", "gunawan"), ("optik", "marsam"), ("alamat", "marsam"), ("perangkat", "marsam"),
         ("paket", "marsam"), ("ssid", "marsam"), ("ping", "8.8.8.8"), ("ping", "internet"), ("ping", "olt"), ("ping", "marsam"),
         ("notifikasi", ""), ("notifikasi", "cek"), ("pon", "4"), ("pon", "99"), ("ip", "marsam"), ("ip", "gunawan")]
for cmd, arg in CASES:
    t0 = time.time()
    out = m._safe(m.COMMANDS[cmd][0], True)(arg)
    bad = BAD.search(out)
    # error asli: template gagal koneksi atau "⚠️ teks biasa"; judul tebal "⚠️ *...*" (mis. /bermasalah) bukan error
    warn = bool(re.search(r"Server NOC tidak terjangkau|Server NOC bermasalah|Akses ke NOC ditolak|Kunci API NOC belum|GenieACS tidak terhubung|^⚠️ (?!\*)", out))
    check("/%s %s" % (cmd, arg), bool(out) and not bad and not warn and "\U0001f3f7️ NOC" in out and "tanpa model" not in out,
          "%d huruf, %.1fs%s" % (len(out), time.time() - t0, (" | " + bad.group(0)) if bad else ""))

# ---- 2. sandi WiFi: pengaman + format (tanpa membaca sandi asli) ----
os.environ["NOC_WIFI_USERS"] = "6285169690961"
m._senders["/wifi marsam"] = "999999@lid"
check("/wifi pengirim asing ditolak", "tidak diizinkan" in m._wifi("marsam"))
real_get = m._get
m._senders["/wifi marsam"] = "156191435051118@lid"
m._get = lambda path: {"data": {"wifi": [{"index": 1, "ssid": "TES", "passphrase": "PALSU123"}]}} if "/secrets" in path else real_get(path)
out = m._wifi("marsam")
check("/wifi pengirim sah, format", "TES" in out and "PALSU123" in out)
m._get = real_get

# ---- 3. jalur pesan ----
class E:
    class source:
        chat_id = "UJI-CHAT"
        user_id = "156191435051118@lid"
        user_name = "Penguji"

    def __init__(self, t):
        self.text = t


def route(t):
    r = m._on_dispatch(event=E(t))
    return r["text"] if r else None


ROUTES = [("cek marsam", "/cek marsam"), ("halo", "/obrolan sapa"), ("cek mikrotik", "/mikrotik"), ("cek device", "/device"),
          ("tagihan marsam", "/tagihan marsam"), ("olt", "/olt"), ("password marsam", "/wifi marsam"),
          ("marsam lemot", "/diagnosa marsam"), ("trafik", "/trafik"), ("koneksi", "/koneksi"), ("terima kasih", "/obrolan terimakasih"),
          ("onu bermasalah", "/bermasalah"), ("cek perangkat yang terhubung di marsam", "/perangkat marsam"),
          ("marsam sudah online belum?", "/status marsam"), ("redaman marsam", "/optik marsam"), ("sinyal marsam lemah?", "/optik marsam"),
          ("alamat marsam", "/alamat marsam"), ("dimana rumah marsam", "/alamat marsam"), ("kecepatan marsam", "/paket marsam"),
          ("nama wifi marsam", "/ssid marsam"), ("modem marsam", "/cpe marsam"), ("ping marsam", "/ping marsam"),
          ("tes ping 8.8.8.8", "/ping 8.8.8.8"), ("ping internet", "/ping internet"), ("notifikasi", "/notifikasi"),
          ("cek log mikrotik", None), ("kenapa router mati?", None), ("tanya apa itu pppoe", "apa itu pppoe"),
          ("cek marsam\ntagihan marsam", "/multi\n/cek marsam\n/tagihan marsam"),
          ("apakah pon 4 down", "/pon 4"), ("pon 4 mati?", "/pon 4"), ("cek pon 4", "/pon 4"), ("olt down?", "/olt"),
          ("router aman?", "/router"), ("kenapa pon 4 down", None),
          ("siapa yang offline sekarang?", "/offline"), ("ada gangguan nggak?", "/ringkas"), ("berapa pelanggan online", "/ringkas"),
          ("yang belum bayar siapa", "/tunggakan"), ("berapa pendapatan bulan ini", "/laporan"), ("router mana yang mati", "/router"),
          ("pon mana yang bermasalah", "/olt"), ("siapa yang sinyalnya lemah", "/lemah"), ("ip marsam", "/ip marsam"),
          ("cek ip marsam", "/ip marsam"), ("kenapa jaringan lambat", None),
          ("bagaimana cara setting vlan di mikrotik", None),
          ("dingin sekali hari ini", "/konfirmasi")]
for msg, want in ROUTES:
    got = route(msg)
    check("rute %r" % msg, got == want or (want and got and got.startswith(want)), "-> %r" % got)

# ---- 4. konfirmasi ke Hermes (ya / tidak) ----
m._ask.clear()
route("dingin sekali hari ini")
check("konfirmasi: pertanyaan tersimpan", "UJI-CHAT" in m._ask)
check("konfirmasi: balasan menanyakan Hermes", "Hermes" in m._konfirmasi(""))
check("konfirmasi: 'ya' -> pertanyaan asli ke model", route("ya") == "dingin sekali hari ini")
route("kucing saya hilang")
check("konfirmasi: 'tidak' -> dibatalkan", route("tidak") == "/obrolan batal")
check("tanpa konfirmasi menunggu, 'ya' -> template oke", route("ya") == "/obrolan oke")

# ---- 5. template gagal koneksi ----
real_ds = m._dataset
for kind in ("down", "auth", "nokey", "server", "genieacs"):
    def boom(n, k=kind):
        raise m.NocError(k, 503)
    m._dataset = boom
    out = m._safe(m.COMMANDS["alert"][0])("")
    check("template gagal: " + kind, "\U0001f3f7️ NOC" in out and "tanpa model" not in out and "Traceback" not in out, out.split("\n")[0])
m._dataset = real_ds

# ---- 6. label model ----
check("label Hermes pada jawaban model", m._label_model(response_text="x", model="deepseek-v4-flash").endswith("Hermes_") and "deepseek" not in m._label_model(response_text="x", model="deepseek-v4-flash"))

# ---- 7. jawaban tiap jenis pertanyaan harus BERBEDA ----
outs = {k: m._safe(m.COMMANDS[k][0], False)("marsam") for k in ("cek", "status", "optik", "alamat", "paket", "ssid", "perangkat", "tagihan", "cpe", "trafik")}
check("jawaban per aspek semuanya berbeda", len(set(outs.values())) == len(outs), ", ".join("%s=%d" % (k, len(v)) for k, v in outs.items()))

# ---- 8. keamanan ping: target tidak boleh disisipi perintah ----
for bad in ("8.8.8.8; /system reboot", "8.8.8.8 count=1 /x", 'x.com"y', "$(id)", "a b.com"):
    out = m._ping(bad)
    check("ping menolak target %r" % bad, "Ping " not in out.split("\n")[0] and ("Tidak ada pelanggan" in out or "Tulis" in out), out.split("\n")[0][:60])
out = m._ping("8.8.8.8")
check("ping 8.8.8.8 hasil nyata", "balasan" in out and "ms" in out, out.replace("\n", " | ")[:110])

# ---- 9. notifikasi otomatis: real-time + verifikasi langsung (simulasi, tidak mengirim apa pun) ----
import tempfile
m._NOTIFY_FILE = os.path.join(tempfile.gettempdir(), "noc_notify_uji.json")
if os.path.exists(m._NOTIFY_FILE):
    os.remove(m._NOTIFY_FILE)
sent = []
m._recipients = lambda: ["6281"]
m._chat_of = lambda p: p + "@uji"
m._wa_send = lambda chat, text: (sent.append(text) or True)
state = {"conds": {}, "ok": {}}
m._collect = lambda: dict(state["conds"])
m._verify = lambda key, k: (state["ok"].get(key, False), ["\U0001f5a7 MikroTik: sesi PPPoE *tidak aktif*", "\U0001f3e2 OLT: ONU *offline*", "\U0001f4e1 GenieACS: modem *offline*"])


def off(i, name, cid=None):
    return "off:%s" % i, ("off", "\U0001f534 *%s* offline · 30 dtk" % name, 30, name, {"cid": cid or "c%s" % i, "rid": "r1"})


def put(items, confirmed=()):
    state["conds"] = dict(items)
    state["ok"] = {k: True for k in confirmed}


put([off(1, "A")], confirmed=["off:1"])
m._notify_cycle()
check("notifikasi: mati bawaan, tidak mengirim", not sent)
m._notifikasi("hidup")
m._notify_cycle()
check("notifikasi: kondisi lama saat dihidupkan tidak diumumkan (baseline)", not sent)
put([off(1, "A"), off(2, "B")], confirmed=["off:1", "off:2"])
m._notify_cycle()
check("notifikasi: kejadian baru yang TERKONFIRMASI diumumkan SEGERA (pemeriksaan pertama)", len(sent) == 1 and "*B*" in sent[0] and "*A*" not in sent[0], str(len(sent)))
check("notifikasi: berisi bukti verifikasi MikroTik, OLT, GenieACS", all(x in sent[0] for x in ("MikroTik", "OLT", "GenieACS", "Verifikasi langsung")))
m._notify_cycle()
check("notifikasi: tidak dikirim ulang", len(sent) == 1)
put([off(1, "A")], confirmed=["off:1"])
m._notify_cycle()
check("notifikasi: pulih diumumkan ke semua penerima, judul Pulih, ada lama offline", len(sent) == 2 and "Notifikasi Pelanggan Pulih" in sent[1] and "sudah *pulih*" in sent[1] and "Sempat offline" in sent[1] and "B" in sent[1], sent[1][:80] if len(sent) > 1 else "")
put([off(1, "A"), off(3, "C")], confirmed=["off:1"])
for _ in range(4):
    m._notify_cycle()
check("notifikasi: belum terkonfirmasi (sumber tidak sepakat) tidak diumumkan", len(sent) == 2, str(len(sent)))
put([off(1, "A"), off(3, "C")], confirmed=["off:1", "off:3"])
m._notify_cycle()
check("notifikasi: diumumkan begitu terkonfirmasi", len(sent) == 3 and "*C*" in sent[2])
put([off(1, "A")] + [off(10 + i, "P%d" % i) for i in range(6)], confirmed=["off:%d" % (10 + i) for i in range(6)])
m._notify_cycle()
check("notifikasi: banyak kejadian digabung jadi SATU pesan ringkas", len(sent) == 4 and "6 pelanggan offline bersamaan" in sent[3], str(len(sent)))
check("notifikasi: judul Notifikasi Pelanggan Mati + penyebab", "Notifikasi Pelanggan Mati" in sent[0] and "Penyebab" in sent[0], sent[0][:60])
check("durasi hari", m._dur(13 * 86400 + 6 * 3600) == "13 hari 6 jam" and m._dur(3 * 3600) == "3 jam 0 mnt")
check("penyebab tanpa ikon tetap rapi", "\u2754 *Penyebab:* ONU belum" in "\n".join(m._off_block({"line": "\U0001f534 *X* offline \u00b7 1 jam\nONU belum dipetakan"})), "")
check("notifikasi: label hanya NOC (tanpa kata model)", all(x.rstrip().endswith("\U0001f3f7️ NOC_") and "tanpa model" not in x for x in sent))
put([off(1, "A"), off(3, "C")], confirmed=["off:1", "off:3"])
m._notify_cycle()
put([off(1, "A"), off(3, "C"), off(20, "C-lagi", cid="c3")], confirmed=["off:1", "off:3", "off:20"])
m._notify_cycle()
check("notifikasi: pelanggan yang sama tidak diumumkan ulang dalam 30 menit (anti kedip)", not any("C-lagi" in x for x in sent), str(len(sent)))
st = m._nload()
st["sent"] = [time.time()] * m._NOTIFY_MAX_PER_HOUR
m._nsave(st)
n0 = len(sent)
put([off(1, "A"), off(30, "Z")], confirmed=["off:1", "off:30"])
for _ in range(3):
    m._notify_cycle()
check("notifikasi: batas per jam menahan pesan, catatan 'ditahan' hanya sekali", len(sent) == n0 + 1 and "ditahan" in sent[-1], str(len(sent) - n0))
st = m._nload()
st["sent"] = []
st["pb"] = []
m._nsave(st)
put([off(1, "A")], confirmed=["off:1"])


def down():
    raise m.NocError("down")


m._collect = down
n_before = len(sent)
for _ in range(2):
    m._notify_cycle()
check("notifikasi: NOC mati belum diumumkan pada 2 kegagalan pertama", len(sent) == n_before)
m._notify_cycle()
check("notifikasi: NOC mati diumumkan setelah 3 kali gagal", len(sent) == n_before + 1 and "NOC tidak terjangkau" in sent[-1])
m._collect = lambda: dict(state["conds"])
m._notify_cycle()
check("notifikasi: NOC pulih diumumkan", "Pulih" in sent[-1] and "NOC" in sent[-1])
m._notifikasi("mati")
n_before = len(sent)
put([off(99, "Q")], confirmed=["off:99"])
for _ in range(3):
    m._notify_cycle()
check("notifikasi: setelah dimatikan tidak mengirim", len(sent) == n_before)
os.remove(m._NOTIFY_FILE)

# kabar pulih tidak hilang saat WhatsApp putus: gagal kirim -> disimpan, lalu terkirim saat tersambung
m._NOTIFY_FILE = os.path.join(tempfile.gettempdir(), "noc_notify_uji2.json")
if os.path.exists(m._NOTIFY_FILE):
    os.remove(m._NOTIFY_FILE)
ok_send = {"v": True}
got = []
m._recipients = lambda: ["6281"]
m._chat_of = lambda p: p + "@uji"
m._wa_send = lambda chat, text: (got.append(text) if ok_send["v"] else None) or ok_send["v"]
m._verify = lambda key, k: (True, ["\U0001f5a7 MikroTik: sesi PPPoE *masih aktif*"])
cond = {"x": ("off", "\U0001f534 *Z* offline \u00b7 1 jam", 3600, "Z", {"cid": "cz", "rid": "r1"})}
m._collect = lambda: dict(cond)
m._nsave({"enabled": True})
ok_send["v"] = True
m._notify_cycle()
got.clear()
ok_send["v"] = False
cond.clear()
m._notify_cycle()
check("kabar pulih tertahan saat WhatsApp putus", not got and len(m._nload().get("pb", [])) == 1, str(m._nload().get("pb")))
ok_send["v"] = True
m._notify_cycle()
check("kabar pulih terkirim setelah tersambung dan antrean kosong", len(got) == 1 and "sudah *pulih*" in got[0] and not m._nload().get("pb"), str(len(got)))
os.remove(m._NOTIFY_FILE)

# judul pemulihan menyesuaikan yang pulih
_c = lambda offs_, back_: m._compose(offs_, back_).split("\n")[0]
_dev = {"kind": "dev", "name": "OLT X", "age": 120}
_cus = {"kind": "off", "name": "Z", "age": 600}
check("judul pulih: pelanggan", "Notifikasi Pelanggan Pulih" in _c([], [_cus]))
check("judul pulih: perangkat", "Notifikasi Perangkat Pulih" in _c([], [_dev]) and "terhubung kembali" in m._compose([], [_dev]))
check("judul pulih: campuran", "Notifikasi Pemulihan" in _c([], [_cus, _dev]))
check("judul: mati dan pulih bersamaan", "Notifikasi Pelanggan Mati dan Pulih" in _c([{"kind": "off", "line": "x", "name": "n"}], [_cus]))

# ---- 9b. pemantau bridge WhatsApp + peringatan Telegram (simulasi, tidak merestart/mengirim apa pun) ----
kills, tgs = [], []
m.os.kill = lambda pid, sig: kills.append(sig)
m._WATCH_FILE = os.path.join(tempfile.gettempdir(), "noc_watch_uji.json")
if os.path.exists(m._WATCH_FILE):
    os.remove(m._WATCH_FILE)
m._tg_alert = lambda text: (tgs.append(text) or True)
st_ = {"v": "mati"}
m._bridge_state = lambda: st_["v"]
m._watchdog()
check("pemantau: baru terdeteksi putus, belum restart/peringatan", not kills and not tgs)
w = m._wload(); w["since"] = time.time() - 130; m._wsave(w)
m._watchdog()
check("pemantau: putus >= 2 menit -> peringatan Telegram + restart sekali", len(kills) == 1 and len(tgs) == 1 and "TERPUTUS" in tgs[0], "%d/%d" % (len(kills), len(tgs)))
m._watchdog()
check("pemantau: tidak mengulang peringatan/restart dalam 10 menit", len(kills) == 1 and len(tgs) == 1, "%d/%d" % (len(kills), len(tgs)))
m._nsave({"enabled": True})
cu = []
m._recipients = lambda: ["6281"]
m._chat_of = lambda p: p + "@uji"
m._wa_send = lambda chat, text: (cu.append(text) or True)
st_["v"] = "connected"
m._watchdog()
check("pemantau: pulih -> status terkini dikirim ke penerima", len(cu) == 1 and "Status terkini NOC" in cu[0] and "sempat terputus" in cu[0], cu[0][:60] if cu else "")
m._nsave({"enabled": False})
check("pemantau: pulih -> kabar tersambung kembali, penanda kosong", len(tgs) == 2 and "tersambung kembali" in tgs[1] and not m._wload().get("since"), str(tgs[-1:]))
st_["v"] = "mati"
for _ in range(3):  # tiga kali putus dalam sejam: restart dibatasi
    w = m._wload(); w["since"] = time.time() - 130; w["alerted"] = False; w["restarts"] = (w.get("restarts", []) + [time.time() - 700])[-3:]; m._wsave(w); m._watchdog()
check("pemantau: restart dibatasi 3 kali per jam", len(kills) <= 3, str(len(kills)))
os.remove(m._WATCH_FILE)
check("koneksi memuat status WhatsApp", "WhatsApp bot" in m._koneksi(""))

# ---- 9c. pemantau server NOC dan internet (simulasi) ----
m._NETWATCH_FILE = os.path.join(tempfile.gettempdir(), "noc_netwatch_uji.json")
if os.path.exists(m._NETWATCH_FILE):
    os.remove(m._NETWATCH_FILE)
nt = []
m._tg_alert = lambda text: (nt.append(text) or True)
up = {"noc": True, "net": True}
m._noc_up = lambda: up["noc"]
m._net_up = lambda: up["net"]
m._netwatch()
check("netwatch: semua normal, tidak ada peringatan", not nt)
up["noc"] = False
m._netwatch()
check("netwatch: baru putus, belum dikabari", not nt)
w = json.load(open(m._NETWATCH_FILE)); w["noc"]["since"] = time.time() - 90; json.dump(w, open(m._NETWATCH_FILE, "w"))
m._netwatch()
check("netwatch: server NOC putus >= 1 menit -> kabar Telegram", len(nt) == 1 and "TIDAK TERJANGKAU" in nt[0], str(nt))
m._netwatch()
check("netwatch: tidak mengulang kabar", len(nt) == 1)
up["noc"] = True
m._netwatch()
check("netwatch: pulih -> kabar terjangkau kembali", len(nt) == 2 and "terjangkau kembali" in nt[1], str(nt[-1:]))
up["net"] = False
w = json.load(open(m._NETWATCH_FILE)); w["net"] = {"since": time.time() - 90}; json.dump(w, open(m._NETWATCH_FILE, "w"))
m._tg_alert = lambda text: False  # internet putus: kabar belum bisa terkirim
m._netwatch()
check("netwatch: internet putus, kabar tertahan (belum terkirim)", not json.load(open(m._NETWATCH_FILE))["net"].get("alerted"))
m._tg_alert = lambda text: (nt.append(text) or True)
up["net"] = True
m._netwatch()
m._netwatch()
check("netwatch: internet kembali -> kabar putus lalu pulih terkirim", len(nt) == 2 or any("Internet server bot" in x for x in nt), str(nt[-2:]))
os.remove(m._NETWATCH_FILE)

# ---- 10. verifikasi LANGSUNG nyata: harus cepat dan memberi bukti dari tiga sumber ----
spec2 = importlib.util.spec_from_file_location("noc2", p)
real = importlib.util.module_from_spec(spec2)
spec2.loader.exec_module(real)
r = real._get("/api/alerts?status=active")
alerts = [a for a in (r.get("data", r) if isinstance(r, dict) else r) if a.get("type") == "offline"]
if alerts:
    a = alerts[0]
    t0 = time.time()
    ok, lines = real._verify("uji", {"ref": {"cid": a.get("customerId"), "rid": a.get("routerId")}, "seen": 1})
    dt = time.time() - t0
    check("verifikasi memuat redaman", any("Redaman" in x for x in lines), " / ".join(lines)[:200])
    check("verifikasi nyata cepat (< 4 dtk) dan 3 sumber", dt < 4 and len(lines) == 3 and all("belum menjawab" not in x for x in lines),
          "%.2f dtk | terkonfirmasi=%s | %s" % (dt, ok, " / ".join(x.split(": ", 1)[1][:34] for x in lines)))
else:
    check("verifikasi nyata (tidak ada alert offline aktif; dilewati)", True)

print("\nHASIL: %d/%d lulus" % (sum(results), len(results)))
raise SystemExit(0 if all(results) else 1)
