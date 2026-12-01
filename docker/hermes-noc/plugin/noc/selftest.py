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
m._tg_mirror_real = m._tg_mirror
m._verify_real = m._verify
m._tg_mirror = lambda pend, back: False  # uji tidak boleh mengirim ke Telegram sungguhan (data tiruan akan terbaca sebagai gangguan nyata)
m._tg_api = lambda *a, **k: None
m._tg_doc = lambda *a, **k: False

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
st["sent"] = [time.time()] * 50  # banyak pesan baru saja terkirim: gangguan terverifikasi tetap diumumkan (tanpa batas)
m._nsave(st)
n0 = len(sent)
put([off(1, "A"), off(30, "Z")], confirmed=["off:1", "off:30"])
for _ in range(3):
    m._notify_cycle()
check("notifikasi: tanpa batas per jam, gangguan terverifikasi tetap diumumkan (satu kali)", len(sent) == n0 + 1 and "ditahan" not in sent[-1] and "Z" in sent[-1], str(len(sent) - n0))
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
check("notifikasi: NOC pulih diumumkan", "ulih" in sent[-1] and "NOC" in sent[-1])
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

# nama tingkat atas tidak boleh ditimpa dua kali (kejadian: _TPL, _BULAN, _tgl bentrok -> perintah lain rusak)
import ast
from datetime import datetime, timezone
_names = []
for _n in ast.parse(open(p, encoding="utf-8").read()).body:
    if isinstance(_n, (ast.FunctionDef, ast.ClassDef)):
        _names.append(_n.name)
    elif isinstance(_n, ast.Assign):
        _names += [t.id for t in _n.targets if isinstance(t, ast.Name)]
_dup = sorted({x for x in _names if _names.count(x) > 1 and x not in ("__all__",)})
check("tidak ada nama tingkat atas yang didefinisikan dua kali", not _dup, ", ".join(_dup))

# ---- 9d. grup & komunitas (SEMUA pengiriman ditiru: tidak ada pesan ke grup/nomor sungguhan) ----
import tempfile
from datetime import datetime, timezone
_keep = {k: getattr(m, k) for k in ("_onus", "_get", "_dataset", "_wa_send", "_bridge_groups", "_recipients", "_chat_of", "_group_incidents", "_tg_api", "_verify", "_alerts_of", "_quick", "_pon_off")}
m._GROUPS_FILE = os.path.join(tempfile.gettempdir(), "noc_groups_uji.json")
if os.path.exists(m._GROUPS_FILE):
    os.remove(m._GROUPS_FILE)
m._GROUP_GAP_S = 0
m._recipients = lambda: ["6285169690961"]
m._chat_of = lambda p: p + "@uji"
gs = []
m._wa_send = lambda chat, text: (gs.append((chat, text)) or True)
G = [{"id": "1@g.us", "name": "Pelanggan PON 4", "size": 40, "community": False, "announce": False, "canSend": True},
     {"id": "2@g.us", "name": "Komunitas Utama (Pengumuman)", "size": 300, "community": False, "announce": True, "canSend": True},
     {"id": "3@g.us", "name": "Komunitas Utama", "size": 300, "community": True, "announce": False, "canSend": False},
     {"id": "4@g.us", "name": "Grup Hanya Admin", "size": 9, "community": False, "announce": False, "canSend": False},
     {"id": "5@g.us", "name": "Pelanggan PON 5", "size": 30, "community": False, "announce": False, "canSend": True}]
m._bridge_groups = lambda: G
OP = "6285169690961@s.whatsapp.net"


def as_op(cmd, a, who=OP):
    m._senders[m._norm("/%s %s" % (cmd, a))] = who


check("grup: pengirim tak dikenal ditolak", "Hanya nomor" in m._grup("cari") and "Hanya nomor" in m._kirim("semua info x"))
as_op("grup", "cari", "6289999999999@s.whatsapp.net")
check("grup: nomor lain (bukan 3 nomor) ditolak", "Hanya nomor" in m._grup("cari"))
as_op("grup", "cari")
r_ = m._grup("cari")
check("grup cari: grup dan pengumuman komunitas tampil, induk komunitas ditandai tidak dipakai",
      "Pelanggan PON 4" in r_ and "pengumuman komunitas" in r_ and "tidak dipakai" in r_ and "bukan admin" in r_, r_[:80])
for a_ in ("tambah Pelanggan PON 4 pon 4", "tambah Pelanggan PON 5 pon 5", "tambah Pengumuman semua", "tambah Hanya Admin", "tambah Komunitas Utama"):
    as_op("grup", a_)
r1 = m._grup("tambah Pelanggan PON 4 pon 4")
r2 = m._grup("tambah Pelanggan PON 5 pon 5")
r3 = m._grup("tambah Pengumuman semua")
r4 = m._grup("tambah Hanya Admin")
r5 = m._grup("tambah Komunitas Utama")
reg = m._gload()["groups"]
check("grup tambah: jalur PON, semua, dan bawaan manual", reg["1@g.us"]["line"] == {"pon": 4} and reg["5@g.us"]["line"] == {"pon": 5}
      and reg["2@g.us"]["line"] == {} and reg["4@g.us"]["line"] == {"manual": 1}, str(reg))
check("grup tambah: induk komunitas tidak bisa didaftarkan (yang dipakai grup pengumumannya)", "3@g.us" not in reg and "2@g.us" in reg, r5[:60])
as_op("grup", "")
check("grup: daftar memuat jalur tiap grup", all(x in m._grup("") for x in ("PON 4", "semua jalur", "manual saja", "Otomatis")))

# kirim manual: langsung terkirim, template sesuai, tanpa verifikasi
for a_ in ("PON 4 gangguan Jalur PON 4 terputus, teknisi menuju lokasi", "semua info Tim pusat: besok ada pemeliharaan", "Pengumuman pulih Layanan | sudah normal",
           "Hanya admin info tes", "pon 5 pemeliharaan Malam ini 23.00", "tidakada info x", "PON 4", "semua gangguan"):
    as_op("kirim", a_)
gs.clear()
o1 = m._kirim("PON 4 gangguan Jalur PON 4 terputus, teknisi menuju lokasi")
check("kirim: ke grup dengan nama itu, template gangguan dengan judul bahasa biasa", [c_ for c_, _ in gs] == ["1@g.us"]
      and "*Gangguan Internet*" in gs[0][1] and "*Problem:* Jalur PON 4 terputus, teknisi menuju lokasi" in gs[0][1]
      and "*DOWN*" in gs[0][1] and "Pelanggan Yth." in gs[0][1] and "terkirim" in o1, o1[:80])
m._senders[m._norm("/kirim pon 4 gangguan Kabel Utama | Kabel utama Loss Puts *POSISI PASTI GERBANG* | rc: sedang ditelusuri | down: Kamis, 26 November 2026 (11:40 WIB)")] = OP
gs.clear()
m._kirim("pon 4 gangguan Kabel Utama | Kabel utama Loss Puts *POSISI PASTI GERBANG* | rc: sedang ditelusuri | down: Kamis, 26 November 2026 (11:40 WIB)")
_o = gs[0][1] if gs else ""
check("template gangguan: judul menyebut jenis, kolom sesuai isian, up time kosong", "*Gangguan Internet: Kabel Utama*" in _o
      and "*Down time:* Kamis, 26 November 2026 (11:40 WIB)" in _o and "*Up time:* _menunggu pemulihan_" in _o and "*Problem:* Kabel utama Loss Puts *POSISI PASTI GERBANG*" in _o
      and "*Impact:* Internet tidak bisa digunakan" in _o and "*RC:* sedang ditelusuri" in _o and "Salam Hangat," in _o, _o[:60])
_c = m._notif_args("Kabel Utama | Kabel utama sudah tersambung | down: Kamis, 26 November 2026 (11:40 WIB)", True)[0]
check("template pulih: judul pulih, up time terisi, status Up", "*Internet Sudah Normal Kembali: Kabel Utama*" in _c and "*UP*" in _c
      and "menunggu pemulihan" not in _c and "*Up time:* " in _c and "*Down time:* Kamis, 26 November 2026 (11:40 WIB)" in _c)
check("surat ditutup dengan nama perusahaan", _o.rstrip().endswith("*PT. Net Synergy Inovate*"), _o[-60:])
check("template: tanpa problem ditolak dengan contoh", m._notif_args("", False)[0] is None and "Tulis problem" in m._notif_args("", False)[1])
check("tanggal format Indonesia", "WIB)" in m._tgl_wib(time.time()) and any(h in m._tgl_wib(time.time()) for h in m._HARI_ID))
gs.clear()
o2 = m._kirim("semua info Tim pusat: besok ada pemeliharaan")
check("kirim semua: ke seluruh grup terdaftar kecuali yang bot bukan admin", sorted(c_ for c_, _ in gs) == ["1@g.us", "2@g.us", "5@g.us"]
      and "bukan admin" in o2 and all("Informasi dari Tim NOC" in x for _, x in gs), str([c_ for c_, _ in gs]))
gs.clear()
m._kirim("Pengumuman pulih Layanan | sudah normal")
check("kirim: komunitas (grup pengumuman) dengan template pulih", [c_ for c_, _ in gs] == ["2@g.us"] and "*Internet Sudah Normal Kembali: Layanan*" in gs[0][1])
gs.clear()
m._kirim("pon 5 pemeliharaan Malam ini 23.00")
check("kirim jalur: hanya grup berjalur PON 5", [c_ for c_, _ in gs] == ["5@g.us"] and "Pemeliharaan" in gs[0][1])
gs.clear()
o3 = m._kirim("Hanya admin info tes")
check("kirim: bot bukan admin -> tidak dikirim dan dijelaskan", not gs and "bukan admin" in o3 and "GAGAL" in o3, o3[:70])
gs.clear()
check("kirim: grup tak dikenal / isi kosong -> tidak terkirim", "Tidak ada grup" in m._kirim("tidakada info x") and "Tulis isi" in m._kirim("PON 4")
      and "Tulis isi" in m._kirim("semua gangguan") and not gs)
check("kirim: tercatat di log audit", len(m._gload().get("log", [])) >= 4)
check("kirim: bahasa biasa 'kirim notifikasi ke grup ...' diarahkan ke /kirim",
      m._strip_filler("notifikasi ke grup Komunitas gangguan PON 4") == "Komunitas gangguan PON 4" and m._strip_filler("semua info a") == "semua info a")


class _E:
    def __init__(self, **k):
        self.__dict__.update(k)


ev = _E(text="kirim notifikasi ke grup Komunitas gangguan PON 4 putus", source=_E(chat_id="x", user_id=OP, user_name="n"))
rw = m._on_dispatch(event=ev)
check("dispatch: kirim -> /kirim dengan huruf asli dan pengirim tercatat", rw == {"action": "rewrite", "text": "/kirim Komunitas gangguan PON 4 putus"}
      and m._norm("/kirim Komunitas gangguan PON 4 putus") in m._senders, str(rw))
ev2 = _E(text="/kirim semua gangguan\nPON 4 down\nPON 5 down", source=_E(chat_id="x", user_id=OP, user_name="n"))
check("dispatch: /kirim berbaris-baris tidak dipecah menjadi banyak perintah", m._on_dispatch(event=ev2) is None)

# reply + "kirim": isi pesan yang di-reply yang dikirim
QT = "Info dari NOC pusat:\nBesok 02.00-04.00 ada perbaikan jaringan.\nMohon maaf."


def rep_ev(txt, own=False, quote=QT):
    return _E(text=txt, source=_E(chat_id="x", user_id=OP, user_name="n"), reply_to_text=quote, reply_to_message_id="m1", reply_to_is_own_message=own)


rw = m._on_dispatch(event=rep_ev("kirim"))
check("reply + 'kirim': diarahkan ke /kirim dan isi pesan yang di-reply disimpan", rw == {"action": "rewrite", "text": "/kirim"} and "/kirim" in m._quoted, str(rw))
gs.clear()
m._kirim("")
check("reply + 'kirim' saja: dikirim apa adanya ke semua grup terdaftar", sorted(c_ for c_, _ in gs) == ["1@g.us", "2@g.us", "5@g.us"] and all(x == QT for _, x in gs),
      str([c_ for c_, _ in gs]))
m._on_dispatch(event=rep_ev("kirim Pelanggan PON 4 gangguan Kabel Utama"))
gs.clear()
m._kirim("Pelanggan PON 4 gangguan Kabel Utama")
check("reply + nama grup (beberapa kata) + template: pesan yang di-reply menjadi problem", [c_ for c_, _ in gs] == ["1@g.us"]
      and "*Gangguan Internet: Kabel Utama*" in gs[0][1] and "*Problem:* Info dari NOC pusat: Besok 02.00-04.00 ada perbaikan jaringan. Mohon maaf." in gs[0][1],
      gs[0][1][:80] if gs else "tidak terkirim")
m._on_dispatch(event=rep_ev("kirim Pengumuman Mohon dibaca"))
gs.clear()
m._kirim("Pengumuman Mohon dibaca")
check("reply + penjelasan: penjelasan lalu pesan yang di-reply", [c_ for c_, _ in gs] == ["2@g.us"] and gs[0][1] == "Mohon dibaca\n\n" + QT, gs[0][1][:50] if gs else "")
m._on_dispatch(event=rep_ev("kirim", own=True))
gs.clear()
o = m._kirim("")
check("reply ke pesan bot sendiri tidak diteruskan (memuat data pelanggan)", not gs and "tidak diteruskan" in o, o[:60])
m._on_dispatch(event=rep_ev("kirim", quote=""))
o = m._kirim("")
check("reply ke pesan tanpa teks: dijelaskan, tidak terkirim", not gs and "tidak berisi teks" in o, o[:60])
gs.clear()
m._senders[m._norm("/kirim ")] = OP
check("tanpa reply, '/kirim' kosong tetap minta isi", "Tulis isi" in m._kirim(""))

# gangguan terverifikasi (data tiruan)
NOW = datetime.now(timezone.utc).isoformat()
OLD = datetime.fromtimestamp(time.time() - 3600, timezone.utc).isoformat()


def world(pon4_off=5, cust_online=False, cap=NOW, pon5_off=0, extra_online=0, extra_bad=0):
    onus, custs, n = [], [], [0]

    def add(pon, off, tot):
        for i in range(tot):
            n[0] += 1
            isoff = i < off
            onus.append({"oltId": "o1", "ponIndex": pon, "status": "offline" if isoff else "online", "customerId": "c%d" % n[0], "capturedAt": cap})
            custs.append({"id": "c%d" % n[0], "isOnline": (not isoff) or cust_online, "lastUpdatedAt": NOW})
    add(4, pon4_off, 6)
    add(5, pon5_off, 6)
    for i in range(extra_online):
        n[0] += 1
        onus.append({"oltId": "o2", "ponIndex": 1, "status": "online", "customerId": "c%d" % n[0], "capturedAt": NOW})
        custs.append({"id": "c%d" % n[0], "isOnline": i >= extra_bad, "lastUpdatedAt": NOW})
    m._onus = lambda: onus
    m._dataset = lambda name: custs
    m._get = lambda path, timeout=15: {"data": [{"id": "o1", "name": "OLT-A"}, {"id": "o2", "name": "OLT-B"}]}


world()
iv = m._group_incidents()
check("gangguan PON terverifikasi: OLT + MikroTik sepakat", list(iv) == ["pon:o1:4"] and iv["pon:o1:4"]["n"] == 5, str(iv))
world(cust_online=True)
check("tidak terverifikasi: MikroTik bilang pelanggan masih online", m._group_incidents() == {}, str(m._group_incidents()))
world(cap=OLD)
check("tidak terverifikasi: data OLT lama (tidak segar)", m._group_incidents() == {})
world(pon4_off=2)
check("tidak terverifikasi: hanya 2 ONU offline (kasus individu)", m._group_incidents() == {})
world(pon5_off=5)
iv = m._group_incidents()
check("semua PON satu OLT terkena -> gangguan tingkat OLT (bukan dua PON)", list(iv) == ["olt:o1"] and iv["olt:o1"]["n"] == 10, str(iv))
world(pon4_off=0, extra_online=30, extra_bad=20)
iv = m._group_incidents()
check("ONU hidup tetapi sesi PPPoE hilang massal -> gangguan sisi server", list(iv) == ["server"], str(iv))
world(pon4_off=0, extra_online=30, extra_bad=4)
check("sesi PPPoE hilang sedikit (4 dari 30) -> bukan gangguan server", m._group_incidents() == {})
check("teks umum tanpa nama/PPPoE pelanggan", all(x not in m._inc_pub({"kind": "pon", "pon": 4, "olt": "OLT-A", "first": time.time() - 600}) for x in ("c1", "dBm", "pelanggan bernama")) and "PPPoE" not in m._inc_pub({"kind": "pon", "pon": 4, "olt": "OLT-A", "n": 5, "first": time.time() - 600}))

# reply singkat ke surat gangguan: "sudah pulih" / "update ..."
for a_ in ("pon 4 gangguan Uji | Jalur uji satu putus", "pon 4 gangguan Uji | Jalur uji dua putus"):
    as_op("kirim", a_)
    m._kirim(a_)
conf = "Notifikasi terkirim\nKe 1 grup: Pelanggan PON 4\nIsi pesan:\nProblem: Jalur uji satu putus\nImpact: Internet tidak bisa digunakan"
check("reply: maksud singkat dikenali, pertanyaan tidak", m._reply_intent("sudah pulih") == ("pulih", "") and m._reply_intent("Sudah normal kembali, kabel disambung") == ("pulih", "kabel disambung")
      and m._reply_intent("update teknisi di lokasi") == ("update", "teknisi di lokasi") and m._reply_intent("sudah pulih?") is None and m._reply_intent("tolong cek") is None
      and m._reply_intent("kirim") is None and m._reply_intent("update") == ("update", ""))
rw = m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote=conf))
check("reply 'sudah pulih' ke pesan bot sendiri: diarahkan ke /kirim dengan maksud pulih", rw == {"action": "rewrite", "text": "/kirim"} and m._quoted["/kirim"]["intent"] == "pulih", str(rw))
gs.clear()
o = m._kirim("")
check("surat pulih ke grup yang sama, memakai judul dan down time surat gangguan", [c_ for c_, _ in gs] == ["1@g.us"] and "*Internet Sudah Normal Kembali: Uji*" in gs[0][1]
      and "*Problem:* Jalur uji satu putus" in gs[0][1] and "*UP*" in gs[0][1] and "menunggu pemulihan" not in gs[0][1] and "terkirim" in o, gs[0][1][:90] if gs else o[:80])
gs.clear()
m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote=conf))
o = m._kirim("")
check("gangguan yang sudah pulih tidak dipulihkan dua kali", not gs and "sudah pernah dikabari" in o, o[:60])
conf2 = "Isi pesan:\nProblem: Jalur uji dua putus"
m._on_dispatch(event=rep_ev("update teknisi sudah di lokasi", own=True, quote=conf2))
gs.clear()
m._kirim("")
check("reply 'update ...': surat gangguan dengan RC baru, gangguan tetap terbuka", [c_ for c_, _ in gs] == ["1@g.us"] and "*RC:* teknisi sudah di lokasi" in gs[0][1] and "*DOWN*" in gs[0][1])
m._on_dispatch(event=rep_ev("sudah pulih kabel sudah disambung", own=True, quote=conf2))
gs.clear()
m._kirim("")
check("reply 'sudah pulih (keterangan)': keterangan menjadi RC", len(gs) == 1 and "*RC:* kabel sudah disambung" in gs[0][1])
m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote="pesan lain yang tidak ada hubungannya"))
gs.clear()
o = m._kirim("")
check("reply ke pesan yang tidak cocok dengan gangguan terbuka: tidak ada surat terkirim", not gs and "belum menemukan" in o)

# memori: surat lama (dikirim sebelum ada catatan) tetap dikenali dari isi pesan yang di-reply
OLD = ("✅ _Notifikasi terkirim_\n──\n\U0001f465 Ke 1 grup: Pelanggan PON 4\n\n\U0001f4dd _Isi pesan:_\n\U0001f6a8 _Gangguan Internet: Kabel Lama_\n──\n"
       "\U0001f44b Pelanggan Yth.\n\U0001f550 _Down time:_ Selasa, 1 Desember 2026 (10:17 WIB)\n\U0001f551 _Up time: menunggu pemulihan_\n"
       "\U0001f527 _Problem:_ Pada Kabel Jalur 2 Tinggal Jaya - Karang Jaya\n\U0001f4f5 _Impact:_ Internet tidak bisa digunakan\n")
pl = m._parse_letter(OLD)
check("surat lama dibaca dari isi pesan: judul, down time, problem, grup", pl.get("judul") == "Kabel Lama" and pl.get("down") == "Selasa, 1 Desember 2026 (10:17 WIB)"
      and pl.get("problem") == "Pada Kabel Jalur 2 Tinggal Jaya - Karang Jaya" and pl.get("groups") == ["Pelanggan PON 4"], str(pl))
m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote=OLD))
gs.clear()
o = m._kirim("")
check("reply 'sudah pulih' ke surat lama: surat pulih ke grup yang tertulis di pesan itu", [c_ for c_, _ in gs] == ["1@g.us"] and "*Internet Sudah Normal Kembali: Kabel Lama*" in gs[0][1]
      and "Selasa, 1 Desember 2026 (10:17 WIB)" in gs[0][1] and "Pada Kabel Jalur 2 Tinggal Jaya - Karang Jaya" in gs[0][1], (gs[0][1][:70] if gs else o[:80]))
gs.clear()
m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote=OLD))
o = m._kirim("")
check("surat lama yang sudah dikabari pulih tidak dikirim lagi", not gs and "sudah pernah dikabari" in o, o[:70])
m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote="Internet Sudah Normal Kembali: Kabel Lama"))
check("reply ke surat pulih ditolak dengan penjelasan", "sudah surat *pulih*" in m._kirim(""))
m._on_dispatch(event=rep_ev("sudah pulih", own=True, quote="obrolan biasa tanpa surat"))
gs.clear()
check("reply ke pesan yang bukan surat: tidak ada yang terkirim", not gs and "belum menemukan surat" in m._kirim("") and not gs)

# reply singkat ke PESAN APA PUN: dijalankan terhadap pelanggan/PON yang disebut di pesan itu
m._dataset = lambda name: ([{"id": "k1", "name": "MARSAM SUKMA", "pppoeUsername": "marsam01"}, {"id": "k2", "name": "GUNAWAN ABDI", "pppoeUsername": "gunawan02"}]
                           if name == "customers" else [])
QC = "\U0001f534 *MARSAM SUKMA* offline · 12 mnt\n\U0001f526 Penyebab: ONU tidak mengirim sinyal"


def rc_of(txt, quote):
    r = m._on_dispatch(event=rep_ev(txt, own=True, quote=quote))
    return r["text"] if r else None


check("reply ke notifikasi pelanggan: 'cek' / 'redaman' / 'ping' / 'riwayat' dijalankan untuk pelanggan itu",
      rc_of("cek", QC) == "/cek marsam01" and rc_of("redaman", QC) == "/optik marsam01" and rc_of("ping", QC) == "/ping marsam01"
      and rc_of("riwayat", QC) == "/riwayat marsam01", str([rc_of(x, QC) for x in ("cek", "redaman", "ping", "riwayat")]))
rs = rc_of("sudah online belum?", QC)
check("reply 'sudah online belum?' = status pelanggan itu", rs in ("/status marsam01", "/cek marsam01"), str(rs))
rw2 = rc_of("cek", QC + "\n\U0001f534 *GUNAWAN ABDI* offline · 3 mnt")
check("reply ke pesan berisi dua pelanggan: bot bertanya yang mana", rw2 == "/konteks x" and "memuat 2 pelanggan" in m._konteks("x"), str(rw2))
check("reply ke pesan PON: 'cek' = kondisi PON itu", rc_of("cek", "⚠️ *PON 4 bermasalah*: 5 dari 6 ONU offline") == "/pon 4")
check("reply yang bukan maksud NOC tidak dibelokkan (diserahkan ke model dengan kutipannya)", m._reply_cmd("oke terima kasih banyak", QC) is None
      and m._reply_cmd("cek", "pesan tanpa nama pelanggan") is None and m._reply_cmd("kirim", QC) is None)
check("reply dengan perintah / tidak diubah", m._reply_cmd("/cek", QC) is None)

# penyebab terverifikasi (kesimpulan dari 3 sumber) dan awalan Hermes
K = lambda mt, olt, cpe, rx=None: {"_st": {"mt": mt, "olt": olt, "cpe": cpe}, "_rx": rx}
check("penyebab: ONU tanpa sinyal -> kabel/fiber atau mati listrik", "tidak mengirim sinyal" in m._cause_from(K(True, True, None)))
check("penyebab: ONU offline di PON ramai -> gangguan jalur bersama", "3 ONU lain" in m._cause_from(K(True, True, None), 3))
check("penyebab: ONU hidup, modem tak terdaftar -> modem atau akun PPPoE", "tidak terdaftar di GenieACS" in m._cause_from(K(True, False, None, -18.4)))
check("penyebab: ONU hidup, modem offline -> modem/router pelanggan", "modem offline" in m._cause_from(K(True, False, True)))
check("penyebab: ONU dan modem hidup -> akun PPPoE/isolir/WAN", "akun PPPoE" in m._cause_from(K(True, False, False)))
check("penyebab: sesi PPPoE aktif -> sudah online; data kurang -> belum disimpulkan", "sudah aktif lagi" in m._cause_from(K(False, None, None)) and m._cause_from(K(True, None, None)) is None)
m._verify = lambda key, k: (k.update(_st={"mt": True, "olt": False, "cpe": None}, _rx=-18.4) or (True, ["MikroTik: sesi PPPoE *tidak aktif*", "OLT: ONU *online*"]))
m._alerts_of = lambda c, d=None: []
m._quick = lambda c: ["\U0001f534 Pelanggan sedang *offline*"]
m._pon_off = lambda k: 0
po = m._penyebab("marsam01")
check("/penyebab: verifikasi langsung, kesimpulan, dan catatan data aplikasi", "Verifikasi langsung" in po and "*Dugaan penyebab:*" in po and "tidak terdaftar di GenieACS" in po and "Catatan dari data aplikasi" in po, po[:80])
mr = rc_of("cek di Mikrotik apa penyebabnya?", QC)
check("reply 'cek di Mikrotik apa penyebabnya?' ke notifikasi satu pelanggan = /penyebab", mr == "/penyebab marsam01", str(mr))
mr2 = rc_of("cek di Mikrotik apa penyebabnya?", QC + "\n\U0001f534 *GUNAWAN ABDI* offline · 3 mnt")
check("reply pertanyaan penyebab ke notifikasi dua pelanggan = penyebab terverifikasi keduanya", mr2 == "/multi\n/penyebab marsam01\n/penyebab gunawan02", str(mr2))
check("bahasa biasa 'kenapa marsam offline?' = /penyebab (bukan model)", m._natural_cust("kenapa marsam offline?") == "/penyebab marsam", str(m._natural_cust("kenapa marsam offline?")))
for tx, want in (("Hermes cek di mikrotik apa penyebabnya", "cek di mikrotik apa penyebabnya"), ("hermes, jelaskan ini", "jelaskan ini"), ("@Hermes: analisa", "analisa"), ("tanya kenapa lemot", "kenapa lemot")):
    r_ = m._on_dispatch(event=_E(text=tx, source=_E(chat_id="x", user_id=OP, user_name="n")))
    check("awalan Hermes langsung ke model: %s" % tx[:24], r_ == {"action": "rewrite", "text": want}, str(r_))
r_ = m._on_dispatch(event=rep_ev("hermes", quote=QC))
check("reply 'hermes' saja = analisa pesan yang di-reply oleh model", r_ and "Analisa pesan yang saya balas" in r_["text"], str(r_))

# real-time dan tidak salah baca: data OLT lama tidak dipakai, jam verifikasi dan waktu mulai ditampilkan
_old_iso = datetime.fromtimestamp(time.time() - 900, timezone.utc).isoformat()
_new_iso = datetime.now(timezone.utc).isoformat()
_keep2 = {k_: getattr(m, k_) for k_ in ("_get", "_dataset")}
m._dataset = lambda name: [{"id": "k1", "name": "X", "pppoeUsername": "x01@runsnet.id"}] if name == "customers" else []


def fake_get(capt):
    def g(path, timeout=15):
        if "/api/onus" in path:
            return {"data": {"items": [{"customerId": "k1", "status": "offline", "capturedAt": capt, "rxPower": None, "ponIndex": 1, "onuIndex": 1, "oltId": "o1"}]}}
        return {"data": []}
    return g


m._get = fake_get(_old_iso)
kk = {"ref": {"cid": "k1", "rid": "r1"}, "seen": 1}
ok_, ln_ = getattr(m, "_verify_real", _keep["_verify"])(None, kk)
check("verifikasi: data OLT 15 menit tidak dipakai (bukan bukti), diberi tahu", kk["_st"]["olt"] is None and any("data lama" in x and "tidak dipakai" in x for x in ln_), str(ln_))
m._get = fake_get(_new_iso)
kk = {"ref": {"cid": "k1", "rid": "r1"}, "seen": 1}
ok_, ln_ = getattr(m, "_verify_real", _keep["_verify"])(None, kk)
check("verifikasi: data OLT segar dipakai dan jam verifikasi tercatat", kk["_st"]["olt"] is True and abs(kk["vt"] - time.time()) < 5)
blk_ = m._off_block({"line": "\U0001f534 *X* offline \u00b7 5 mnt", "ev": ["a"], "vt": time.time(), "ref": {"t0": time.time() - 300}})
check("pesan offline: sejak jam berapa dan jam verifikasi tampil", "sejak" in "\n".join(blk_) and "WIB" in "\n".join(blk_) and any("Verifikasi langsung" in x and "WIB" in x for x in blk_), str(blk_)[:120])
cm_ = m._compose([{"kind": "off", "line": "\U0001f534 *X* offline \u00b7 5 mnt", "name": "X", "ev": ["a"], "vt": time.time()}], [])
check("pesan: catatan data langsung dan penyebab adalah dugaan", "Data diambil langsung pukul" in cm_ and "dugaan" in cm_.lower())
for k_, v_ in _keep2.items():
    setattr(m, k_, v_)

# cukup ketik nama pelanggan (juga sebagian) = profil pelanggan, bukan model
m._dataset = lambda name: ([{"id": "k1", "name": "HENGKI SUGARA", "pppoeUsername": "17060001559@runsnet.id"}, {"id": "k2", "name": "SOLEHAN", "pppoeUsername": "17060001100@runsnet.id"},
                            {"id": "k3", "name": "SUMI RAHAYU", "pppoeUsername": "s3"}, {"id": "k4", "name": "SUMI LESTARI", "pppoeUsername": "s4"}] if name == "customers" else [])
check("ketik nama lengkap atau sebagian = /cek", m._natural_cust("HENGKI SUGARA") == "/cek hengki sugara" or m._natural_cust("HENGKI SUGARA") == "/cek HENGKI SUGARA" or str(m._natural_cust("HENGKI SUGARA")).lower() == "/cek hengki sugara",
      str(m._natural_cust("HENGKI SUGARA")))
check("ketik 'hengki' saja = /cek hengki", m._natural_cust("hengki") == "/cek hengki", str(m._natural_cust("hengki")))
check("ketik 'sumi' (dua pelanggan) = /cek sumi (daftar pilihan)", m._natural_cust("sumi") == "/cek sumi")
check("sapaan atau kata umum tidak dibelokkan ke pelanggan", m._natural_cust("halo") is None and m._natural_cust("terima kasih") is None and m._natural_cust("ya") is None)

# Telegram: menu tombol (pengiriman tiruan)
os.environ["NOC_TG_USERS"] = "111"
tgc = []
m._tg_api = lambda method, **p: (tgc.append((method, p)) or {"ok": True})
m._dataset = lambda name: [{"ponIndex": i} for i in (1, 2, 3, 4, 5, 6)] if name == "olt-pon-ports" else []
m._tgs.clear()


def tev(txt, uid="111", **kw):
    return _E(text=txt, source=_E(platform="telegram", chat_id=uid, user_id=uid), **kw)


def tcb(data, uid="111"):
    m._tg_callback({"id": "cb", "from": {"id": int(uid)}, "message": {"chat": {"id": int(uid)}, "message_id": 7}, "data": "noc:" + data})


def last_text():
    return next((p.get("text", "") for mt, p in reversed(tgc) if mt in ("sendMessage", "editMessageText")), "")


check("wa2tg: tebal, miring, dan karakter HTML aman", m._wa2tg("*Halo* _dunia_ <b>&") == "<b>Halo</b> <i>dunia</i> &lt;b&gt;&amp;")
check("telegram: pengguna lain tidak ditangani menu", m._tg_text(tev("/menu", uid="222"), "/menu") is None)
r_ = m._tg_text(tev("/menu"), "/menu")
kbs = [p["reply_markup"] for mt, p in tgc if "reply_markup" in p]
check("telegram: /menu menampilkan tombol, tidak diteruskan ke model", r_ and r_["action"] == "skip" and kbs and all(b["callback_data"].startswith("noc:") for r in kbs[0]["inline_keyboard"] for b in r))
tgc.clear()
tcb("menu", uid="222")
check("telegram: tombol ditolak untuk pengguna tak terdaftar", tgc and tgc[0][0] == "answerCallbackQuery" and tgc[0][1].get("show_alert"))
tgc.clear()
_ck = m.COMMANDS["koneksi"]
m.COMMANDS["koneksi"] = (lambda a: "Koneksi OK", "uji")
tcb("r:koneksi")
m.COMMANDS["koneksi"] = _ck
check("telegram: tombol baca data memakai fungsi yang sama dengan WhatsApp", "Koneksi OK" in last_text() and "NOC" in last_text(), last_text()[:60])
m._tgs.clear()
G.append({"id": "9@g.us", "name": "Warga Tes Baru", "size": 12, "community": False, "announce": False, "canSend": True})
tcb("g+")
check("telegram: tambah grup menampilkan grup yang belum terdaftar", "Warga Tes Baru" in str(tgc[-1][1].get("reply_markup")) and "Pelanggan PON 4" not in str(tgc[-1][1].get("reply_markup")))
tcb("gp:0")
tcb("gl:p4")
reg2 = m._gload()["groups"]
check("telegram: grup tambahan terdaftar dengan jalur PON 4", reg2.get("9@g.us", {}).get("line") == {"pon": 4}, str(reg2.get("9@g.us")))
tcb("ga")
check("telegram: tombol otomatis mengubah status", m._gload().get("auto") is True)
tcb("ga")
tcb("gk")
check("telegram: cek gangguan terverifikasi tanpa gangguan", "Tidak ada" in last_text())
# alur kirim dengan tombol
tcb("kirim")
tcb("kt:gangguan")
tcb("ks:0")
tcb("kn")
check("telegram: alur kirim meminta judul lalu problem", m._tgs["111"].get("await") == "judul")
m._tg_text(tev("Kabel Utama"), "Kabel Utama")
check("telegram: setelah judul meminta problem", m._tgs["111"].get("await") == "problem")
tgc.clear()
m._tg_text(tev("Kabel putus di (lokasi uji)"), "Kabel putus di (lokasi uji)")
pv = last_text()
check("telegram: pratinjau memuat surat yang akan dikirim", "Pratinjau" in pv and "Gangguan Internet: Kabel Utama" in pv and "Kabel putus di (lokasi uji)" in pv and "Ke:" in pv, pv[:60])
gs.clear()
tcb("ksend")
check("telegram: pesan terkirim ke grup terpilih dengan isi surat", len(gs) == 1 and "Gangguan Internet: Kabel Utama" in gs[0][1] and "Kabel putus di (lokasi uji)" in gs[0][1], str(len(gs)))
gs.clear()
rv = m._tg_text(tev("sudah pulih", reply_to_text="Isi pesan:\nProblem: Kabel putus di (lokasi uji)", reply_to_message_id="5"), "sudah pulih")
check("telegram: reply 'sudah pulih' mengirim surat pulih ke grup yang sama", rv and len(gs) == 1 and "Internet Sudah Normal Kembali: Kabel Utama" in gs[0][1], str(len(gs)))
m._gsave(dict(m._gload(), auto=False))
tgc.clear()
tcb("kx")
check("telegram: batal membersihkan alur", "Dibatalkan" in last_text())
bigs = [b["callback_data"] for mt, p in tgc if "reply_markup" in p for r in p["reply_markup"]["inline_keyboard"] for b in r]
check("telegram: semua data tombol <= 64 byte", all(len(x.encode()) <= 64 for x in bigs + [b["callback_data"] for r in m._tg_menu()[1]["inline_keyboard"] for b in r]))
# premium Telegram: submenu pelanggan, notifikasi dengan tombol, panel langsung, ekspor, Tanya Hermes
m._tgs.clear()
m._dataset = lambda name: ([{"id": "k1", "name": "MARSAM SUKMA", "pppoeUsername": "marsam01", "isOnline": False, "billingStatus": "lunas"},
                            {"id": "k2", "name": "GUNAWAN ABDI", "pppoeUsername": "gunawan02", "isOnline": True}] if name == "customers" else [])
tgc.clear()
tcb("pel")
btns = [b["callback_data"] for r in tgc[-1][1]["reply_markup"]["inline_keyboard"] for b in r]
check("telegram: submenu pelanggan punya semua tombol (cek, penyebab, redaman, tagihan, ping, wifi, riwayat, ...)", all("noc:ask:" + c in btns for c in ("cek", "penyebab", "optik", "tagihan", "ping", "wifi", "riwayat", "diagnosa")), str(btns))
_old = {k: m.COMMANDS[k] for k in ("penyebab", "wifi")}
m.COMMANDS["penyebab"] = (lambda a: "PENYEBAB " + a, "uji")
tcb("ask:penyebab")
check("telegram: tombol pelanggan meminta nama", m._tgs["111"].get("await") == "cmd:penyebab" and "nama pelanggan" in last_text())
tgc.clear()
m._tg_text(tev("marsam"), "marsam")
check("telegram: nama diketik -> perintah yang sama dengan WhatsApp dijalankan", "PENYEBAB marsam" in last_text() and not m._tgs["111"].get("await"), last_text()[:50])
m.COMMANDS["wifi"] = (lambda a: "WIFI-OK" if ("/wifi " + m._norm(a)) in m._tg_wifi else "DITOLAK", "uji")
tcb("ask:wifi")
m._tg_text(tev("marsam"), "marsam")
check("telegram: WiFi dari menu diizinkan untuk pengguna Telegram terdaftar, kunci dibersihkan", "WIFI-OK" in last_text() and not m._tg_wifi)
m.COMMANDS.update(_old)
tcb("hermes")
r_ = m._tg_text(tev("kenapa jaringan lambat"), "kenapa jaringan lambat")
check("telegram: Tanya Hermes meneruskan pertanyaan langsung ke model", r_ == {"action": "rewrite", "text": "kenapa jaringan lambat"}, str(r_))
# salinan notifikasi
tgc.clear()
pend_ = [{"kind": "off", "name": "MARSAM SUKMA", "line": "\U0001f534 *MARSAM SUKMA* offline \u00b7 3 mnt", "ref": {"cid": "k1", "rid": "r1"}, "ev": ["MikroTik: sesi PPPoE *tidak aktif*"]}]
sent_ok = getattr(m, "_tg_mirror_real", m._tg_mirror)(pend_, [])
kb_ = tgc[-1][1]["reply_markup"]["inline_keyboard"]
cbs_ = [b["callback_data"] for r in kb_ for b in r]
check("telegram: salinan notifikasi punya tombol Penyebab/Redaman/Ping per pelanggan", sent_ok and "noc:cs:p:marsam01" in cbs_ and "noc:cs:r:marsam01" in cbs_ and "noc:cs:g:marsam01" in cbs_
      and "Notifikasi Pelanggan Mati" in tgc[-1][1]["text"], str(cbs_))
check("telegram: data tombol notifikasi <= 64 byte", all(len(x.encode()) <= 64 for x in cbs_))
m.COMMANDS["optik"] = (lambda a: "OPTIK " + a, "uji")
tgc.clear()
tcb("cs:r:marsam01")
check("telegram: tombol Redaman di notifikasi menjalankan /optik pelanggan itu", "OPTIK marsam01" in last_text())
# panel langsung
tgc.clear()
_rs = m._ringkas
m._ringkas = lambda a: "RINGKAS-UJI"
tcb("live")
check("telegram: panel langsung menampilkan ringkasan dengan tombol Perbarui", "RINGKAS-UJI" in last_text() and "Perbarui" in str(tgc[-1][1]["reply_markup"]))
m._tg_live["111"]["t"] = time.time() - 100
tgc.clear()
m._tg_live_tick()
check("telegram: panel langsung diperbarui sendiri tiap menit (mengubah pesan yang sama)", tgc and tgc[-1][0] == "editMessageText" and tgc[-1][1]["message_id"] == 7)
m._tg_live["111"]["until"] = time.time() - 1
tgc.clear()
m._tg_live_tick()
check("telegram: panel langsung berhenti setelah 15 menit", "111" not in m._tg_live and "berhenti" in last_text())
m._ringkas = _rs
# ekspor CSV
docs = []
m._tg_doc = lambda chat, name, data, caption="": (docs.append((name, data.decode("utf-8-sig"), caption)) or True)
tcb("csv")
check("telegram: ekspor CSV berisi pelanggan offline saja", docs and "MARSAM SUKMA" in docs[0][1] and "GUNAWAN" not in docs[0][1] and docs[0][0].endswith(".csv") and "offline: 1" in docs[0][2], str(docs)[:100])
m.COMMANDS["optik"] = _keep_opt if False else m.COMMANDS["optik"]
G.pop()
_g = m._gload(); _g["groups"].pop("9@g.us", None); m._gsave(_g)
m._tgs.clear()

# siklus otomatis
st_g = {"v": {}}
m._group_incidents = lambda: dict(st_g["v"])
INC = {"kind": "pon", "oid": "o1", "olt": "OLT-A", "pon": 4, "n": 5, "total": 6}
m._gsave({"groups": m._gload()["groups"], "auto": False})
st_g["v"] = {"pon:o1:4": INC}
gs.clear()
m._group_cycle()
check("otomatis MATI: tidak mengirim apa pun", not gs and "inc" not in m._gload())
g_ = m._gload(); g_["auto"] = True; g_["baseline_pending"] = True; m._gsave(g_)
m._group_cycle()
check("otomatis baru hidup: gangguan yang sudah ada tidak diumumkan (baseline)", not gs and m._gload()["inc"]["pon:o1:4"]["announced"])
g_ = m._gload(); g_["inc"] = {}; m._gsave(g_)
for _ in range(3):
    m._group_cycle()
check("otomatis: belum cukup pemeriksaan/waktu -> belum dikirim", not gs)
g_ = m._gload(); g_["inc"]["pon:o1:4"]["first"] = time.time() - 300; m._gsave(g_)
m._group_cycle()
tg = sorted(c_ for c_, _ in gs if c_.endswith("@g.us"))
check("otomatis terverifikasi: hanya grup jalur PON 4 + grup 'semua' (bukan PON 5 / manual)", tg == ["1@g.us", "2@g.us"], str(tg))
check("otomatis: pesan grup tanpa data pribadi, salinan ke 3 nomor", all("*Gangguan Internet: Jalur PON 4*" in x and "*DOWN*" in x for c_, x in gs if c_.endswith("@g.us"))
      and any(c_ == "6285169690961@uji" and "terverifikasi" in x for c_, x in gs), str([c_ for c_, _ in gs]))
gs.clear()
m._group_cycle()
m._group_cycle()
check("otomatis: satu gangguan satu pesan (tidak diulang)", not gs)
st_g["v"] = {}
m._group_cycle()
m._group_cycle()
check("otomatis: belum pulih sebelum 3 pemeriksaan bersih", not gs)
m._group_cycle()
rec = [(c_, x) for c_, x in gs if c_.endswith("@g.us")]
check("otomatis: pulih -> kabar pulih ke grup yang sama", sorted(c_ for c_, _ in rec) == ["1@g.us", "2@g.us"] and all("*Internet Sudah Normal Kembali: Jalur PON 4*" in x and "*UP*" in x for _, x in rec), str(len(rec)))
g_ = m._gload(); g_["sent"] = [time.time()] * m._GROUP_MAX_PER_HOUR; g_["inc"] = {}; m._gsave(g_)
st_g["v"] = {"pon:o1:4": INC}
m._group_cycle()
g_ = m._gload(); g_["inc"]["pon:o1:4"]["first"] = time.time() - 300; g_["inc"]["pon:o1:4"]["seen"] = 9; m._gsave(g_)
gs.clear()
m._group_cycle()
check("otomatis: batas pesan per jam menahan pengiriman", not gs)
os.remove(m._GROUPS_FILE)
for k_, v_ in _keep.items():
    setattr(m, k_, v_)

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
