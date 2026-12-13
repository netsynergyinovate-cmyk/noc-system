"""Perintah slash NOC untuk Hermes. Read-only, tanpa model (nol token).

Memanggil API NOC SYSTEM dengan API key `read` (NOC_API_KEY di .env Hermes).
Juga dipakai model lewat cli.py agar jawaban percakapan bebas memakai data yang sama.
"""
import asyncio
import json
import logging
import os
import re
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone

_ENV_FILE = "/opt/data/.env"
_cache = {}
# shortcut: satu daftar pilihan global (kedaluwarsa 5 mnt), bukan per pengirim
_pending = {"t": 0.0, "rows": []}


class NocError(RuntimeError):
    """Gagal menghubungi NOC; kind menentukan template balasan (lihat _TPL)."""

    def __init__(self, kind, code=0):
        super().__init__(kind)
        self.kind, self.code = kind, code


_TPL = {
    "down": ("\U0001f50c *Server NOC tidak terjangkau*\nSaya tidak bisa menghubungi aplikasi NOC sekarang.\n\n"
             "\U0001f50e Kemungkinan:\n• Aplikasi atau container NOC sedang mati/restart\n• Jaringan ke server terputus\n\n"
             "\U0001f6e0️ Coba lagi 1–2 menit lagi. Bila terus begini, hubungi admin server."),
    "auth": ("\U0001f511 *Akses ke NOC ditolak* (HTTP %(code)s)\nKunci API tidak valid atau sudah dicabut.\n\n"
             "\U0001f6e0️ Admin: buat kunci baru di menu *API Key*, lalu isi ke NOC_API_KEY di Hermes."),
    "nokey": ("\U0001f511 *Kunci API NOC belum diisi*\nAdmin perlu mengisi NOC_API_KEY di pengaturan Hermes."),
    "server": ("⚠️ *Server NOC bermasalah* (HTTP %(code)s)\nAplikasi menjawab tetapi gagal memproses.\n\n"
               "\U0001f6e0️ Coba lagi sebentar. Bila berulang, periksa log aplikasi NOC."),
    "genieacs": ("\U0001f4e1 *GenieACS tidak terhubung*\nData modem tidak tersedia sekarang.\n\n"
                 "✅ Perintah lain (cek, tagihan, alert, OLT) tetap bisa dipakai."),
}


def _env(name, default=""):
    v = os.environ.get(name)
    if v:
        return v
    try:  # baca .env langsung bila proses belum memuatnya
        for line in open(_ENV_FILE, encoding="utf-8"):
            if line.startswith(name + "="):
                return line.split("=", 1)[1].strip().strip("\"'")
    except OSError:
        pass
    return default


def _get(path, timeout=15):
    base = _env("NOC_API_URL", "http://10.0.6.1:3000").rstrip("/")
    key = _env("NOC_API_KEY")
    if not key:
        raise NocError("nokey")
    req = urllib.request.Request(base + path, headers={"Authorization": "Bearer " + key})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return json.load(r)
    except urllib.error.HTTPError as e:
        if e.code in (401, 403):
            raise NocError("auth", e.code)
        if "genieacs" in e.read().decode("utf-8", "ignore").lower():
            raise NocError("genieacs", e.code)
        raise NocError("server", e.code)
    except (urllib.error.URLError, TimeoutError, OSError):
        raise NocError("down")


def _dataset(name):
    hit = _cache.get(name)
    if hit and time.time() - hit[0] < 20:
        return hit[1]
    rows, offset = [], 0
    for _ in range(30):  # shortcut: maksimal 30.000 baris, naikkan bila perlu
        res = _get("/api/v1/data?dataset=%s&limit=1000&offset=%d" % (name, offset))
        rows += res.get("data", [])
        offset = (res.get("meta") or {}).get("nextOffset")
        if offset is None:
            break
    _cache[name] = (time.time(), rows)
    return rows


def _f(row, *names):
    for n in names:
        if n in row and row[n] is not None:
            return row[n]
    return None


def _ts(iso):
    try:
        return datetime.fromisoformat(str(iso).replace("Z", "+00:00")).timestamp()
    except ValueError:
        return None


def _age(iso):
    if not iso:
        return "belum pernah"
    t = _ts(iso)
    if t is None:
        return str(iso)
    s = max(0, int(time.time() - t))  # selisih jam bisa membuat nilai negatif
    if s < 90:
        return "%d dtk lalu" % s
    if s < 5400:
        return "%d mnt lalu" % (s // 60)
    if s < 172800:
        return "%d jam lalu" % (s // 3600)
    return "%d hari lalu" % (s // 86400)


def _age_s(iso):
    t = _ts(iso) if iso else None
    return None if t is None else max(0, int(time.time() - t))


_STALE_S = 600  # shortcut: >10 menit tanpa data = dianggap putus; naikkan bila polling lebih jarang


def _stale_note(iso, what):
    """Peringatan bila data `what` sudah lama; '' bila segar."""
    s = _age_s(iso)
    if s is None:
        return "\U0001f534 *%s belum pernah terhubung ke NOC*" % what
    if s > _STALE_S:
        return "\U0001f534 *%s tidak ada kabar %s* — kemungkinan putus dari NOC" % (what, _age(iso).replace(" lalu", ""))
    return ""


_TAG_NOC = "\n\n_\U0001f3f7️ NOC_"


def _safe(fn, label=True):
    """Bungkus perintah: error jadi template, dan beri label NOC (jawaban dari aplikasi)."""
    def run(raw_args=""):
        try:
            out = fn((raw_args or "").strip())
        except NocError as e:
            out = _TPL[e.kind] % {"code": e.code}
        except RuntimeError as e:
            out = "⚠️ " + str(e)
        except Exception as e:  # jangan biarkan gateway ikut error
            out = "⚠️ Gagal: %s" % e
        return out + _TAG_NOC if label and out else out
    return run


def _label_model(response_text=None, model=None, **_):
    """Jawaban yang dibuat MODEL diberi label Hermes (hook transform_llm_output)."""
    if not response_text or "\U0001f3f7️ Hermes" in response_text:
        return None
    return "%s\n\n_\U0001f3f7️ Hermes_" % response_text.rstrip()


def _status(c):
    return "\U0001f7e2 ONLINE" if _f(c, "isOnline", "is_online") else "\U0001f534 OFFLINE"


def _pppoe(c):
    return _f(c, "pppoeUsername", "pppoe_username")


_LINE = "━" * 14
_KIND_ICON = {"offline": "\U0001f534", "queue": "\U0001f6a6", "optical": "\U0001f526", "cpu": "\U0001f525",
              "port": "\U0001f50c", "latency": "⏱️", "ram": "\U0001f9e0"}
_SEV_ICON = {"critical": "\U0001f534", "high": "\U0001f7e0", "warning": "\U0001f7e0", "medium": "\U0001f7e1",
             "low": "\U0001f535", "info": "\U0001f535"}
# shortcut: -25 dBm = ambang bawaan NOC (backend/internal/engine/thresholds.go); bila diubah di pengaturan, selaraskan di sini
_OPTICAL_WEAK = -25.0


def _match(q):
    q = q.lower()
    return [c for c in _dataset("customers")
            if q in str(_f(c, "name") or "").lower() or q in str(_pppoe(c) or "").lower()]


_chats = {}  # teks perintah -> chat pengirim, diisi hook sebelum handler berjalan


def _norm(t):
    return " ".join(str(t).lower().split())


_BARE = {"alert": "alert", "alert aktif": "alert", "router": "router", "offline": "offline",
         "lemah": "lemah", "sinyal lemah": "lemah", "olt": "olt", "bermasalah": "bermasalah",
         "notifikasi": "notifikasi", "notifikasi hidup": "notifikasi hidup", "notifikasi mati": "notifikasi mati",
         "notifikasi cek": "notifikasi cek", "notifikasi uji": "notifikasi uji", "notifikasi aktif": "notifikasi hidup",
         "koneksi": "koneksi", "cek koneksi": "koneksi", "status server": "koneksi", "cek server": "koneksi",
         "status sistem": "koneksi", "server mati": "koneksi", "server mati?": "koneksi",
         "tunggakan": "tunggakan", "belum bayar": "tunggakan", "isolir": "isolir", "laporan": "laporan",
         "keuangan": "laporan", "trafik": "trafik", "bandwidth": "trafik",
         "onu bermasalah": "bermasalah", "onu mati": "bermasalah",
         "ringkas": "ringkas", "ringkasan": "ringkas", "menu": "noc", "bantuan": "noc", "noc": "noc"}
_INTENT = {"ip": "ip", "mac": "ip", "cek": "cek", "status": "status", "detail": "detail", "info": "detail",
           "optik": "optik", "redaman": "optik", "alamat": "alamat", "lokasi": "alamat", "perangkat": "perangkat", "ssid": "ssid",
           "cpe": "cpe", "modem": "cpe", "ont": "cpe", "onu": "onu",
           "diagnosa": "diagnosa", "diagnosis": "diagnosa", "analisa": "diagnosa", "lag": "diagnosa",
           "tagihan": "tagihan", "bayar": "tagihan", "invoice": "tagihan", "paket": "paket",
           "trafik": "trafik", "pemakaian": "trafik", "bandwidth": "trafik", "usage": "trafik",
           "riwayat": "riwayat", "gangguan": "riwayat"}
# kata pengisi yang dibuang agar sisa kalimat tinggal nama pelanggan
_PW_WORDS = {"password", "passwordnya", "sandi", "pw", "pass"}
_MT_DEEP = {"log", "konfigurasi", "config", "setting", "ubah", "ganti", "perbaiki", "script", "firewall", "nat", "bgp", "ospf",
            "ssh", "restart", "reboot", "kenapa", "mengapa", "penyebab", "analisa", "analisis", "cara", "bagaimana", "queue", "vlan"}
# Kata pertanyaan -> jawaban khusus (urutan = prioritas). Dipakai bila pesan umum ("cek ...") memuat salah satunya.
_ASPECT = [
    ("tagihan", {"tagihan", "bayar", "lunas", "jatuh", "tempo", "invoice", "nunggak", "tunggakan"}),
    ("optik", {"redaman", "sinyal", "optik", "rx", "dbm"}),
    ("alamat", {"alamat", "lokasi", "odp", "dimana", "rumah"}),
    ("perangkat", {"perangkat", "host", "terhubung", "hp"}),
    ("paket", {"paket", "kecepatan", "speed", "mbps"}),
    ("riwayat", {"riwayat", "history"}),
    ("trafik", {"pemakaian", "kuota", "usage", "bandwidth", "trafik"}),
    ("cpe", {"modem", "cpe", "ont", "uptime", "firmware"}),
    ("ip", {"ip", "mac", "macaddress"}),
    ("status", {"online", "konek", "terkonek", "tersambung", "offline", "mati", "aktif", "hidup", "down"}),
    ("ssid", {"wifi", "ssid"}),
]


def _aspect(words):
    for cmd, ws in _ASPECT:
        if any(w in ws for w in words):
            return cmd
    return None
_LAG_WORDS = {"lag", "ngelag", "nge-lag", "lemot", "lambat", "lelet", "buffering", "patah-patah", "putus-putus", "ngadat",
              "diagnosa", "diagnosis", "analisa"}
_FILLER = set("""cek status detail info riwayat gangguan cpe modem ont onu password passwordnya sandi pw pass
dan yang lihat minta kirim berapa apa ssid lag ngelag nge-lag lemot lambat lelet buffering patah-patah putus-putus
ngadat diagnosa diagnosis analisa kenapa mengapa kok sih banget perangkat terhubung device client hp di tagihan tagihannya bayar pembayaran invoice
paket trafik pemakaian bandwidth usage""".split()) | set("""cek status detail info riwayat gangguan cpe modem ont apakah pelanggan atas nama an a/n sudah udah belum
konek terkonek tersambung online offline aktif ga gak nggak tidak ya dong kah bisa mati down hidup
internet wifi nya si bapak ibu pak bu mas mbak tolong coba""".split())


_STATUS_WORDS = set("""konek terkonek tersambung online offline mati down putus lancar lemot gangguan
isolir internet""".split())
_FILLER |= set().union(*(ws for _, ws in _ASPECT)) | {"lemah", "kuat", "bagus", "jelek", "rumah"}  # bukan bagian dari nama pelanggan


_STATUS_Q = {"down", "mati", "offline", "online", "normal", "aman", "gangguan", "bermasalah", "putus", "lancar", "hidup", "aktif"}


def _bare_name(words):
    """Pesan hanya berisi nama (sebagian) pelanggan, mis. 'hengki': tiap kata adalah kata utuh dari nama 1-9 pelanggan. -> teks pencarian atau None."""
    ws = [w for w in words if w]
    if not ws or len(ws) > 4 or any(len(w) < 3 for w in ws):
        return None
    q = " ".join(ws)
    hits = [c for c in _dataset("customers") if set(ws) <= set(re.split(r"[^a-z0-9]+", str(_f(c, "name") or "").lower()))]
    return q if 1 <= len(hits) <= 9 and _match(q) else None


def _natural_cust(text):
    """Ubah chat bebas jadi perintah NOC bila jelas maksudnya, selain itu None (biar model yang jawab)."""
    t = _norm(text).strip("?!. ")
    if t in _BARE:
        return "/" + _BARE[t]
    words = t.replace("?", " ").replace(",", " ").split()
    if not words:
        return None
    if "ping" in words and len(words) >= 2:  # "ping marsam", "tes ping 8.8.8.8", "cek ping olt"
        tgt = " ".join(w for w in words if w not in ("ping", "tes", "test", "cek", "uji", "konek", "koneksi", "ke", "dong", "pelanggan", "tolong"))
        if tgt:
            return "/ping " + tgt
    if set(words) & _CAUSE_WORDS:  # "kenapa marsam offline", "penyebab gunawan mati" -> penyebab terverifikasi
        qc = " ".join(w for w in words if w not in _FILLER and w not in _STATUS_WORDS and w not in _CAUSE_WORDS
                      and w not in ("mikrotik", "router", "olt", "pon", "ya", "itu", "nya", "sih"))
        if len(qc) >= 3 and _match(qc):
            return "/penyebab " + qc
    # pertanyaan kondisi: "apakah pon 4 down", "pon 4 mati", "cek pon 4", "olt down?", "router aman?" -> data aplikasi, tanpa model
    deep = set(words) & _MT_DEEP
    m_pon = re.search(r"\bpon\s*(\d{1,2})\b", t)
    if m_pon and not deep:
        return "/pon " + m_pon.group(1)
    if len(words) <= 7 and not deep and set(words) & _STATUS_Q:
        if "olt" in words:
            return "/olt"
        if "router" in words and "mikrotik" not in words and "device" not in words:
            return "/router"
    # "cek mikrotik", "cek device", "detail mikrotik core": detail router di aplikasi. "log"/"konfigurasi"/dll tetap ke model.
    if set(words) & {"mikrotik", "device"} and words[0] in ("cek", "status", "detail", "info", "device", "mikrotik") \
            and not set(words) & _MT_DEEP:
        return "/%s %s" % ("device" if "device" in words and "mikrotik" not in words else "mikrotik",
                           " ".join(w for w in words if w not in _FILLER and w not in ("mikrotik", "device", "router")))
    cmd = ("wifi" if any(w in _PW_WORDS for w in words)
           else "diagnosa" if any(w in _LAG_WORDS for w in words)
           else _INTENT.get(words[0]))
    if not cmd:
        # tanpa kata awal "cek": perlu kata status (konek/online/mati...) di mana saja,
        # atau seluruh pesan persis nama/PPPoE seorang pelanggan
        exact = any(t in (str(_f(c, "name") or "").lower(), str(_pppoe(c) or "").lower()) for c in _dataset("customers"))
        if not exact and not any(w in _STATUS_WORDS for w in words) and not _aspect(words):
            bare = _bare_name(words)
            return "/cek " + bare if bare else None
        cmd = "cek"
    q = " ".join(w for w in words if w not in _FILLER and w not in _STATUS_WORDS)
    # hanya bila benar-benar ada pelanggan yang cocok; "cek log mikrotik" tetap ke model
    if len(q) >= 3 and (_match(q) or (cmd == "onu" and _onu_hits(q))):
        if cmd in ("cek", "detail"):
            cmd = _aspect(words) or cmd  # pertanyaan umum -> jawaban khusus sesuai yang ditanya
        return "/%s %s" % (cmd, q)
    return None


# Pertanyaan umum tanpa nama pelanggan -> perintah NOC (urutan = prioritas). Cocok bila frasa ada di kalimat.
_GENERAL = [
    ("bermasalah", ("onu bermasalah", "onu mati", "modem mati", "modem bermasalah", "ont bermasalah", "ont mati", "onu trouble")),
    ("lemah", ("sinyal lemah", "redaman tinggi", "redaman jelek", "redaman buruk", "yang lemah", "optik lemah", "sinyalnya lemah", "sinyal jelek", "sinyal buruk", "redamannya tinggi", "optiknya lemah", "sinyal rendah")),
    ("router", ("router mana", "daftar router", "status router", "router mati", "router down", "semua router", "mikrotik mana", "mikrotik mati", "mikrotik down")),
    ("olt", ("pon mana", "olt mana", "status olt", "daftar olt", "port pon", "semua pon", "olt aman", "olt normal", "olt mati", "olt down")),
    ("offline", ("siapa yang offline", "siapa offline", "daftar offline", "pelanggan offline", "pelanggan mati", "yang offline",
                 "yang mati", "berapa offline", "offline berapa", "yang putus", "pelanggan putus", "pelanggan down", "yang down")),
    ("tunggakan", ("belum bayar", "nunggak", "tunggakan", "menunggak", "jatuh tempo", "telat bayar", "terlambat bayar", "belum lunas")),
    ("isolir", ("isolir", "diisolir", "terisolir")),
    ("laporan", ("pendapatan", "pemasukan", "omzet", "income", "laporan keuangan", "keuangan", "rekap bulan")),
    ("trafik", ("trafik jaringan", "pemakaian jaringan", "bandwidth jaringan", "traffic", "trafik hari ini", "trafik sekarang")),
    ("alert", ("alert", "peringatan", "alarm", "ada alert", "notif aktif")),
    ("ringkas", ("ringkas", "rangkuman", "rekap", "kondisi jaringan", "status jaringan", "jaringan aman", "jaringan normal", "jaringan lancar",
                 "ada gangguan", "ada masalah", "gangguan apa", "lagi gangguan", "lagi ada masalah", "berapa pelanggan", "jumlah pelanggan",
                 "total pelanggan", "pelanggan online", "pelanggan aktif", "kondisi sekarang", "situasi jaringan", "network aman")),
]


def _general(text):
    t = " ".join(re.sub(r"[?!.,]", " ", _norm(text)).split())
    words = t.split()
    if not words or len(words) > 10 or set(words) & _MT_DEEP:
        return None
    for cmd, phrases in _GENERAL:
        if any(ph in t for ph in phrases):
            return "/" + cmd
    return None


def _natural(text):
    """Chat bebas -> perintah NOC: pertanyaan tentang pelanggan dulu, lalu pertanyaan umum jaringan. None = bukan urusan NOC."""
    return _natural_cust(text) or _general(text)


# Pesan yang BUKAN perintah NOC dikirim ke model hanya bila rumit/mendalam; selain itu dijawab /bantu (tanpa token).
# shortcut: heuristik kata kunci + panjang; tambah kata di _DEEP bila ada pertanyaan rumit yang terlewat.
_DEEP = set("""mikrotik routeros winbox router konfigurasi config setting ubah ganti perbaiki perbaikan fix script firewall nat
queue bgp ospf vlan ssh restart reboot analisa analisis selidiki jelaskan penyebab tutorial cara bagaimana mengapa kenapa
log olt hsgq radius pppoe""".split())


def _deep(text):
    words = [w.strip("?,.!:;") for w in text.lower().split()]
    return len(words) >= 9 or len(text) >= 70 or any(w in _DEEP for w in words)


_HARI = ["Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu", "Minggu"]
_names = {}  # "/obrolan sapa" -> nama pengirim, diisi hook agar sapaan memakai nama
_CONTOH = "_cek (nama pelanggan)_ · _tagihan (nama pelanggan)_ · _alert_ · _olt_ · _trafik_"


def _wib():
    return datetime.now(timezone.utc).astimezone(timezone(timedelta(hours=7)))


def _smalltalk(t, words):
    """Obrolan singkat -> kunci template, atau None. t sudah huruf kecil tanpa tanda baca di ujung."""
    w = set(words)
    if len(words) <= 6:
        if t.startswith(("assalam", "asalam", "ass ")) or t in ("assalamualaikum", "salam"):
            return "salam"
        if w & {"terima", "makasih", "thanks", "thx", "trims", "tengkyu", "thank"}:
            return "terimakasih"
        if w & {"maaf", "sorry", "sori"}:
            return "maaf"
        if t in ("apa kabar", "gimana kabar", "kabar", "apa kabar bot", "kabarnya"):
            return "kabar"
        if "siapa" in w and w & {"kamu", "anda", "ini", "bot"} or t in ("kamu bot ya", "ini bot ya", "ini bot apa"):
            return "identitas"
        if t in ("bisa apa", "kamu bisa apa", "fitur apa saja", "fitur", "help", "tolong", "bantu", "bantu saya"):
            return "menu"
        if t in ("ok", "oke", "okey", "okay", "siap", "sip", "sipp", "baik", "ya", "yaa", "y", "noted", "mantap", "oke siap", "ok siap", "ok sip"):
            return "oke"
        if t in ("bye", "dadah", "sampai jumpa", "cukup", "sudah cukup", "pamit", "selesai", "udah"):
            return "pamit"
        if t in ("tes", "test", "ping", "p", "tes hermes", "test hermes", "hermes", "tes bot", "test bot", "cek bot", "bot", "tes tes", "test 123"):
            return "tes"
        if t in ("jam berapa", "sekarang jam berapa", "tanggal berapa", "hari apa", "hari ini hari apa", "tanggal hari ini", "tanggal", "jam"):
            return "waktu"
    if words and words[0] in ("halo", "hallo", "hai", "hay", "hi", "hello", "hey", "permisi", "pagi", "siang", "sore", "malam", "selamat", "hm", "woi", "oi") and len(words) <= 4:
        return "sapa"
    return None


def _obrolan(arg):
    k = (arg or "").strip()
    now = _wib()
    h = now.hour
    waktu = "pagi" if 4 <= h < 11 else "siang" if h < 15 else "sore" if h < 18 else "malam"
    name = (_names.get("/obrolan sapa") or "").split()
    nm = (", *%s*" % name[0].title()) if name else ""
    bantu = "\n\n\U0001f4a1 Mau cek apa? Contoh: " + _CONTOH + "\nKetik *menu* untuk semua perintah."
    if k == "sapa":
        return ("Halo%s! \U0001f44b Selamat %s." if now.second % 2 else "Hai%s! \U0001f60a Selamat %s.") % (nm, waktu) + bantu
    if k == "salam":
        return "Waalaikumsalam warahmatullahi wabarakatuh \U0001f64f" + bantu
    if k == "terimakasih":
        return "Sama-sama%s \U0001f64f Kabari saja kalau butuh data lain." % nm
    if k == "maaf":
        return "Tidak apa-apa \U0001f60a Silakan lanjut, ada yang mau dicek?"
    if k == "kabar":
        return "Baik, siap membantu! \U0001f60a" + bantu
    if k == "identitas":
        return ("\U0001f916 Saya asisten *NOC SYSTEM* di WhatsApp.\n"
                "Saya bisa cek pelanggan, tagihan, modem, OLT/ONU, alert, dan trafik langsung dari aplikasi, "
                "langsung dari aplikasi, jadi cepat." + bantu)
    if k == "oke":
        return "\U0001f44d Siap."
    if k == "batal":
        return "\U0001f44c Baik, tidak jadi. Ketik *menu* kalau butuh yang lain."
    if k == "pamit":
        return "Sampai jumpa \U0001f44b Hubungi saya lagi kapan saja."
    if k == "tes":
        return "✅ *Hermes aktif*\n\U0001f550 %s, %d %s %d · %02d:%02d WIB" % (
            _HARI[now.weekday()], now.day, _BULAN[now.month], now.year, now.hour, now.minute)
    if k == "waktu":
        return "\U0001f550 %s, %d %s %d · *%02d:%02d WIB*" % (
            _HARI[now.weekday()], now.day, _BULAN[now.month], now.year, now.hour, now.minute)
    if k == "menu":
        return _help("")
    return _bantu("")


_ask = {}  # chat -> (pertanyaan asli, waktu): menunggu jawaban ya/tidak untuk tanya Hermes
_YES = {"ya", "y", "iya", "yes", "ok", "oke", "boleh", "lanjut", "silakan", "ya tanya hermes", "ya, tanya hermes", "tanya hermes", "hermes"}
_NO = {"tidak", "gak", "ga", "nggak", "enggak", "no", "n", "jangan", "batal", "skip", "tidak usah", "gak usah", "nggak usah"}


def _template(text, confirm=True):
    """Pesan non-data: template obrolan; perintah pendek dengan nama kosong/cocok; selain itu NOC tidak punya jawaban
    -> /konfirmasi (tanya dulu mau ke Hermes) atau /bantu (di pesan banyak baris). None = rumit, langsung model."""
    if _deep(text):
        return None
    t = _norm(text).strip("?!. ")
    words = t.replace("?", " ").replace(",", " ").split()
    k = _smalltalk(t, words)
    if k:
        return "/obrolan " + k
    if words and words[0] in _INTENT and len(words) <= 5:
        q = " ".join(w for w in words if w not in _FILLER)
        if not q or _match(q):
            return "/%s %s" % (_INTENT[words[0]], q)
    return "/konfirmasi" if confirm else "/bantu"


def _konfirmasi(_):
    """NOC tidak punya jawaban: minta konfirmasi sebelum memakai model (Hermes)."""
    chat = _chats.get("/konfirmasi")
    q = (_ask.get(chat) or ("",))[0]
    if chat:
        _send_poll(chat, "Tanya Hermes (model, memakai token)?", ["Ya, tanya Hermes", "Tidak"])
    return ("\U0001f914 Saya tidak menemukan jawabannya di NOC.\n\n"
            "Mau ditanyakan ke *Hermes* (model, memakai token)?\n\U0001f4ac _“%s”_\n\n"
            "Ketuk poll, atau balas *ya* / *tidak*." % q[:150])


def _bantu(_):
    return ("\U0001f914 Saya belum mengerti pesan itu.\n"
            "Ketik *menu* untuk daftar perintah, atau tulis _cek (nama pelanggan)_.\n"
            "Untuk pertanyaan yang rumit (analisa, konfigurasi MikroTik, penyebab gangguan), "
            "tulis lebih lengkap atau awali dengan *tanya*, mis. _tanya kenapa (nama pelanggan) sering putus_, agar dijawab model.")


def _line_cmd(line):
    """Satu baris -> perintah slash NOC, atau None bila rumit (biar model)."""
    t = line.strip()
    if t.startswith("/"):
        return t
    return _natural(t) or _template(t, False)


def _multi(arg):
    out = []
    for ln in arg.splitlines():
        t = ln.strip()
        if not t:
            continue
        name, _, a = t.lstrip("/").partition(" ")
        ent = COMMANDS.get(name.lower())
        out.append(_safe(ent[0], False)(a) if ent and name.lower() not in ("multi", "pilih") else "❓ Tidak dikenali: %s" % t)
    return ("\n\n" + _LINE + "\n\n").join(out)


def _on_dispatch(event=None, **_):
    try:
        text = str(event.text or "")
        tg = _tg_text(event, text)
        if tg:
            return tg
        new = None
        head = text.strip().split(None, 1)
        key0 = head[0].lower().lstrip("/@").strip(",:;!.") if head else ""
        if len(head) == 2 and key0 in ("tanya", "tanyakan", "hermes", "ai"):
            return {"action": "rewrite", "text": head[1].strip()}  # eskalasi: pertanyaan ini sengaja dijawab MODEL
        if len(head) == 1 and key0 in ("hermes", "tanya", "ai") and getattr(event, "reply_to_text", None):
            return {"action": "rewrite", "text": "Analisa pesan yang saya balas ini: jelaskan penyebabnya dan langkah selanjutnya."}
        chat = getattr(event.source, "chat_id", None)
        pend = _ask.get(chat)
        if pend and time.time() - pend[1] < 300:  # ada konfirmasi "tanya Hermes?" yang menunggu jawaban ya/tidak
            ans = _norm(text).strip("?!. ")
            if ans in _YES:
                _ask.pop(chat, None)
                return {"action": "rewrite", "text": pend[0]}  # ya: pertanyaan asli diteruskan ke MODEL
            if ans in _NO:
                _ask.pop(chat, None)
                return {"action": "rewrite", "text": "/obrolan batal"}
        w1 = head[0].lower() if head else ""
        rq = str(getattr(event, "reply_to_text", None) or "").strip()
        has_reply = bool(rq or getattr(event, "reply_to_message_id", None))
        it = _reply_intent(text) if has_reply else None
        if it:  # reply singkat "sudah pulih" / "update ..." = surat susulan ke grup yang sama
            new = text = "/kirim"
            if len(_quoted) > 50:
                _quoted.clear()
            _quoted[_norm(text)] = {"q": rq, "own": bool(getattr(event, "reply_to_is_own_message", False)), "t": time.time(), "intent": it[0], "extra": it[1]}
        elif w1 in ("kirim", "umumkan", "/kirim") and has_reply:
            # reply + "kirim [tujuan] [template]": yang dikirim adalah isi pesan yang di-reply
            new = text = ("/kirim " + _strip_filler(head[1])).strip() if len(head) == 2 else "/kirim"
            if len(_quoted) > 50:
                _quoted.clear()
            _quoted[_norm(text)] = {"q": rq, "own": bool(getattr(event, "reply_to_is_own_message", False)), "t": time.time(), "intent": None, "extra": ""}
        elif w1 in ("kirim", "umumkan") and len(head) == 2 and not has_reply:  # "kirim notifikasi ke grup ..." = /kirim (perintah ini memeriksa pengirim)
            new = text = "/kirim " + _strip_filler(head[1])
        elif has_reply and rq and not text.startswith("/"):
            rc = _reply_cmd(text, rq)  # mis. reply "redaman" ke pesan notifikasi pelanggan = /optik (pelanggan itu)
            if rc:
                new = text = rc
        orig = text
        lines = [l for l in text.splitlines() if l.strip()]
        if 2 <= len(lines) <= 8 and not text.lstrip().startswith(("/multi", "/kirim", "/grup")):
            cmds = [_line_cmd(l) for l in lines]  # beberapa perintah dalam satu pesan: jawab semuanya, tanpa model
            if all(cmds):
                new = "/multi\n" + "\n".join(cmds)
                for c in cmds:  # pengaman /wifi butuh pengirim per baris
                    if _norm(c).startswith("/wifi "):
                        _senders[_norm(c)] = event.source.user_id
                text = new
        elif not text.startswith("/") and text.strip():
            new = _natural(text) or _template(text)
            text = new or text
            if new == "/obrolan sapa":
                _names[new] = getattr(event.source, "user_name", None)
            if new == "/konfirmasi":  # NOC tidak punya jawaban: simpan pertanyaan, tanya dulu mau ke Hermes atau tidak
                if len(_ask) > 100:
                    _ask.clear()
                _ask[chat] = (orig.strip(), time.time())
                _chats["/konfirmasi"] = chat
        t = _norm(text)
        if t.startswith(("/cek ", "/notifikasi")):
            if len(_chats) > 200:
                _chats.clear()
            _chats[t] = event.source.chat_id
        if t.startswith(("/wifi ", "/kirim", "/grup")):
            if len(_senders) > 200:
                _senders.clear()
            _senders[t] = event.source.user_id
        if new:
            return {"action": "rewrite", "text": new}
    except Exception:
        pass  # hook tidak boleh mengganggu pesan masuk; gagal = diteruskan ke model apa adanya
    return None


def _send_poll(chat, question, options):
    """Poll WhatsApp lewat bridge Hermes. True bila terkirim."""
    body = json.dumps({"chatId": chat, "question": question, "options": options, "selectableCount": 1}).encode()
    req = urllib.request.Request(
        "http://127.0.0.1:%s/send-poll" % _env("WHATSAPP_BRIDGE_PORT", "3000"),
        data=body, headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            return r.status == 200
    except (urllib.error.URLError, TimeoutError, OSError):
        return False


def _one(q, chat=None):
    """Kembalikan (pelanggan, None) bila tepat satu, atau (None, pesan)."""
    if not q:
        return None, "Tulis nama atau PPPoE pelanggan."
    exact = [c for c in _dataset("customers") if str(_pppoe(c) or "").lower() == q.lower()]
    hits = exact or _match(q)
    if not hits:
        return None, "Tidak ada pelanggan yang cocok dengan “%s”." % q
    if len(hits) == 1:
        return hits[0], None
    if len(hits) > 9:
        return None, "%d pelanggan cocok dengan “%s”. Tulis nama lebih lengkap." % (len(hits), q)
    _pending.update(t=time.time(), rows=hits)
    if chat:
        opts = [("/pilih %d %s" % (n, _f(c, "name")))[:100] for n, c in enumerate(hits, 1)]
        if _send_poll(chat, "Ada %d pelanggan cocok. Ketuk yang dimaksud:" % len(hits), opts):
            return None, "\U0001f4cb Pilih pelanggan dari poll di atas (berlaku 5 menit)."
    out = ["\U0001f4cb *%d pelanggan cocok*" % len(hits), _LINE]
    for n, c in enumerate(hits, 1):
        out.append("%d. %s %s (%s)" % (n, _status(c)[:2], _f(c, "name"), _pppoe(c)))
    out.append("\n\U0001f4a1 Balas */pilih <nomor>*")
    return None, "\n".join(out)


def _brief(c):
    on = _f(c, "isOnline", "is_online")
    bill = _f(c, "billingStatus", "billing_status")
    isolir_r = _f(c, "isolirRouter", "isolir_router")
    return "\n".join([
        "%s *%s*" % ("\U0001f7e2" if on else "\U0001f534", _f(c, "name")),
        _LINE,
        "\U0001f4f6 Status: *%s*" % ("ONLINE" if on else "OFFLINE"),
        "\U0001f194 PPPoE: %s" % _pppoe(c),
        "\U0001f4b3 Billing: %s %s%s" % (bill, "⛔" if bill == "isolir" else "✅", " (isolir di router)" if isolir_r else ""),
        "\U0001f550 Diperbarui: %s" % _age(_f(c, "lastUpdatedAt", "last_updated_at")),
    ] + (["⚠️ _Data sudah lama; status bisa tidak akurat (kolektor mungkin terputus)_"]
         if (_age_s(_f(c, "lastUpdatedAt", "last_updated_at")) or 0) > 900 else []))


def _alerts_of(c, days=None):
    cid = _f(c, "id")
    rows = [a for a in _dataset("alerts") if _f(a, "customerId", "customer_id") == cid]
    if days:
        lim = time.time() - days * 86400
        rows = [a for a in rows if (_ts(_f(a, "startedAt", "started_at")) or 0) >= lim]
    rows.sort(key=lambda a: str(_f(a, "startedAt", "started_at") or ""), reverse=True)
    return rows


def _incident_lines(rows, n):
    out = []
    for a in rows[:n]:
        end = "*masih aktif*" if _f(a, "status") == "active" else "selesai " + _age(_f(a, "endedAt", "ended_at"))
        out.append("%s %s\n    _%s → %s_" % (
            _KIND_ICON.get(str(_f(a, "type")), "⚠️"), _f(a, "title", "message") or _f(a, "type"),
            _age(_f(a, "startedAt", "started_at")), end))
    return out


# ---- perintah (masing-masing menerima teks argumen, mengembalikan teks) ----

def _help(_):
    return (
        "\U0001f4d6 *Menu NOC*\n" + _LINE + "\n"
        "\U0001f4ca */ringkas* — ringkasan jaringan\n"
        "\U0001f6a8 */alert* — alert aktif\n"
        "\U0001f4e1 */router* — status router\n"
        "\U0001f534 */offline* — pelanggan offline\n"
        "\U0001f526 */lemah* — pelanggan sinyal lemah\n"
        "\U0001f50d */cek (nama pelanggan)* — profil ringkas; tanya spesifik:\n"
        "     _status_ · _optik_ · _alamat_ · _paket_ · _perangkat_ · _wifi_ + (nama pelanggan), mis. _redaman (nama pelanggan)_\n"
        "\U0001f4e1 */cpe (nama pelanggan)* — modem (GenieACS): optik, WiFi, perangkat\n"
        "\U0001f511 */wifi (nama pelanggan)* — nama & sandi WiFi\n"
        "\U0001f3e2 */olt* — status OLT dan port PON\n"
        "\U0001f4df */onu (nama pelanggan)* — info ONU + diagnosis\n"
        "⚠️ */bermasalah* — ONU bermasalah\n"
        "\U0001fa7a */diagnosa (nama pelanggan)* — kenapa lag/putus (atau */lag*)\n"
        "\U0001f4b3 */tagihan (nama pelanggan)* — paket, tagihan, pembayaran\n"
        "\U0001f4b8 */tunggakan* — yang lewat jatuh tempo\n"
        "⛔ */isolir* — pelanggan diisolir\n"
        "\U0001f4c8 */laporan* — keuangan bulan ini\n"
        "\U0001f4f6 */trafik* [nama] — trafik jaringan atau pelanggan\n"
        "✅ */pilih <no>* — pilih dari daftar hasil cek\n"
        "\U0001f4dc */riwayat (nama pelanggan)* — gangguan 7 hari\n\n"
        "\U0001f50c */koneksi* — status koneksi NOC, GenieACS, OLT, router\n"
        "\U0001f3d3 */ping <nama|IP|internet|olt>* — tes ping dari router\n"
        "\U0001f514 */notifikasi* — notifikasi otomatis offline/LOS (hidup · mati · cek · uji)\n"
        "\U0001f50d */penyebab (nama pelanggan)* — penyebab offline, diverifikasi langsung ke MikroTik, OLT, GenieACS\n"
        "\U0001f465 */grup* — atur grup/komunitas · */kirim <semua|nama|pon N> [gangguan|pulih|pemeliharaan|info] <isi>* — kirim notifikasi ke grup\n"
        "\U0001f5a5\ufe0f */device* — daftar perangkat · */mikrotik* — detail router (atau _cek mikrotik_)\n"
        "\U0001f916 *tanya <pertanyaan>* — dijawab model, untuk yang rumit/mendalam\n\n"
        "\U0001f4ac Tanpa */* juga bisa, mis. _“(nama pelanggan) sudah online belum?”_.\n"
        "Pertanyaan rumit dijawab model (memakai token).\n\n"
        "\U0001f3f7️ *Label:* _NOC_ = data aplikasi · _Hermes_ = dijawab model"
    )


def _weak(cs):
    """Pelanggan dengan redaman di bawah ambang (kartu Sinyal Lemah di aplikasi)."""
    rows = [c for c in cs if _f(c, "opticalPower", "optical_power") is not None
            and float(_f(c, "opticalPower", "optical_power")) < _OPTICAL_WEAK]
    rows.sort(key=lambda c: float(_f(c, "opticalPower", "optical_power")))
    return rows


def _active_alerts():
    # halaman Alert di aplikasi tidak menampilkan jenis "optical" (alerts.service.ts); itu masuk Sinyal Lemah
    return [a for a in _dataset("alerts") if _f(a, "status") == "active" and _f(a, "type") != "optical"]


def _ringkas(_):
    cs = _dataset("customers")
    on = sum(1 for c in cs if _f(c, "isOnline", "is_online"))
    return "\n".join([
        "\U0001f4ca *Ringkasan NOC*", _LINE,
        "\U0001f465 Pelanggan: \U0001f7e2 *%d* online · \U0001f534 *%d* offline _(total %d)_" % (on, len(cs) - on, len(cs)),
        "\U0001f4e1 Router: *%d*" % len(_dataset("routers")),
        "\U0001f6a8 Alert aktif: *%d*" % len(_active_alerts()),
        "\U0001f526 Sinyal lemah: *%d* pelanggan" % len(_weak(cs)),
    ])


def _alert(_):
    rows = _active_alerts()
    if not rows:
        return "✅ *Tidak ada alert aktif*"
    names = {_f(c, "id"): _f(c, "name") for c in _dataset("customers")}
    sev = {}
    for a in rows:
        k = str(_f(a, "severity") or "?")
        sev[k] = sev.get(k, 0) + 1
    rows.sort(key=lambda a: str(_f(a, "startedAt", "started_at") or ""), reverse=True)
    out = ["\U0001f6a8 *Alert aktif: %d*" % len(rows),
           " · ".join("%s %s %d" % (_SEV_ICON.get(k, "⚪"), k, v) for k, v in sev.items()), _LINE]
    for a in rows[:10]:
        who = names.get(_f(a, "customerId", "customer_id")) or _f(a, "locationName", "location_name")
        place = _f(a, "locationOdp", "location_odp")
        out.append("%s %s%s\n    _%s%s_" % (
            _KIND_ICON.get(str(_f(a, "type")), _SEV_ICON.get(str(_f(a, "severity")), "⚠️")),
            _f(a, "title", "message") or _f(a, "type"), " · *%s*" % who if who else "",
            _age(_f(a, "startedAt", "started_at")), " · ODP %s" % place if place else ""))
    if len(rows) > 10:
        out.append("\n… dan %d lainnya." % (len(rows) - 10))
    return "\n".join(out)


def _cpes():
    """Semua modem dari GenieACS lewat /api/cpe (tanpa sandi; /secrets sengaja TIDAK dipakai)."""
    hit = _cache.get("_cpe")
    if hit and time.time() - hit[0] < 20:
        return hit[1]
    rows = []
    for page in range(1, 11):  # shortcut: maksimal 10 halaman
        r = _get("/api/cpe?limit=100&page=%d" % page)
        part = r.get("data") or []
        rows += part
        if not part or len(rows) >= (r.get("total") or 0):
            break
    _cache["_cpe"] = (time.time(), rows)
    return rows


def _cpe_of(c):
    pp = str(_pppoe(c) or "").lower()
    ds = [d for d in _cpes() if _f(d, "customerId") == _f(c, "id") or str(_f(d, "pppoeUsername") or "").lower() == pp]
    return ds[0] if ds else None


_senders = {}  # teks perintah /wifi -> pengirim, diisi hook (untuk pembatasan NOC_WIFI_USERS)


_LID_DIR = "/opt/data/whatsapp/session"


def _phone(uid):
    """ID pengirim WhatsApp -> nomor telepon. Pesan asli memakai ID '...@lid'; pemetaannya ada di folder sesi bridge."""
    uid = str(uid or "")
    if uid.endswith("@lid"):
        try:
            return "".join(ch for ch in json.load(open("%s/lid-mapping-%s_reverse.json" % (_LID_DIR, uid.split("@")[0]))) if ch.isdigit())
        except (OSError, ValueError, TypeError):
            return ""  # tidak bisa dipetakan = ditolak
    return "".join(ch for ch in uid.split("@")[0] if ch.isdigit())


def _wifi(arg):
    """Nama dan SANDI WiFi. Memuat rahasia asli: dibatasi NOC_WIFI_USERS (bila diisi), tiap pembukaan dicatat audit aplikasi."""
    allowed = [x.strip() for x in _env("NOC_WIFI_USERS").split(",") if x.strip()]
    if allowed and ("/wifi " + _norm(arg)) not in _tg_wifi:
        who = _phone(_senders.get("/wifi " + _norm(arg)))
        if not any(who.endswith(a) or a.endswith(who) for a in allowed if who):
            return "\U0001f512 Nomor Anda tidak diizinkan melihat sandi WiFi."
    c, msg = _one(arg)
    if not c:
        return msg
    d = _cpe_of(c)
    if not d:
        return "\U0001f4e1 *%s*: modem belum terdeteksi di GenieACS." % _f(c, "name")
    r = _get("/api/cpe/%s/secrets?scope=wifi" % urllib.parse.quote(_f(d, "deviceId"), safe=""))
    nets = (r.get("data", r) or {}).get("wifi") or []
    if not nets:
        return "\U0001f4f6 *%s*: tidak ada data WiFi dari modem." % _f(c, "name")
    out = ["\U0001f4f6 *WiFi %s*" % _f(c, "name"), _LINE]
    for n in nets:
        out += ["\U0001f4e1 *%s* _(WiFi #%s)_" % (n.get("ssid") or "-", n.get("index", "-")),
                "\U0001f511 ```%s```" % (n.get("passphrase") or "(tanpa sandi)")]
    out.append("\n\U0001f510 _Rahasia pelanggan. Hapus pesan ini setelah dipakai._")
    return "\n".join(out)


def _cpe(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    d = _cpe_of(c)
    if not d:
        return "\U0001f4e1 *%s*: modem belum terdeteksi di GenieACS." % _f(c, "name")
    on = _f(d, "isOnline")
    opt = _f(d, "optical") or {}
    hl = _f(d, "health") or {}
    wf = _f(d, "wifi") or {}
    out = ["%s *Modem %s*" % ("\U0001f7e2" if on else "\U0001f534", _f(c, "name")), _LINE,
           "\U0001f4df %s %s · fw %s" % (_f(d, "manufacturer") or "", _f(d, "model") or "", _f(d, "softwareVersion") or "-"),
           "\U0001f522 SN: %s" % (_f(d, "serialNumber") or "-"),
           "⏱️ Uptime: %s" % (_f(d, "uptimeText") or "-"),
           "\U0001f310 WAN %s · LAN %s" % (_f(d, "wanIp") or "-", _f(d, "lanIp") or "-")]
    rx = opt.get("rxDbm")
    if rx is not None:
        tx, tc = opt.get("txDbm"), opt.get("temperatureC")
        out.append("\U0001f526 Optik: Rx *%.1f dBm* %s%s%s" % (
            rx, "\U0001f534" if rx < _OPTICAL_WEAK else "\U0001f7e2",
            " · Tx %.1f" % tx if tx is not None else "", " · %.0f°C" % tc if tc is not None else ""))
    if hl.get("cpuPercent") is not None and hl.get("memoryTotalKb"):
        used = 100 - 100 * (hl.get("memoryFreeKb") or 0) / hl["memoryTotalKb"]
        out.append("\U0001f5a5️ CPU %s%% · RAM %.0f%% terpakai" % (hl["cpuPercent"], used))
    if wf.get("ssid"):
        out.append("\U0001f4f6 WiFi *%s* (%s, %s) · %s perangkat" % (
            wf["ssid"], wf.get("radioFrequency") or "-", wf.get("security") or "-", wf.get("clientCount", "-")))
    out.append("\U0001f550 Inform terakhir: %s" % _age(datetime.fromtimestamp(_f(d, "lastInformAt"), timezone.utc).isoformat()
                                                    if _f(d, "lastInformAt") else None))
    hosts = [h for h in (_f(d, "hosts") or []) if h.get("active")]
    if hosts:
        out += ["", "\U0001f4f1 *Perangkat terhubung (%d)*" % len(hosts)]
        for h in hosts[:6]:
            out.append("▪️ %s · %s · %s" % (h.get("hostname") or "-", h.get("ip") or "-", h.get("interfaceType") or "-"))
        if len(hosts) > 6:
            out.append("… dan %d lainnya." % (len(hosts) - 6))
    return "\n".join(out)


def _onus():
    """Semua ONU dari OLT, sudah lengkap dengan diagnosis masalah dari aplikasi (/api/onus)."""
    hit = _cache.get("_onu")
    if hit and time.time() - hit[0] < 20:
        return hit[1]
    r = _get("/api/onus?limit=500")
    rows = (r.get("data") or {}).get("items") or []
    _cache["_onu"] = (time.time(), rows)
    return rows


def _onu_icon(o):
    return "\U0001f7e2" if _f(o, "status") == "online" else "\U0001f534"


def _olt(_):
    olts = _get("/api/olts").get("data") or []
    if not olts:
        return "Belum ada OLT."
    onus = _onus()
    ports = _dataset("olt-pon-ports")
    out = []
    for o in olts:
        ok = _f(o, "status") == "aktif"
        out += ["%s *%s*" % ("\U0001f7e2" if ok else "\U0001f534", _f(o, "name")), _LINE,
                "\U0001f310 %s · %s · %s" % (_f(o, "host"), _f(o, "brand"), _f(o, "status")),
                "\U0001f4ca ONU: \U0001f7e2 *%s* online / %s total" % (_f(o, "onuOnline"), _f(o, "onuTotal")),
                "\U0001f550 Terlihat: %s" % _age(_f(o, "lastSeenAt", "last_seen_at"))]
        note = _stale_note(_f(o, "lastSeenAt", "last_seen_at"), "OLT")
        if note:
            out += [note, "\U0001f6e0️ Periksa listrik/jaringan OLT dan koneksi telnet dari server NOC. Data di bawah mungkin lama."]
        out += ["", "\U0001f50c *Port PON*"]
        for p in sorted((p for p in ports if _f(p, "oltId") == _f(o, "id")), key=lambda p: _f(p, "ponIndex") or 0):
            idx = _f(p, "ponIndex")
            mine = [x for x in onus if _f(x, "oltId") == _f(o, "id") and _f(x, "ponIndex") == idx]
            on = sum(1 for x in mine if _f(x, "status") == "online")
            rx = _f(p, "rxPower")
            out.append("PON %s: %d/%d online%s" % (idx, on, len(mine), " · Rx %s dBm" % rx if rx is not None else ""))
        out.append("")
    return "\n".join(out).rstrip()


def _pon(arg):
    """Kondisi satu port PON: berapa ONU online/offline, siapa yang offline, redaman port. Data aplikasi, tanpa model."""
    m = re.search(r"\d+", arg or "")
    if not m:
        return "Pakai: /pon (nomor), contoh: _pon 4_"
    idx = int(m.group())
    olts = _get("/api/olts").get("data") or []
    onus = _onus()
    ports = _dataset("olt-pon-ports")
    out, found = [], False
    for o in olts:
        mine = [x for x in onus if _f(x, "oltId") == _f(o, "id") and _f(x, "ponIndex") == idx]
        port = next((p for p in ports if _f(p, "oltId") == _f(o, "id") and _f(p, "ponIndex") == idx), None)
        if not mine and not port:
            continue
        found = True
        on = [x for x in mine if _f(x, "status") == "online"]
        off = [x for x in mine if _f(x, "status") != "online"]
        n = len(mine)
        if n and not on:
            head = "🔴 *PON %d DOWN*: semua %d ONU offline" % (idx, n)
        elif n and len(off) * 2 >= n and len(off) >= 3:
            head = "⚠️ *PON %d bermasalah*: %d dari %d ONU offline" % (idx, len(off), n)
        elif off:
            head = "🟢 *PON %d normal*, %d dari %d ONU offline (kasus individu)" % (idx, len(off), n)
        elif n:
            head = "🟢 *PON %d normal*: semua %d ONU online" % (idx, n)
        else:
            head = "ℹ️ PON %d belum punya ONU terdaftar" % idx
        out += [head, _LINE, "🏢 %s" % _f(o, "name")]
        rx = _f(port, "rxPower") if port else None
        if rx is not None:
            out.append("📡 Rx port %s dBm" % rx)
        if off:
            out.append("")
            for x in off[:8]:
                t = _f(x, "trouble") or {}
                out.append("🔴 %s%s" % (_f(x, "customerName") or _f(x, "description") or _f(x, "serialNumber"),
                                                 " · %s" % t.get("badgeLabel") if t.get("badgeLabel") else ""))
            if len(off) > 8:
                out.append("… dan %d lainnya." % (len(off) - 8))
        out.append("🕐 Data: %s" % _age(_f(onus[0], "capturedAt") if onus else None))
        note = _stale_note(_f(o, "lastSeenAt", "last_seen_at"), "OLT")
        if note:
            out.append(note)
        out.append("")
    if not found:
        return "PON %d tidak ditemukan di OLT mana pun." % idx
    return "\n".join(out).rstrip()


def _onu_card(o):
    t = _f(o, "trouble") or {}
    out = ["%s *ONU %s*" % (_onu_icon(o), _f(o, "description") or _f(o, "serialNumber")), _LINE,
           "\U0001f3e2 %s · PON %s · ONU %s" % (_f(o, "oltName"), _f(o, "ponIndex"), _f(o, "onuIndex")),
           "\U0001f4df Model: %s" % (_f(o, "model") or "-"), "\U0001f522 SN: %s" % (_f(o, "serialNumber") or "-")]
    rx, tx, at = _f(o, "rxPower"), _f(o, "txPower"), _f(o, "attenuation")
    if rx is not None:
        out.append("\U0001f4e1 Rx *%s dBm* · Tx %s dBm · redaman %s dB" % (rx, tx, at))
    if t:
        out += ["", "%s *%s*" % ("⚠️" if t.get("isTroubled") else "✅", t.get("badgeLabel")),
                t.get("troubleDescription") or ""]
        if t.get("isTroubled") and t.get("recommendation"):
            out.append("\U0001f4a1 %s" % t["recommendation"])
    if _f(o, "customerName"):
        out += ["", "\U0001f464 Pelanggan: %s (%s)" % (_f(o, "customerName"), _f(o, "pppoeUsername"))]
    out.append("\U0001f550 Data: %s" % _age(_f(o, "capturedAt")))
    return "\n".join(out)


def _onu_hits(q):
    q = q.lower()
    return [o for o in _onus() if any(q in str(_f(o, k) or "").lower()
                                      for k in ("customerName", "pppoeUsername", "description", "serialNumber"))]


def _onu(arg):
    if not arg:
        return "Pakai: /onu (nama pelanggan)"
    hits = _onu_hits(arg)
    if not hits:
        return "Tidak ada ONU yang cocok dengan “%s”." % arg
    if len(hits) == 1:
        return _onu_card(hits[0])
    if len(hits) > 9:
        return "%d ONU cocok dengan “%s”. Tulis lebih lengkap." % (len(hits), arg)
    out = ["\U0001f4cb *%d ONU cocok*" % len(hits), _LINE]
    out += ["%s %s · PON %s/%s" % (_onu_icon(o), _f(o, "description") or _f(o, "serialNumber"),
                                        _f(o, "ponIndex"), _f(o, "onuIndex")) for o in hits]
    return "\n".join(out + ["", "\U0001f4a1 Tulis nama lebih lengkap untuk satu ONU."])


def _bermasalah(_):
    rows = [o for o in _onus() if _f(o, "isTroubled")]
    if not rows:
        return "✅ *Semua ONU normal*"
    groups = {}
    for o in rows:
        groups.setdefault((_f(o, "trouble") or {}).get("badgeLabel") or "?", []).append(o)
    out = ["⚠️ *ONU bermasalah: %d dari %d*" % (len(rows), len(_onus())), _LINE]
    for label, items in sorted(groups.items(), key=lambda kv: -len(kv[1])):
        out.append("\n*%s* (%d)" % (label, len(items)))
        for o in items[:6]:
            rx = _f(o, "rxPower")
            out.append("▪️ %s%s" % (_f(o, "description") or _f(o, "serialNumber"), " · %s dBm" % rx if rx is not None else ""))
        if len(items) > 6:
            out.append("… dan %d lainnya." % (len(items) - 6))
    return "\n".join(out)


_BULAN = ["", "Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"]


def _rp(n):
    return "Rp " + "{:,}".format(int(n or 0)).replace(",", ".")


def _tgl(iso):
    """'2026-11-22' -> '22 Nov'."""
    try:
        y, mo, d = str(iso)[:10].split("-")
        return "%d %s" % (int(d), _BULAN[int(mo)])
    except (ValueError, IndexError):
        return str(iso or "-")


def _today():
    return datetime.now(timezone.utc).astimezone(timezone(timedelta(hours=7))).date()  # WIB


def _late_days(inv):
    try:
        return (_today() - datetime.strptime(str(inv.get("dueDate"))[:10], "%Y-%m-%d").date()).days
    except ValueError:
        return 0


def _custid(c):
    return str(_pppoe(c) or "").split("@")[0]


def _unpaid(rows):
    return [i for i in rows if _f(i, "status") != "paid" and (_f(i, "remainingAmount") or 0) > 0]


def _tagihan(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    cid = _custid(c)
    rc = next((x for x in _dataset("runsnet-customers") if _f(x, "custId") == cid), None)
    unpaid = sorted(_unpaid([i for i in _dataset("runsnet-invoices") if _f(i, "custId") == cid]),
                    key=lambda i: str(_f(i, "periode")))
    pays = sorted((p for p in _dataset("runsnet-payments") if _f(p, "custId") == cid),
                  key=lambda p: str(_f(p, "payDate")), reverse=True)[:3]
    out = ["\U0001f4b3 *Tagihan %s*" % _f(c, "name"), _LINE]
    if rc:
        out += ["\U0001f4e6 Paket: %s (%s)" % (_f(rc, "serviceProfile"), _f(rc, "type")),
                "\U0001f4cb %s · %s · jatuh tempo %s" % (_f(rc, "status"), _f(rc, "connectivity"), _f(rc, "expiredDate"))]
    else:
        out.append("ℹ️ Belum ada data RunsNet untuk pelanggan ini")
    if unpaid:
        out += ["", "⚠️ *Belum dibayar: %d tagihan · %s*" % (len(unpaid), _rp(sum(_f(i, "remainingAmount") for i in unpaid)))]
        for i in unpaid[:6]:
            late = _late_days(i)
            out.append("• %s — %s · jatuh tempo %s%s" % (
                _tgl(_f(i, "periode")), _rp(_f(i, "remainingAmount")), _tgl(_f(i, "dueDate")),
                " · *terlambat %d hari*" % late if late > 0 else ""))
    else:
        out += ["", "✅ *Tidak ada tagihan tertunggak*"]
    if pays:
        out += ["", "\U0001f9fe *Pembayaran terakhir*"]
        out += ["• %s — %s · %s" % (_tgl(_f(p, "payDate")), _rp(_f(p, "amount")),
                                                  str(_f(p, "method") or "").replace("Pembayaran ", "")) for p in pays]
    return "\n".join(out)


def _tunggakan(_):
    unpaid = _unpaid(_dataset("runsnet-invoices"))
    late = [i for i in unpaid if _late_days(i) > 0]
    if not unpaid:
        return "✅ *Tidak ada tagihan tertunggak*"
    by = {}
    for i in late:
        g = by.setdefault(_f(i, "custId"), {"name": _f(i, "custName"), "sum": 0, "n": 0, "max": 0})
        g["sum"] += _f(i, "remainingAmount"); g["n"] += 1; g["max"] = max(g["max"], _late_days(i))
    rows = sorted(by.values(), key=lambda g: -g["sum"])
    out = ["\U0001f4b8 *Tunggakan*", _LINE,
           "⏰ Lewat jatuh tempo: *%d pelanggan* · %s" % (len(rows), _rp(sum(g["sum"] for g in rows))),
           "\U0001f4c5 Belum jatuh tempo: %d tagihan · %s" % (
               len(unpaid) - len(late), _rp(sum(_f(i, "remainingAmount") for i in unpaid if _late_days(i) <= 0))), ""]
    for g in rows[:12]:
        out.append("▪️ %s · %s · %d tagihan · terlambat %d hari" % (g["name"], _rp(g["sum"]), g["n"], g["max"]))
    if len(rows) > 12:
        out.append("… dan %d lainnya." % (len(rows) - 12))
    return "\n".join(out)


def _isolir(_):
    """Isolir menurut tiga sumber: status billing lokal, address-list isolir di router, dan RunsNet (sumber billing sebenarnya)."""
    cs = _dataset("customers")
    by_cid = {_custid(c): c for c in cs}
    seen = {}
    for c in cs:
        if _f(c, "billingStatus", "billing_status") == "isolir" or _f(c, "isolirRouter", "isolir_router"):
            seen[_f(c, "id")] = (_f(c, "name"), _pppoe(c), "router/billing")
    for x in _dataset("runsnet-customers"):
        if "isolir" in (str(_f(x, "status")) + " " + str(_f(x, "connectivity"))).lower():
            c = by_cid.get(_f(x, "custId"))
            seen.setdefault(_f(c, "id") if c else _f(x, "custId"), (_f(x, "name"), _f(x, "custId"), "RunsNet"))
    if not seen:
        return "✅ *Tidak ada pelanggan yang diisolir*"
    out = ["⛔ *Isolir: %d pelanggan*" % len(seen), _LINE]
    for name, ident, src in list(seen.values())[:20]:
        out.append("▪️ %s _(%s · %s)_" % (name, ident, src))
    return "\n".join(out)


def _laporan(_):
    bulan = str(_today())[:7]
    pays = [p for p in _dataset("runsnet-payments") if str(_f(p, "payDate"))[:7] == bulan]
    inv = [i for i in _dataset("runsnet-invoices") if str(_f(i, "periode"))[:7] == bulan]
    unpaid = _unpaid(inv)
    return "\n".join([
        "\U0001f4c8 *Keuangan %s %s*" % (_BULAN[int(bulan[5:7])], bulan[:4]), _LINE,
        "\U0001f4b0 Terbayar: *%s* (%d pembayaran)" % (_rp(sum(_f(p, "amount") or 0 for p in pays)), len(pays)),
        "\U0001f9fe Tagihan bulan ini: %d · belum lunas *%d* (%s)" % (len(inv), len(unpaid), _rp(sum(_f(i, "remainingAmount") for i in unpaid))),
        "", "\U0001f4a1 */tunggakan* untuk daftar yang lewat jatuh tempo."])


def _gb(b):
    return "%.1f GB" % ((b or 0) / 1e9)


def _trafik(arg):
    if not arg:
        r = _get("/api/traffic")
        o = (r.get("data", r) or {}).get("overview", {})
        return "\n".join([
            "\U0001f4c8 *Trafik jaringan (24 jam)*", _LINE,
            "⬇️ Download sekarang *%s Mbps* · ⬆️ Upload *%s Mbps*" % (o.get("currentDownloadMbps"), o.get("currentUploadMbps")),
            "\U0001f4ca Rata-rata %s · puncak %s Mbps" % (o.get("avgMbps"), o.get("peakMbps")),
            "\U0001f4e6 Volume: %s GB · antarmuka aktif %s" % (o.get("totalVolumeGb"), o.get("activeInterfacesCount")),
            "\U0001f550 Data: %s" % _age(o.get("lastSampledAt"))])
    c, msg = _one(arg)
    if not c:
        return msg
    r = _get("/api/customers/%s/traffic?range=24h" % _f(c, "id"))
    d = r.get("data", r)
    rx = [x for x in d["series"]["rx"] if x is not None]  # rx = download, tx = upload (dicek terhadap pemakaian)
    tx = [x for x in d["series"]["tx"] if x is not None]
    u = d.get("usage") or {}

    def line(ic, name, s):
        return "%s %s: sekarang *%.2f* · rata-rata %.2f · puncak %.2f Mbps" % (ic, name, s[-1], sum(s) / len(s), max(s)) if s else "%s %s: -" % (ic, name)
    out = ["\U0001f4c8 *Trafik %s (24 jam)*" % _f(c, "name"), _LINE, line("⬇️", "Download", rx), line("⬆️", "Upload", tx), "",
           "\U0001f4e6 *Pemakaian* _(perkiraan dari laju)_"]
    for k, lab in (("today", "Hari ini"), ("last7d", "7 hari"), ("thisMonth", "Bulan ini")):
        if u.get(k):
            out.append("%s: ⬇️ %s · ⬆️ %s" % (lab, _gb(u[k].get("download")), _gb(u[k].get("upload"))))
    return "\n".join(out)


_LAYER = {"optik": "Optik OLT/ONU", "mikrotik": "MikroTik", "log": "Log MikroTik", "trafik": "Trafik",
          "hulu": "Jalur hulu/uplink", "firewall": "Firewall", "billing": "Billing", "ont": "ONT/Modem",
          "aktif": "Tes aktif"}
_SCOPE = {"own": "hanya pelanggan ini", "shared": "gangguan bersama (beberapa pelanggan)", "unknown": "belum bisa dipastikan"}


def _quick(c):
    """Pemeriksaan cepat dari data terkini; aturan tetap, bukan model. Ambang CPU/RAM/perangkat adalah pilihan saya."""
    why = []
    if not _f(c, "isOnline", "is_online"):
        why.append("\U0001f534 Pelanggan sedang *offline*")
    if _f(c, "billingStatus", "billing_status") == "isolir":
        why.append("⛔ Status *isolir* (tagihan) — layanan dibatasi")
    try:
        o = next((x for x in _onus() if _f(x, "customerId") == _f(c, "id")), None)
    except NocError:
        o = None  # OLT/API tidak tersedia: lewati pemeriksaan optik, sisanya tetap jalan
    if o and _f(o, "rxPower") is not None and float(_f(o, "rxPower")) < _OPTICAL_WEAK:
        why.append("\U0001f526 Sinyal optik lemah: Rx *%s dBm*" % _f(o, "rxPower"))
    alerts = _alerts_of(c, 7)
    off = [a for a in alerts if _f(a, "type") == "offline"]
    if len(off) >= 3:
        why.append("\U0001f501 Sering putus: *%d kali* offline dalam 7 hari" % len(off))
    q = [a for a in alerts if _f(a, "type") == "queue" and (_ts(_f(a, "startedAt", "started_at")) or 0) > time.time() - 86400]
    if q:
        why.append("\U0001f6a6 *Antrean penuh* — kemungkinan bandwidth paket habis (%d kali, 24 jam terakhir)" % len(q))
    try:
        d = _cpe_of(c)
    except NocError:
        d = None  # GenieACS tidak tersedia
    if d:
        hl = _f(d, "health") or {}
        if (hl.get("cpuPercent") or 0) >= 80:
            why.append("\U0001f5a5️ Modem terbebani: CPU *%s%%*" % hl["cpuPercent"])
        if hl.get("memoryTotalKb") and 100 - 100 * (hl.get("memoryFreeKb") or 0) / hl["memoryTotalKb"] >= 90:
            why.append("\U0001f9e0 Memori modem hampir penuh")
        if (_f(d, "uptimeSeconds") or 10 ** 9) < 3600:
            why.append("\U0001f504 Modem baru restart (%s)" % _f(d, "uptimeText"))
        n = len([h for h in (_f(d, "hosts") or []) if h.get("active")])
        if n >= 10:
            why.append("\U0001f4f1 Banyak perangkat terhubung: *%d*" % n)
    return why


def _diagnosa(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    out = ["\U0001fa7a *Diagnosa %s*" % _f(c, "name"), _LINE]
    why = _quick(c)
    out.append("\U0001f50e *Pemeriksaan cepat (data terkini)*")
    out += why or ["✅ Tidak ada indikasi jelas di data aplikasi"]
    runs = _get("/api/anomalies/diagnostics?customerId=%s&limit=1" % _f(c, "id")).get("data") or []
    if runs:
        r = runs[0]
        ago = _age(_f(r, "finishedAt", "createdAt"))
        out += ["", "\U0001f9ea *Diagnosa aplikasi* _(%s · %s)_" % (ago, "otomatis" if _f(r, "triggerMode") == "auto" else "manual")]
        if _f(r, "status") != "done":
            out.append("⏳ Status: %s" % _f(r, "status"))
        else:
            out.append("\U0001f3af Penyebab: *%s*" % _LAYER.get(_f(r, "verdictLayer"), _f(r, "verdictLayer")))
            out.append("%s" % (_f(r, "verdictDetail") or ""))
            out.append("\U0001f4cd Cakupan: %s" % _SCOPE.get(_f(r, "verdictScope"), "-"))
            for f in (_f(r, "verdictSecondary") or [])[:6]:
                out.append("%s %s: %s" % ("\U0001f534" if f.get("status") == "fail" else "\U0001f7e0", f.get("label"), f.get("value")))
        if (_ts(_f(r, "finishedAt", "createdAt")) or 0) < time.time() - 1800:
            out.append("\n⚠️ _Hasil ini bukan kondisi sekarang. Untuk diagnosa baru (ping, traceroute) jalankan dari aplikasi._")
    else:
        out += ["", "\U0001f9ea Belum ada diagnosa aplikasi untuk pelanggan ini. Jalankan dari aplikasi untuk tes ping dan traceroute."]
    out += ["", "\U0001f916 Butuh analisa lebih dalam? Tulis *tanya kenapa %s ...* agar dijawab model (memakai token)." % _f(c, "name")]
    return "\n".join(out)


def _mikrotik(arg):
    """Detail router MikroTik dari aplikasi (/api/routers/resources, /pppoe, /queues). Hanya baca."""
    r = _get("/api/routers/resources")
    items = (r.get("data", r) or {}).get("items") or []
    if not items:
        return "Belum ada router di aplikasi."
    q = arg.lower().strip()
    pick = [x for x in items if q and q in str(_f(x, "name")).lower()] or items[:1]
    out = []
    for x in pick:
        cpu, ram = _f(x, "cpuLoad"), _f(x, "memoryUsage")
        ifs = _f(x, "interfaces") or []
        try:
            pp = _get("/api/routers/%s/pppoe" % _f(x, "id")).get("data") or []
            qs = _get("/api/routers/%s/queues" % _f(x, "id")).get("data") or []
        except NocError:
            pp, qs = [], []
        names = {s.get("name"): s.get("customerName") for s in pp}
        hot = (cpu or 0) >= 85  # ambang CPU bawaan NOC
        out += ["%s *%s* · %s" % ("\U0001f534" if hot or not _f(x, "active") else "\U0001f7e2", _f(x, "name"), _f(x, "role") or "-"), _LINE,
                "\U0001f5a5️ %s · RouterOS %s" % (_f(x, "boardModel") or "-", _f(x, "rosVersion") or "-"),
                "⏱️ Uptime: %s" % (_f(x, "uptime") or "-"),
                "\U0001f4ca CPU *%s%%*%s · RAM *%s%%* · latensi %s ms" % (cpu, " \U0001f534" if hot else "", ram, _f(x, "latencyMs")),
                "⬇️ %s Mbps · ⬆️ %s Mbps" % (_f(x, "currentDownloadMbps"), _f(x, "currentUploadMbps")),
                "\U0001f465 PPPoE aktif: *%d* · Queue: %d (drop: %d)" % (len(pp), len(qs) or _f(x, "queueCount"), sum(1 for z in qs if z.get("dropped"))),
                "\U0001f50c Antarmuka: %d/%d aktif" % (sum(1 for i in ifs if i.get("running")), len(ifs)), ""]
        busy = sorted((i for i in ifs if (i.get("rxMbps") or 0) + (i.get("txMbps") or 0) > 0),
                      key=lambda i: -((i.get("rxMbps") or 0) + (i.get("txMbps") or 0)))[:5]
        if busy:
            out.append("\U0001f4c8 *Antarmuka tersibuk*")
            out += ["%s %s%s · ⬇️ %s ⬆️ %s Mbps" % (
                "\U0001f7e2" if i.get("running") else "\U0001f534", i.get("name"), " [%s]" % i["comment"] if i.get("comment") else "",
                i.get("rxMbps"), i.get("txMbps")) for i in busy]
        else:  # laju antarmuka sering 0 pada satu sampel; jangan tampilkan nol sebagai fakta
            out.append("ℹ️ _Laju antarmuka belum terbaca saat ini (coba lagi sebentar)_")
        down = [i for i in ifs if not i.get("running")]
        if down:
            out.append("\U0001f534 Tidak aktif: " + ", ".join("%s%s" % (i.get("name"), " [%s]" % i["comment"] if i.get("comment") else "") for i in down[:6]))
        top = sorted(qs, key=lambda z: -((z.get("rate") or {}).get("download") or 0))[:5]
        if top:
            out += ["", "\U0001f51d *Pengguna terpadat* _(download sekarang)_"]
            for z in top:
                pppoe = str(z.get("name", "")).strip("<>").replace("pppoe-", "")
                out.append("▪️ %s · %.2f Mbps" % (names.get(pppoe) or pppoe, ((z.get("rate") or {}).get("download") or 0) / 1e6))
        out.append("")
    return "\n".join(out).rstrip()


def _device(arg):
    """Daftar semua perangkat (router + OLT) dan status jangkauannya, seperti 'cek device' di aplikasi."""
    if arg:
        return _mikrotik(arg)
    r = _get("/api/devices/status")
    d = r.get("data", r) or {}
    s = d.get("summary") or {}
    out = ["\U0001f5a5\ufe0f *Perangkat (%s)*" % s.get("totalDevices", "-"), _LINE]
    for kind, rows in (("Router", d.get("routers") or []), ("OLT", d.get("olts") or [])):
        for x in rows:
            ok = _f(x, "reachability") == "reachable" or (_f(x, "status") == "aktif" and _f(x, "reachability") == "unknown")
            out.append("%s *%s* · %s · %s · %s%s" % (
                "\U0001f7e2" if ok else "\U0001f534", kind, _f(x, "name"), _f(x, "host"), _f(x, "status"),
                " · %s ms" % x["latencyMs"] if isinstance(x.get("latencyMs"), (int, float)) else ""))
    out += ["", "\U0001f4a1 Ketik *cek mikrotik* atau *olt* untuk detail."]
    return "\n".join(out)


def _koneksi(_):
    """Status koneksi tiap bagian. Model Hermes sengaja tidak dites (akan memakai token)."""
    out = ["\U0001f50c *Status koneksi*", _LINE]

    def row(ok, text):
        out.append("%s %s" % ("\U0001f7e2" if ok else "\U0001f534", text))
    try:
        olts = _get("/api/olts").get("data") or []
        row(True, "Server NOC: terhubung")
    except NocError as e:
        row(False, "Server NOC: %s" % {"down": "tidak terjangkau", "auth": "kunci ditolak", "nokey": "kunci belum diisi"}.get(e.kind, "error HTTP %s" % e.code))
        return "\n".join(out + ["", "\U0001f6e0️ Perintah lain tidak bisa dipakai sampai NOC pulih."])
    try:
        row(True, "GenieACS: terhubung (%d modem)" % len(_cpes()))
    except NocError as e:
        row(False, "GenieACS: %s" % ("tidak terhubung" if e.kind == "genieacs" else "error"))
    for o in olts:
        s = _f(o, "lastSeenAt", "last_seen_at")
        row(not _stale_note(s, "OLT") and _f(o, "status") == "aktif", "OLT %s: terlihat %s" % (_f(o, "name"), _age(s)))
    try:
        r0 = _get("/api/traffic")
        s = ((r0.get("data", r0) or {}).get("overview") or {}).get("lastSampledAt")
        row(not _stale_note(s, "Router"), "Router (data trafik): %s" % _age(s))
    except NocError:
        row(False, "Router (data trafik): tidak tersedia")
    wa = _bridge_state()
    row(wa == "connected", "WhatsApp bot: %s" % ("tersambung" if wa == "connected" else "TERPUTUS (%s)" % wa))
    cs = _dataset("customers")
    last = max((str(_f(c, "lastUpdatedAt", "last_updated_at") or "") for c in cs), default="")
    row(bool(last) and (_age_s(last) or 0) < 900, "Data pelanggan: %s" % _age(last or None))
    return "\n".join(out)


def _lemah(_):
    rows = _weak(_dataset("customers"))
    if not rows:
        return "✅ *Tidak ada pelanggan dengan sinyal lemah*"
    out = ["\U0001f526 *Sinyal lemah: %d pelanggan*" % len(rows), "_redaman di bawah %s dBm, terburuk dulu_" % _OPTICAL_WEAK, _LINE]
    for c in rows[:15]:
        odp = _f(c, "odpName", "odp_name")
        out.append("%s *%s* · %s dBm%s" % (
            "\U0001f7e2" if _f(c, "isOnline", "is_online") else "\U0001f534", _f(c, "name"),
            _f(c, "opticalPower", "optical_power"), " · ODP %s" % odp if odp else ""))
    if len(rows) > 15:
        out.append("\n… dan %d lainnya." % (len(rows) - 15))
    return "\n".join(out)


def _router(_):
    rows = _dataset("routers")
    if not rows:
        return "Belum ada router."
    out = ["\U0001f4e1 *Router (%d)*" % len(rows), _LINE]
    # lastSeenAt router tidak diperbarui poller; kesegaran dinilai dari data trafik terakhir
    try:
        r0 = _get("/api/traffic")
        sampled = ((r0.get("data", r0) or {}).get("overview") or {}).get("lastSampledAt")
    except NocError:
        sampled = None
    warn = _stale_note(sampled, "Data trafik router") if sampled else ""
    for r in rows[:25]:
        ok = _f(r, "status") == "aktif" and not warn
        out.append("%s *%s* · %s" % ("\U0001f7e2" if ok else "\U0001f534", _f(r, "name"), _f(r, "status")))
    out.append("    _data trafik: %s_" % _age(sampled))
    if warn:
        out += ["", warn, "\U0001f6e0️ Periksa router/kolektor: apakah listrik, uplink, dan layanan API router masih hidup?"]
    return "\n".join(out)


def _offline(_):
    cs = _dataset("customers")
    rows = [c for c in cs if not _f(c, "isOnline", "is_online")]
    out = ["\U0001f534 *Offline: %d dari %d pelanggan*" % (len(rows), len(cs)), _LINE]
    for c in rows[:15]:
        out.append("▪️ %s _(%s)_" % (_f(c, "name"), _pppoe(c)))
    if len(rows) > 15:
        out.append("\n… dan %d lainnya. Persempit dengan */cek (nama pelanggan)*." % (len(rows) - 15))
    return "\n".join(out)


def _full(c):
    lines = [_brief(c)]
    if _f(c, "address"):
        lines.append("\U0001f4cd Alamat: %s" % _f(c, "address"))
    if _f(c, "odpName", "odp_name"):
        lines.append("\U0001f5c4️ ODP: %s" % _f(c, "odpName", "odp_name"))
    dbm = _f(c, "opticalPower", "optical_power")
    if dbm is not None:
        weak = float(dbm) < _OPTICAL_WEAK
        lines.append("\U0001f4e1 Redaman: %s dBm %s" % (dbm, "\U0001f534 *lemah*" if weak else "\U0001f7e2 baik"))
    rows = _alerts_of(c, 7)
    if not rows:
        return "\n".join(lines + ["", "✅ *Tidak ada gangguan 7 hari terakhir*"])
    lines += ["", "⚠️ *Gangguan 7 hari: %d*" % len(rows)] + _incident_lines(rows, 5)
    if len(rows) > 5:
        lines.append("\n\U0001f4a1 Ketik *riwayat %s* untuk lebih banyak." % _f(c, "name"))
    return "\n".join(lines)


def _cek(arg):
    if not arg:
        return "Pakai: /cek (nama pelanggan)"
    c, msg = _one(arg, _chats.get("/cek " + _norm(arg)))
    return _profil(_pppoe(c)) if c else msg  # /cek = profil ringkas; status, tagihan, optik, dst. punya perintah sendiri


def _pilih(arg):
    rows = _pending["rows"]
    if time.time() - _pending["t"] > 300 or not rows:
        return "Daftar pilihan sudah kedaluwarsa. Ulangi /cek (nama pelanggan)."
    try:
        n = int(arg.split()[0])  # suara poll datang sebagai "/pilih 2 NAMA"
    except (ValueError, IndexError):
        n = 0
    if not 1 <= n <= len(rows):
        return "Pilih nomor 1-%d, mis. /pilih 1" % len(rows)
    return _profil(_pppoe(rows[n - 1]))


def _detail(arg):
    c, msg = _one(arg)
    return _full(c) if c else msg


def _riwayat(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    rows = _alerts_of(c, 7)
    if not rows:
        return "✅ *%s*: tidak ada gangguan 7 hari terakhir." % _f(c, "name")
    return "\n".join(["\U0001f4dc *Gangguan %s* — 7 hari: %d" % (_f(c, "name"), len(rows)), _LINE]
                     + _incident_lines(rows, 10))


# ---------- Tes ping dari router (SSH, baca-saja). Target divalidasi ketat: hanya IPv4/nama host, tanpa spasi/tanda kutip ----------
_SSH_CONFIG = "/opt/data/ssh/config"
_HOST_RE = re.compile(r"^(?:\d{1,3}(?:\.\d{1,3}){3}|[A-Za-z0-9](?:[A-Za-z0-9.-]{0,60}[A-Za-z0-9])?\.[A-Za-z]{2,})$")


def _rtt_ms(s):
    """'20ms504us' -> 20.504 ms."""
    mult = {"s": 1000.0, "ms": 1.0, "us": 0.001}
    return sum(int(n) * mult[u] for n, u in re.findall(r"(\d+)(ms|us|s)", s or ""))


def _session_of(c):
    """Sesi PPPoE aktif pelanggan di router (alamat, uptime), atau None bila offline."""
    cid = _custid(c)
    for r in (_get("/api/routers").get("data") or []):
        for s in (_get("/api/routers/%s/pppoe" % _f(r, "id")).get("data") or []):
            if str(_f(s, "name") or "").startswith(cid) or str(_f(s, "name") or "").lower() == str(_pppoe(c) or "").lower():
                return s
    return None


def _pppoe_addr(c):
    s = _session_of(c)
    return _f(s, "address") if s else None


# ---- jawaban per aspek: tiap jenis pertanyaan tentang pelanggan dijawab berbeda, sesuai yang ditanya ----
def _ic(on):
    return "\U0001f7e2" if on else "\U0001f534"


def _bill(c):
    b = _f(c, "billingStatus", "billing_status")
    return "%s %s" % (b, "⛔" if b == "isolir" else "✅")


def _status_cmd(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    on = _f(c, "isOnline", "is_online")
    out = ["%s *%s* sedang *%s*" % (_ic(on), _f(c, "name"), "ONLINE" if on else "OFFLINE")]
    if on:
        try:
            s = _session_of(c)
        except NocError:
            s = None
        if s:
            out.append("⏱️ Sesi PPPoE %s · IP %s" % (_f(s, "uptimeHuman") or _f(s, "uptime"), _f(s, "address")))
    else:
        r = _get("/api/alerts?status=active")
        a = next((x for x in (r.get("data", r) if isinstance(r, dict) else r) or []
                  if _f(x, "type") == "offline" and _f(x, "customerId") == _f(c, "id")), None)
        if a:
            out.append("⏱️ Sejak %s lalu" % _dur(time.time() - (_epoch(_f(a, "startedAt")) or time.time())))
            why = _cause_line(a)
            if why:
                out.append(why)
        else:
            out.append("ℹ️ Tidak ada alert offline aktif untuk pelanggan ini")
    out.append("\U0001f4b3 Billing %s · \U0001f550 data %s" % (_bill(c), _age(_f(c, "lastUpdatedAt", "last_updated_at"))))
    return "\n".join(out)


def _profil(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    rc = next((x for x in _dataset("runsnet-customers") if _f(x, "custId") == _custid(c)), None)
    out = ["\U0001f464 *%s* · %s" % (_f(c, "name"), "online" if _f(c, "isOnline", "is_online") else "offline"), _LINE,
           "\U0001f194 PPPoE: %s" % _pppoe(c)]
    if rc:
        out.append("\U0001f4e6 Paket: %s" % _f(rc, "serviceProfile"))
    if _f(c, "address"):
        out.append("\U0001f4cd %s" % _f(c, "address"))
    if _f(c, "odpName", "odp_name"):
        out.append("\U0001f5c4️ ODP: %s" % _f(c, "odpName", "odp_name"))
    out += ["\U0001f4b3 Billing: %s" % _bill(c), "",
            "\U0001f4a1 Tanya lebih spesifik: _status_ · _tagihan_ · _optik_ · _modem_ · _wifi_ · _trafik_ · _riwayat_ · _ping_ + nama"]
    return "\n".join(out)


def _optik(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    o = next((x for x in _onus() if _f(x, "customerId") == _f(c, "id")), None)
    if not o:
        dbm = _f(c, "opticalPower", "optical_power")
        return ("\U0001f526 *Optik %s*\nRx %s dBm (dari data pelanggan). ONU belum terhubung ke pelanggan ini." % (_f(c, "name"), dbm)
                if dbm is not None else "\U0001f526 *%s*: belum ada data optik/ONU untuk pelanggan ini." % _f(c, "name"))
    rx, t = _f(o, "rxPower"), _f(o, "trouble") or {}
    weak = rx is not None and float(rx) < _OPTICAL_WEAK
    out = ["\U0001f526 *Optik %s*" % _f(c, "name"), _LINE]
    if rx is not None:
        out.append("\U0001f4e1 Rx *%s dBm* %s · Tx %s · redaman %s dB" % (rx, "\U0001f534 lemah" if weak else "\U0001f7e2 baik", _f(o, "txPower"), _f(o, "attenuation")))
    else:
        out.append("\U0001f534 ONU *offline* — tidak ada pembacaan daya optik")
    out.append("\U0001f3e2 %s · PON %s · ONU %s · SN %s" % (_f(o, "oltName"), _f(o, "ponIndex"), _f(o, "onuIndex"), _f(o, "serialNumber")))
    if t:
        out.append("\U0001fa7a %s — %s" % (t.get("badgeLabel"), t.get("troubleDescription")))
    return "\n".join(out)


def _alamat(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    out = ["\U0001f4cd *Lokasi %s*" % _f(c, "name"), _LINE, "Alamat: %s" % (_f(c, "address") or "belum diisi di aplikasi"),
           "ODP: %s" % (_f(c, "odpName", "odp_name") or "belum diisi")]
    lat, lon = _f(c, "latitude"), _f(c, "longitude")
    if lat is not None and lon is not None:
        out.append("\U0001f5fa️ https://maps.google.com/?q=%s,%s" % (lat, lon))
    else:
        out.append("\U0001f5fa️ Koordinat belum diisi")
    return "\n".join(out)


def _perangkat(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    d = _cpe_of(c)
    if not d:
        return "\U0001f4e1 *%s*: modem belum terdeteksi di GenieACS." % _f(c, "name")
    hosts = [h for h in (_f(d, "hosts") or []) if h.get("active")]
    out = ["\U0001f4f1 *Perangkat terhubung ke %s* (%d)" % (_f(c, "name"), len(hosts)), _LINE]
    out += ["▪️ %s · %s · %s" % (h.get("hostname") or "-", h.get("ip") or "-", h.get("interfaceType") or "-") for h in hosts[:15]]
    if len(hosts) > 15:
        out.append("… dan %d lainnya." % (len(hosts) - 15))
    return "\n".join(out if hosts else out + ["Tidak ada perangkat aktif"])


def _ip(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    rc = next((x for x in _dataset("runsnet-customers") if _f(x, "custId") == _custid(c)), None)
    out = ["\U0001f310 *IP %s*" % _f(c, "name"), _LINE]
    live = None
    if _f(c, "isOnline", "is_online"):
        try:
            live = _session_of(c)
        except NocError:
            pass
    out.append("\U0001f7e2 Sesi PPPoE aktif · IP *%s* · %s" % (_f(live, "address"), _f(live, "uptimeHuman") or _f(live, "uptime") or "-") if live
               else "\U0001f534 Tidak ada sesi PPPoE aktif saat ini")
    if rc:
        out.append("\U0001f4cb RunsNet: IP %s · MAC %s" % (_f(rc, "ipAddress") or "-", _f(rc, "macAddress") or "-"))
    return "\n".join(out)


def _paket(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    rc = next((x for x in _dataset("runsnet-customers") if _f(x, "custId") == _custid(c)), None)
    out = ["\U0001f4e6 *Paket %s*" % _f(c, "name"), _LINE]
    if rc:
        mb = re.search(r"(\d+)\s*Mbps", str(_f(rc, "serviceProfile")), re.I)
        out += ["Profil: %s (%s)" % (_f(rc, "serviceProfile"), _f(rc, "type")), "Kecepatan: %s" % ("*%s Mbps*" % mb.group(1) if mb else "-"),
                "Status RunsNet: %s · jatuh tempo %s" % (_f(rc, "status"), _f(rc, "expiredDate"))]
    else:
        out.append("Belum ada data paket dari RunsNet.")
    try:
        r = _get("/api/customers/%s/traffic?range=24h" % _f(c, "id"))
        u = ((r.get("data", r) or {}).get("usage") or {}).get("thisMonth") or {}
        if u:
            out.append("Pemakaian bulan ini: ⬇️ %s · ⬆️ %s" % (_gb(u.get("download")), _gb(u.get("upload"))))
    except NocError:
        pass
    return "\n".join(out)


def _ssid(arg):
    c, msg = _one(arg)
    if not c:
        return msg
    d = _cpe_of(c)
    wf = (_f(d, "wifi") or {}) if d else {}
    if not wf.get("ssid"):
        return "\U0001f4f6 *%s*: data WiFi belum tersedia dari modem." % _f(c, "name")
    return "\n".join(["\U0001f4f6 *WiFi %s*" % _f(c, "name"), _LINE, "Nama: *%s*" % wf["ssid"],
                      "Pita: %s · keamanan %s" % (wf.get("radioFrequency") or "-", wf.get("security") or "-"),
                      "Perangkat terhubung: %s" % wf.get("clientCount", "-"), "", "\U0001f511 Sandi? Tulis *password %s*" % (_f(c, "name") or "")])


def _ping(arg):
    import subprocess
    q = arg.strip()
    if not q:
        return "Pakai: /ping (nama pelanggan | IP | internet | olt)"
    ql = q.lower()
    if ql in ("internet", "google"):
        target, label = "8.8.8.8", "Internet (8.8.8.8)"
    elif ql == "olt":
        olts = _get("/api/olts").get("data") or []
        if not olts:
            return "Belum ada OLT di aplikasi."
        target, label = str(_f(olts[0], "host")).split(":")[0], "OLT " + str(_f(olts[0], "name"))
    elif _HOST_RE.match(q):
        target, label = q, q
    else:
        c, msg = _one(q)
        if not c:
            return msg
        target = _pppoe_addr(c)
        if not target:
            return "\U0001f534 *%s* tidak sedang tersambung PPPoE, jadi tidak ada alamat untuk di-ping." % _f(c, "name")
        label = "%s (%s)" % (_f(c, "name"), target)
    hosts = [l.split()[1] for l in open(_SSH_CONFIG) if l.strip().startswith("Host ") and "*" not in l] if os.path.exists(_SSH_CONFIG) else []
    host = _env("NOC_PING_ROUTER") or (hosts[0] if hosts else "")
    if not host:
        return "⚠️ Router untuk ping belum diatur (host SSH tidak ditemukan)."
    try:
        r = subprocess.run(["ssh", "-F", _SSH_CONFIG, "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", host, "/ping address=%s count=4" % target],
                           capture_output=True, text=True, timeout=25)
    except (subprocess.TimeoutExpired, OSError):
        return "\U0001f50c *Router tidak terjangkau lewat SSH* — ping tidak bisa dijalankan.\n\U0001f6e0️ Coba lagi sebentar atau periksa koneksi ke router."
    out = " ".join((r.stdout or "").split())
    m1 = re.search(r"sent=(\d+) received=(\d+) packet-loss=(\d+)%", out)
    if not m1:
        return "\U0001f50c *Ping gagal dijalankan*\n%s" % ((r.stderr or out or "tidak ada keluaran").strip()[:160])
    sent, got, loss = int(m1.group(1)), int(m1.group(2)), int(m1.group(3))
    head = ["\U0001f3d3 *Ping %s*" % label, _LINE]
    if got == 0:
        return "\n".join(head + ["\U0001f534 *Tidak ada balasan* (0/%d)" % sent,
                                 "\U0001f4a1 Kemungkinan: pelanggan offline, modem mati, atau perangkat memblokir ICMP.", "\U0001f6f0️ dari router %s" % host])
    avg, mn, mx = (_rtt_ms(re.search(p + r"=(\S+)", out).group(1)) if re.search(p + r"=(\S+)", out) else 0 for p in ("avg-rtt", "min-rtt", "max-rtt"))
    ic = "\U0001f7e2" if loss == 0 and avg < 100 else "\U0001f7e0"
    note = "" if ic == "\U0001f7e2" else " — %s" % ("ada paket hilang" if loss else "latensi tinggi")
    return "\n".join(head + ["%s %d/%d balasan · loss %d%%%s" % (ic, got, sent, loss, note),
                             "⏱️ rata-rata *%.1f ms* · min %.1f · maks %.1f" % (avg, mn, mx),
                             "\U0001f6f0️ dari router %s" % host])


def _threaded(fn):
    """Perintah lambat (ping lewat SSH) dijalankan di thread agar gateway tidak macet."""
    async def run(raw_args=""):
        return await asyncio.to_thread(fn, raw_args)
    return run


# ---------- Notifikasi otomatis: pelanggan offline/LOS, OLT/router tanpa kabar, NOC tidak terjangkau ----------
# Pengaman "jangan asal kirim": MATI secara bawaan; kondisi yang sudah berlangsung saat dihidupkan tidak diumumkan;
# offline baru diumumkan setelah bertahan >= 2 menit dan terlihat >= 2 pemeriksaan; satu kejadian = satu pesan (tanpa ulang);
# kejadian bersamaan digabung; hanya ke nomor terdaftar. Status disimpan di berkas agar restart tidak mengirim ulang.
_NOTIFY_FILE = "/opt/data/noc_notify.json"
_NOTIFY_LOCK = "/opt/data/noc_notify.lock"
_NOTIFY_EVERY, _NOTIFY_MASS, _NOTIFY_COOLDOWN, _NOTIFY_VERIFY_MAX, _VERIFY_TIMEOUT = 15, 5, 1800, 8, 4
_nlog = logging.getLogger("noc_notify")
_OLT_FRESH_S = 180  # data OLT lebih tua dari ini tidak dipakai sebagai bukti


def _hms(ts=None):
    return datetime.fromtimestamp(ts or time.time(), timezone.utc).astimezone(timezone(timedelta(hours=7))).strftime("%H:%M:%S")
_TAG_NOTIF = _TAG_NOC


def _nload():
    try:
        return json.load(open(_NOTIFY_FILE))
    except (OSError, ValueError):
        return {}


def _nsave(st):
    tmp = _NOTIFY_FILE + ".tmp"
    with open(tmp, "w") as f:
        json.dump(st, f)
    os.replace(tmp, _NOTIFY_FILE)


def _recipients():
    raw = _env("NOC_NOTIFY_USERS") or _env("WHATSAPP_ALLOWED_USERS")
    return [x.strip() for x in raw.split(",") if x.strip().isdigit()]


def _chat_of(phone):
    try:  # chat yang sama dengan percakapan biasa (ID @lid) bila pemetaannya ada
        return "%s@lid" % json.load(open("%s/lid-mapping-%s.json" % (_LID_DIR, phone)))
    except (OSError, ValueError):
        return "%s@s.whatsapp.net" % phone


def _wa_send(chat, text):
    req = urllib.request.Request(
        "http://127.0.0.1:%s/send" % _env("WHATSAPP_BRIDGE_PORT", "3000"),
        data=json.dumps({"chatId": chat, "message": text}).encode(), headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=15) as r:
            return r.status == 200
    except (urllib.error.URLError, TimeoutError, OSError):
        return False


def _dur(s):
    s = int(s or 0)
    if s >= 172800:
        return "%d hari %d jam" % (s // 86400, s % 86400 // 3600)
    return "%d dtk" % s if s < 90 else "%d mnt" % (s // 60) if s < 5400 else "%d jam %d mnt" % (s // 3600, s % 3600 // 60)


def _epoch(v):
    return float(v) if isinstance(v, (int, float)) else _ts(v)


def _cause_line(a):
    cause = str(_f(a, "offlineCause") or "").lower()
    if "los" in cause:
        return "\U0001f526 LOS: sinyal optik hilang (kemungkinan kabel/fiber putus)"
    if cause == "power":
        return "\U0001f50c mati listrik / ONT dimatikan"
    return str(_f(a, "offlineEvidence") or "").split(". ")[0][:110]


def _collect():
    """Kondisi gangguan saat ini: {kunci: (jenis, teks, umur_detik, nama)}. Melempar NocError bila NOC tidak terjangkau."""
    conds = {}
    r = _get("/api/alerts?status=active")
    for a in (r.get("data", r) if isinstance(r, dict) else r) or []:
        if _f(a, "type") != "offline":
            continue
        name = (_f(a, "location") or {}).get("name") or "pelanggan"
        age = max(0, time.time() - (_epoch(_f(a, "startedAt", "started_at")) or time.time()))
        why = _cause_line(a)
        conds["off:%s" % _f(a, "id")] = ("off", "\U0001f534 *%s* offline \u00b7 %s%s" % (name, _dur(age), "\n    " + why if why else ""), age, name,
                                       {"cid": _f(a, "customerId", "customer_id"), "rid": _f(a, "routerId", "router_id"), "t0": _epoch(_f(a, "startedAt", "started_at"))})
    for o in (_get("/api/olts").get("data") or []):
        s = _age_s(_f(o, "lastSeenAt", "last_seen_at"))
        if s is None or s > _STALE_S:
            conds["olt:%s" % _f(o, "id")] = ("dev", "\U0001f6a8 *OLT %s* tidak ada kabar %s — kemungkinan putus dari NOC" % (_f(o, "name"), _dur(s)), s or 0, _f(o, "name"))
    r0 = _get("/api/traffic")
    s = _age_s(((r0.get("data", r0) or {}).get("overview") or {}).get("lastSampledAt"))
    if s is not None and s > _STALE_S:
        conds["router"] = ("dev", "\U0001f6a8 *Router* tidak ada data trafik %s — kemungkinan putus dari NOC" % _dur(s), s, "Router")
    return conds


def _verify(key, k):
    """Konfirmasi LANGSUNG ke MikroTik (sesi PPPoE), OLT (status ONU), GenieACS (status modem). Dicek PARALEL dengan batas
    waktu pendek; berhenti begitu >= 2 sumber sepakat 'turun'. -> (terkonfirmasi, baris_bukti). Terkonfirmasi juga bila
    MikroTik 'turun' dan kondisi bertahan >= 3 pemeriksaan (sumber lain lambat/tidak tersedia)."""
    from concurrent.futures import ThreadPoolExecutor, wait, FIRST_COMPLETED
    ref = k.get("ref") or {}
    cid, rid = ref.get("cid"), ref.get("rid")
    c = next((x for x in _dataset("customers") if _f(x, "id") == cid), None)

    def mikrotik():
        rids = [rid] if rid else [_f(r, "id") for r in (_get("/api/routers", _VERIFY_TIMEOUT).get("data") or [])]  # router tak diketahui: periksa semua
        sess = [s for r_ in rids for s in (_get("/api/routers/%s/pppoe" % r_, _VERIFY_TIMEOUT).get("data") or [])
                if c and str(_f(s, "name") or "").startswith(_custid(c))]
        return (not sess), "\U0001f5a5\ufe0f MikroTik: sesi PPPoE *%s*" % ("tidak aktif" if not sess else "masih aktif (%s)" % _f(sess[0], "address"))

    def olt():
        items = (_get("/api/onus?limit=500", _VERIFY_TIMEOUT).get("data") or {}).get("items") or []
        o = next((x for x in items if _f(x, "customerId") == cid), None)
        if not o:
            return None, "\U0001f3e2 OLT: ONU belum terhubung ke pelanggan"
        age = _age_s(_f(o, "capturedAt"))
        if age is None or age > _OLT_FRESH_S:
            return None, "\U0001f3e2 OLT: data lama (%s), *tidak dipakai* untuk menyimpulkan" % (_dur(age) if age is not None else "waktu tidak diketahui")
        off = _f(o, "status") != "online"
        rx, at = _f(o, "rxPower"), _f(o, "attenuation")
        k["_rx"], k["_pon"] = rx, (_f(o, "oltId"), _f(o, "ponIndex"))
        if rx is None:
            red = "\U0001f4f6 Redaman: tidak terbaca (ONU tidak mengirim sinyal)"
        else:
            red = "\U0001f4f6 Redaman terakhir: *%s dBm*%s%s" % (rx, " \u00b7 %s dB" % at if at is not None else "", " \u26a0\ufe0f lemah" if rx < -27 else "")
        return off, "\U0001f3e2 OLT: ONU *%s* (PON %s/ONU %s)\n%s \u00b7 data %s" % (
            "offline" if off else "online", _f(o, "ponIndex"), _f(o, "onuIndex"), red, _age(_f(o, "capturedAt")))

    def genie():
        rows = _get("/api/cpe?limit=100", _VERIFY_TIMEOUT).get("data") or []
        d = next((x for x in rows if c and (_f(x, "customerId") == cid or str(_f(x, "pppoeUsername") or "").lower() == str(_pppoe(c) or "").lower())), None)
        if not d:
            return None, "\U0001f4e1 GenieACS: modem tidak terdaftar"
        off = not _f(d, "isOnline")
        inf = _f(d, "lastInformAt")
        return off, "\U0001f4e1 GenieACS: modem *%s* · inform terakhir %s" % (
            "offline" if off else "online", _age(datetime.fromtimestamp(inf, timezone.utc).isoformat()) if inf else "-")

    names = ("mt", "olt", "cpe")
    waiting = {"mt": "\U0001f5a5\ufe0f MikroTik: belum menjawab", "olt": "\U0001f3e2 OLT: belum menjawab", "cpe": "\U0001f4e1 GenieACS: belum menjawab"}
    res, down, router_down = dict(waiting), 0, False
    k["_st"] = {}
    ex = ThreadPoolExecutor(3)
    futs = {ex.submit(fn): nm for nm, fn in zip(names, (mikrotik, olt, genie))}
    pending, t_end = set(futs), time.time() + _VERIFY_TIMEOUT
    while pending and time.time() < t_end:
        done, pending = wait(pending, timeout=max(0.05, t_end - time.time()), return_when=FIRST_COMPLETED)
        for f in done:
            nm = futs[f]
            try:
                d, line = f.result()
            except (NocError, OSError):
                d, line = None, waiting[nm].replace("belum menjawab", "tidak terbaca")
            res[nm] = line
            k.setdefault("_st", {})[nm] = d  # True = turun, False = normal, None = tidak tahu
            down += bool(d)
            router_down = router_down or (nm == "mt" and bool(d))
        if down >= 2:  # cukup 2 sumber sepakat; sumber ketiga diberi tenggang 2 dtk (GenieACS ±1,3 dtk)
            t_end = min(t_end, time.time() + 2)
    ex.shutdown(wait=False)
    k["vt"] = time.time()  # waktu verifikasi, ditampilkan di pesan
    return (down >= 2) or (router_down and k.get("seen", 0) >= 3), [res[n] for n in names]



def _off_block(k):
    """Satu pelanggan offline, rapi untuk layar HP: tiap info satu baris pendek, tanpa indentasi."""
    head, _, rest = k["line"].partition("\n")
    title, _, dur = head.partition(" \u00b7 ")
    t0 = (k.get("ref") or {}).get("t0")
    if t0:
        dur = "%s (sejak %s WIB)" % (_dur(time.time() - t0), _hms(t0)[:5])
    why = k.get("why") or rest.strip()
    lab = "Dugaan penyebab" if k.get("why") else "Penyebab"
    if why:
        ico, _, txt = why.partition(" ")
        why = "%s *%s:* %s" % (ico, lab, txt) if txt and not ico[:1].isalnum() else "\u2754 *" + lab + ":* " + why
    else:
        why = "\u2754 *Penyebab:* belum diketahui (lihat verifikasi di bawah)"
    out = [title] + (["\u23f1\ufe0f " + dur] if dur else []) + [why]
    if k.get("ev"):
        out += ["", "\U0001f50e *Verifikasi langsung* \u00b7 %s WIB" % _hms(k.get("vt") or k.get("evt"))] + list(k["ev"])
    return out


def _compose(pend, back):
    offs = [k for k in pend if k["kind"] == "off"]
    devs = [k for k in pend if k["kind"] == "dev"]
    back_off = [k for k in back if k.get("kind") == "off"]
    back_dev = [k for k in back if k.get("kind") != "off"]
    title = ("Notifikasi Pelanggan Mati dan Pulih" if offs and back else "Notifikasi Pelanggan Mati" if offs
             else "Notifikasi Perangkat Terputus" if devs else "Notifikasi Pemulihan" if back_off and back_dev
             else "Notifikasi Perangkat Pulih" if back_dev else "Notifikasi Pelanggan Pulih")
    out = ["%s *%s*" % ("\U0001f6a8" if (offs or devs) else "\u2705", title), "\U0001f552 %s WIB" % _wib().strftime("%H:%M"), _LINE]
    for k in devs:
        out += ["", k["line"]]
    if len(offs) >= _NOTIFY_MASS:
        los = sum(1 for k in offs if "LOS" in k["line"])
        pwr = sum(1 for k in offs if "mati listrik" in k["line"])
        out += ["", "\u26a0\ufe0f *%d pelanggan offline bersamaan*" % len(offs),
                "Kemungkinan gangguan bersama (OLT/PON/uplink/listrik)"]
        if los:
            out.append("\U0001f526 %d di antaranya LOS (sinyal optik hilang)" % los)
        if pwr:
            out.append("\U0001f50c %d di antaranya mati listrik / ONT dimatikan" % pwr)
        out += ["", "\U0001f465 " + ", ".join(k["name"] for k in offs[:8]) + (" \u2026" if len(offs) > 8 else "")]
    else:
        for k in offs[:10]:
            out += [""] + _off_block(k)
    for k in back[:10]:
        dev = k.get("kind") != "off"
        out += ["", "\u2705 *%s* sudah *pulih* (%s)" % (k.get("name") or "Pelanggan", "terhubung kembali" if dev else "perbaikan selesai")]
        if k.get("age"):
            out.append("\u23f1\ufe0f Sempat %s %s" % ("terputus" if dev else "offline", _dur(k["age"])))
        if k.get("ev"):
            out += ["", "\U0001f50e *Verifikasi langsung* \u00b7 %s WIB" % _hms(k.get("vt") or k.get("evt"))] + list(k["ev"])
    return "\n".join(out) + "\n\n\U0001f4a1 Ketik *alert* atau *cek (nama pelanggan)* untuk detail.\n\u2139\ufe0f Data diambil langsung pukul " + _hms() + " WIB. Dugaan penyebab dibuat dari data, bukan hasil cek di lokasi." + _TAG_NOTIF


def _notify_cycle():
    st = _nload()
    if not st.get("enabled"):
        return
    now = time.time()
    known = st.setdefault("known", {})
    st["last_check"] = now
    try:
        conds = _collect()
        st["noc_fail"] = 0
    except NocError:
        st["noc_fail"] = st.get("noc_fail", 0) + 1
        conds = None
        if st["noc_fail"] >= 3:  # NOC mati: baru diumumkan setelah 3 pemeriksaan gagal berturut-turut
            known["noc"] = dict(known.get("noc") or {"first": now, "notified": False}, kind="dev", age=0, seen=st["noc_fail"], name="NOC",
                                line="\U0001f50c *Server NOC tidak terjangkau* (%d pemeriksaan gagal)" % st["noc_fail"])
    back = []
    if conds is not None:
        for key, (kind, line, age, name, *ref) in conds.items():
            k = known.setdefault(key, {"first": now, "seen": 0, "notified": False})
            k.update(seen=k["seen"] + 1, line=line, kind=kind, age=age, name=name, ref=ref[0] if ref else None)
        for key in [x for x in known if x not in conds]:
            k = known.pop(key)
            if k.get("notified"):
                back.append(k if key != "noc" else {"name": "Server NOC"})
    if st.pop("baseline_pending", False):  # baru dihidupkan: kondisi yang sudah berlangsung tidak diumumkan
        for k in known.values():
            k["notified"] = True
        back = []
        st["pb"] = []
    for k in back[:3]:
        if k.get("kind") == "off" and k.get("ref"):
            k["ev"] = _verify(None, k)[1]  # bukti bahwa sudah normal: sesi PPPoE aktif, ONU/modem online
    pb = st.setdefault("pb", [])  # kabar pulih yang belum terkirim (WhatsApp putus): dicoba lagi sampai berhasil
    pb.extend({"kind": k.get("kind") or "dev", "name": k.get("name"), "age": k.get("age"), "ev": k.get("ev"), "evt": k.get("vt")} for k in back)
    del pb[:-20]
    back = pb
    budget = _NOTIFY_VERIFY_MAX  # batas verifikasi langsung per pemeriksaan (jaga beban router/OLT/GenieACS)
    for key, k in known.items():
        if k.get("notified") or k["kind"] != "off" or budget <= 0:
            continue
        budget -= 1
        k["confirmed"], k["ev"] = _verify(key, k)
        k["why"] = _cause_from(k, _pon_off(k))
        cid = (k.get("ref") or {}).get("cid")
        if k["confirmed"] and now - st.setdefault("cool", {}).get(cid, 0) < _NOTIFY_COOLDOWN:
            k["notified"] = True  # pelanggan ini baru saja diumumkan (sering kedip): tidak diulang
    pend = [k for k in known.values() if not k.get("notified") and ((k["kind"] == "off" and k.get("confirmed")) or (k["kind"] == "dev" and k["seen"] >= 3))]
    if pend or back:
        sent = [t for t in st.get("sent", []) if t > now - 3600]
        phones = _recipients()
        if phones:
            ok = sum(1 for p in phones if _wa_send(_chat_of(p), _compose(pend, back)))
            try:  # salinan Telegram: juga jalan bila WhatsApp sedang putus
                ok += bool(_tg_mirror(pend, back))
            except Exception:
                _nlog.warning("salinan notifikasi ke Telegram gagal", exc_info=True)
            if ok:
                for k in pend:
                    k["notified"] = True
                    if (k.get("ref") or {}).get("cid"):
                        st.setdefault("cool", {})[k["ref"]["cid"]] = now
                sent.append(now)
                del pb[:]
            else:
                _nlog.warning("notifikasi gagal terkirim ke semua penerima; dicoba lagi pemeriksaan berikutnya")
        st["sent"] = sent
    _nsave(st)


def _bridge_state():
    """Status bridge WhatsApp ('connected' = tersambung ke WhatsApp). Gateway sendiri tidak menyadari bila bridge putus diam-diam."""
    try:
        with urllib.request.urlopen("http://127.0.0.1:%s/health" % _env("WHATSAPP_BRIDGE_PORT", "3000"), timeout=3) as r:
            return str(json.load(r).get("status") or "tidak diketahui")
    except (urllib.error.URLError, TimeoutError, OSError, ValueError):
        return "mati"


_WATCH_FILE = "/opt/data/noc_watch.json"
_BRIDGE_DOWN_S, _BRIDGE_RESTART_GAP, _BRIDGE_RESTART_MAX = 60, 600, 3


def _wload():
    try:
        return json.load(open(_WATCH_FILE))
    except (OSError, ValueError):
        return {}


def _wsave(w):
    with open(_WATCH_FILE, "w") as f:
        json.dump(w, f)


def _tg_alert(text):
    """Peringatan operator lewat Telegram (WhatsApp sendiri sedang putus). Aktif bila NOC_ALERT_TELEGRAM_CHAT diisi."""
    chat, token = _env("NOC_ALERT_TELEGRAM_CHAT"), _env("TELEGRAM_BOT_TOKEN")
    if not chat or not token:
        return False
    req = urllib.request.Request("https://api.telegram.org/bot%s/sendMessage" % token,
                                 data=json.dumps({"chat_id": chat, "text": text}).encode(), headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=8) as r:
            return r.status == 200
    except (urllib.error.URLError, TimeoutError, OSError):
        return False


def _watchdog():
    """Bridge tidak 'connected' >= 1 menit: kabari lewat Telegram dan restart gateway (bridge baru ikut membaca versi
    WhatsApp terbaru). Restart maks 3 kali per jam, jarak >= 10 menit, tidak saat model sedang menjawab.
    Status disimpan di berkas karena restart mengosongkan memori. Pulih: kabar 'tersambung kembali'."""
    if _env("WHATSAPP_ENABLED", "true").lower() in ("0", "false", "no", ""):
        return
    st, now, w = _bridge_state(), time.time(), _wload()
    if st == "connected":
        if w.get("alerted"):
            gap = _dur(now - w.get("since", now))
            _tg_alert("\u2705 WhatsApp bot tersambung kembali (sempat terputus %s)." % gap)
            if _nload().get("enabled"):  # selama putus kabar tertahan: kirim posisi terkini supaya tidak ada yang terlewat
                msg = "\U0001f4e1 *Status terkini NOC*\n\U0001f552 WhatsApp bot sempat terputus %s, ini posisi terbaru:\n%s\n\n%s" % (
                    gap, _LINE, _safe(_ringkas, False)(""))
                for ph in _recipients():
                    _wa_send(_chat_of(ph), msg + _TAG_NOC)
        if w.get("since") or w.get("alerted"):
            _wsave({"restarts": [t for t in w.get("restarts", []) if t > now - 3600]})
        return
    if not w.get("since"):
        w["since"] = now
    down = now - w["since"]
    if down < _BRIDGE_DOWN_S:
        _wsave(w)
        return
    if not w.get("alerted") and _tg_alert("\u26a0\ufe0f WhatsApp bot TERPUTUS sejak %s WIB (status bridge: %s). "
                                         "Balasan dan notifikasi tertahan. Mencoba pulih otomatis." % (
                                             datetime.fromtimestamp(w["since"], timezone.utc).astimezone(timezone(timedelta(hours=7))).strftime("%H:%M"), st)):
        w["alerted"] = True
    rs = [t for t in w.get("restarts", []) if t > now - 3600]
    w["restarts"] = rs
    if len(rs) >= _BRIDGE_RESTART_MAX or (rs and now - rs[-1] < _BRIDGE_RESTART_GAP):
        _wsave(w)
        return
    try:
        if int(json.load(open("/opt/data/gateway_state.json")).get("active_agents") or 0) > 0:
            _wsave(w)
            return
    except (OSError, ValueError, TypeError):
        pass
    _nlog.error("bridge WhatsApp tidak tersambung %d dtk (status: %s); gateway direstart agar tersambung ulang", down, st)
    w["restarts"] = rs + [now]
    _wsave(w)
    import signal
    os.kill(os.getpid(), signal.SIGTERM)  # s6 menyalakan gateway lagi otomatis


_NETWATCH_FILE = "/opt/data/noc_netwatch.json"
_NETWATCH_AFTER_S = 60


def _noc_up():
    try:
        with urllib.request.urlopen("%s/api/health" % (_env("NOC_API_URL") or "http://10.0.6.1:3000").rstrip("/"), timeout=4) as r:
            return r.status == 200
    except (urllib.error.URLError, TimeoutError, OSError):
        return False


def _net_up():
    import socket
    for host in ("1.1.1.1", "8.8.8.8"):
        try:
            socket.create_connection((host, 443), 3).close()
            return True
        except OSError:
            pass
    return False


def _netwatch():
    """Server aplikasi NOC atau internet server bot putus >= 1 menit: kabari lewat Telegram, lalu kabar pulih.
    Bila internet yang putus, kabar menunggu sampai internet kembali (lalu terkirim lengkap dengan lama putusnya)."""
    now = time.time()
    try:
        w = json.load(open(_NETWATCH_FILE))
    except (OSError, ValueError):
        w = {}
    items = (("noc", _noc_up(), "\U0001f50c Server aplikasi NOC TIDAK TERJANGKAU sejak %s WIB. Data pelanggan, perintah, dan notifikasi bot "
                                  "berhenti sampai pulih.", "\u2705 Server aplikasi NOC terjangkau kembali (terputus %s)."),
             ("net", _net_up(), "\U0001f310 Internet server bot TERPUTUS sejak %s WIB. WhatsApp bot dan data tidak bisa diambil sampai pulih.",
              "\u2705 Internet server bot pulih (terputus %s)."))
    for key, ok, down_text, up_text in items:
        t = w.get(key)
        if ok:
            if t and t.get("alerted"):
                _tg_alert(up_text % _dur(now - t["since"]))
            w.pop(key, None)
            continue
        if not t:
            t = w[key] = {"since": now}
        if not t.get("alerted") and now - t["since"] >= _NETWATCH_AFTER_S:
            hhmm = datetime.fromtimestamp(t["since"], timezone.utc).astimezone(timezone(timedelta(hours=7))).strftime("%H:%M")
            if _tg_alert(down_text % hhmm):
                t["alerted"] = True
    with open(_NETWATCH_FILE, "w") as f:
        json.dump(w, f)


def _warm():
    """Isi cache data yang dipakai hampir semua jawaban, supaya pesan pertama langsung cepat."""
    for name in ("customers", "runsnet-customers", "runsnet-invoices", "olt-pon-ports"):
        _dataset(name)
    _onus()


def _notify_loop():
    time.sleep(90)  # beri waktu bridge WhatsApp tersambung setelah startup
    while True:
        try:
            _watchdog()
        except Exception:
            _nlog.warning("pemantau bridge gagal", exc_info=True)
        try:
            _netwatch()
        except Exception:
            _nlog.warning("pemantau server/internet gagal", exc_info=True)
        try:
            _warm()
        except Exception:
            _nlog.warning("pemanasan cache gagal", exc_info=True)
        try:
            _notify_cycle()
        except Exception:
            _nlog.exception("pemeriksaan notifikasi gagal")
        try:
            _group_cycle()
        except Exception:
            _nlog.exception("pemeriksaan notifikasi grup gagal")
        try:
            _tg_install()
        except Exception:
            _nlog.warning("pemasangan menu Telegram gagal", exc_info=True)
        try:
            _tg_live_tick()
        except Exception:
            _nlog.warning("panel Telegram langsung gagal", exc_info=True)
        time.sleep(_NOTIFY_EVERY)


def _start_notifier():
    """Hanya di proses gateway, dan hanya satu salinan (kunci berkas)."""
    if "gateway" not in sys.argv:
        return
    try:
        import fcntl
        fd = os.open(_NOTIFY_LOCK, os.O_CREAT | os.O_RDWR)
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except (ImportError, OSError):
        return
    globals()["_lockfd"] = fd
    threading.Thread(target=_notify_loop, name="noc-notify", daemon=True).start()
    _nlog.warning("noc-notify: pemantau notifikasi dimulai (aktif hanya bila /notifikasi hidup)")


def _notifikasi(arg):
    st = _nload()
    a = arg.lower().strip()
    ph = _recipients()
    who = ", ".join("…" + p[-4:] for p in ph) or "(belum ada)"
    if a in ("hidup", "aktif", "on"):
        st.update(enabled=True, baseline_pending=True, known={}, noc_fail=0)
        _nsave(st)
        return ("\U0001f514 *Notifikasi hidup*\n• Kondisi yang sedang berlangsung sekarang tidak diumumkan, hanya kejadian baru\n"
                "• Real-time: dicek tiap %d dtk; offline diumumkan segera setelah *dikonfirmasi langsung* ke MikroTik, OLT, dan GenieACS (minimal 2 sumber sepakat)\n"
                "• Pelanggan yang sama tidak diumumkan ulang dalam 30 menit (anti kedip)\n"
                "• Tanpa batas jumlah: setiap gangguan yang terverifikasi diumumkan; kejadian bersamaan digabung\n• Penerima: %s" % (_NOTIFY_EVERY, who))
    if a in ("mati", "off", "nonaktif"):
        st["enabled"] = False
        _nsave(st)
        return "\U0001f515 *Notifikasi mati*. Tidak ada pesan otomatis yang dikirim."
    if a == "cek":
        conds = _collect()
        out = ["\U0001f50e *Pratinjau notifikasi* _(tidak ada yang dikirim)_", _LINE]
        for key, (kind, line, age, name, *ref) in list(conds.items())[:6]:
            out.append(line)
            if kind == "off":
                ok, ev = _verify(key, {"ref": ref[0] if ref else None, "seen": 1})
                out += ["    \U0001f50e Verifikasi langsung:"] + ["       " + e for e in ev]
                out.append("    " + ("\u2705 *akan diumumkan* (terkonfirmasi)" if ok else "\u23f3 belum terkonfirmasi, menunggu"))
        return "\n".join(out if conds else out + ["✅ Tidak ada gangguan koneksi saat ini"])
    if a == "uji":
        chat = _chats.get("/notifikasi uji")
        if not chat:
            return "Tidak bisa menentukan chat untuk uji."
        ok = _wa_send(chat, "\U0001f9ea *Uji notifikasi NOC*\n" + _LINE + "\nIni hanya contoh, bukan gangguan sungguhan. Dikirim ke chat ini saja." + _TAG_NOTIF)
        return "✅ Uji terkirim ke chat ini." if ok else "❌ Uji gagal terkirim (bridge WhatsApp tidak merespons)."
    last = _age(datetime.fromtimestamp(st["last_check"], timezone.utc).isoformat()) if st.get("last_check") else "belum pernah"
    sent = len([t for t in st.get("sent", []) if t > time.time() - 3600])
    return "\n".join([
        "%s *Notifikasi %s*" % ("\U0001f514" if st.get("enabled") else "\U0001f515", "HIDUP" if st.get("enabled") else "MATI"), _LINE,
        "\U0001f465 Penerima: %s" % who, "\U0001f50e Pemeriksaan terakhir: %s (tiap %d dtk)" % (last, _NOTIFY_EVERY),
        "\U0001f4ca Dipantau: %d kondisi · terkirim 1 jam terakhir: %d (tanpa batas, hanya yang terverifikasi)" % (len(st.get("known", {})), sent), "",
        "*/notifikasi hidup* · *mati* · *cek* (pratinjau) · *uji* (kirim contoh ke chat ini saja)"])


# ---- grup & komunitas pelanggan: kirim manual (langsung) dan pemberitahuan otomatis TERVERIFIKASI ----
# Hanya nomor penerima terdaftar (3 nomor) yang boleh mengatur/mengirim. Grup harus didaftarkan dulu (tidak ada kirim ke grup
# sembarang). Isi pesan ke grup TIDAK memuat nama/PPPoE/redaman pelanggan (dibaca banyak orang). Otomatis hanya bila gangguan
# terverifikasi lintas sumber (data OLT segar + sesi PPPoE MikroTik sepakat, bertahan >= 2 menit); manual langsung terkirim.
_GROUPS_FILE = "/opt/data/noc_groups.json"
_GROUP_MAX_PER_HOUR, _GROUP_GAP_S, _GROUP_TRIES = 30, 2, 5  # 30/jam = pengaman bila data rusak, bukan pembatas gangguan nyata
_INC_MIN_ONU, _INC_MIN_S, _INC_SEEN, _INC_CLEAR, _INC_FRESH_S = 3, 120, 4, 3, 300
_SERVER_MIN, _SERVER_PCT = 10, 40
_GTPL = {"pemeliharaan": ("\U0001f6e0️", "Informasi Pemeliharaan Jaringan", "Selama pekerjaan berlangsung koneksi bisa terputus sementara. Terima kasih atas pengertiannya."),
        "info": ("\U0001f4e2", "Informasi dari Tim NOC", "")}


_quoted = {}  # perintah /kirim -> (teks pesan yang di-reply, apakah pesan bot sendiri, waktu); diisi hook saat pengguna me-reply
_ALIAS = {"open": "gangguan", "close": "pulih", "selesai": "pulih"}
_KIRIM_TPL = set(_GTPL) | {"gangguan", "pulih"}
_SIGN = "PT. Net Synergy Inovate"  # penutup surat ke pelanggan
_HARI_ID = ("Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu", "Minggu")
_BULAN_ID = ("Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember")
_LBL = ("judul", "down", "up", "problem", "impact", "rc", "status")


def _tgl_wib(ts):
    d = datetime.fromtimestamp(ts, timezone.utc).astimezone(timezone(timedelta(hours=7)))
    return "%s, %d %s %d (%s WIB)" % (_HARI_ID[d.weekday()], d.day, _BULAN_ID[d.month - 1], d.year, d.strftime("%H:%M"))


def _notif(close, judul, problem, impact=None, rc=None, down=None, up=None, status=None):
    """Surat pemberitahuan ke pelanggan (gangguan / pulih), rapi untuk layar HP: ikon + label tebal, tanpa kolom spasi.
    Judul memakai bahasa biasa dan menyebut jenis gangguannya."""
    now = time.time()
    jenis = re.sub(r"^gangguan\s+", "", (judul or "").strip(), flags=re.I)
    if close:
        title, intro = "✅ *Internet Sudah Normal Kembali%s*", "Sehubungan gangguan pada layanan kami sebelumnya, dengan ini kami informasikan bahwa layanan telah *pulih*:"
    else:
        title, intro = "\U0001f6a8 *Gangguan Internet%s*", "Sehubungan telah terjadi gangguan pada layanan kami dengan keterangan sebagai berikut:"
    rows = [
        ("\U0001f550", "Down time", down or (_tgl_wib(now) if not close else "-")),
        ("\U0001f551", "Up time", up or (_tgl_wib(now) if close else "_menunggu pemulihan_")),
        ("\U0001f527", "Problem", problem),
        ("\U0001f4f5" if not close else "\U0001f4f6", "Impact", impact or ("Internet sudah dapat digunakan kembali" if close else "Internet tidak bisa digunakan")),
        ("\U0001f50d", "RC", rc or ("Gangguan telah selesai ditangani" if close else "Link dalam proses penelusuran gangguan oleh team terkait")),
        ("\U0001f7e2" if close else "\U0001f534", "Status", "*%s*" % (status or ("UP" if close else "DOWN")).upper()),
    ]
    end = ("Terimakasih atas kesabaran Bapak/Ibu. Bila masih ada kendala, silakan hubungi admin kami. \U0001f64f"
           if close else "Mohon maaf atas ketidaknyamanan Bapak/Ibu yang mengakibatkan terganggunya kegiatan operasional di perusahaan Bapak/Ibu. "
                         "\U0001f64f\nKami akan mengabari kembali setelah layanan pulih.")
    return "\n".join([title % (": " + jenis if jenis else ""), _LINE, "\U0001f44b Pelanggan Yth.",
                      "Terimakasih atas kepercayaan Anda menggunakan layanan kami. " + intro, ""]
                     + ["%s *%s:* %s" % r for r in rows]
                     + ["", _LINE, end, "", "Demikian kami sampaikan, atas perhatian dan kerjasamanya kami ucapkan terimakasih.",
                        "", "\U0001f91d Salam Hangat,", "*%s*" % _SIGN])


def _notif_fields(text, close, quote=""):
    """'judul | problem | impact: ... | rc: ... | down: ... | up: ... | status: ...' -> surat. Bagian tanpa label: yang pertama judul
    (bila ada >= 2 bagian), berikutnya problem. -> (pesan, galat)."""
    f, free = {}, []
    for seg in (x.strip() for x in text.split("|") if x.strip()):
        k, sep, v = seg.partition(":")
        if sep and k.strip().lower() in _LBL:
            f[k.strip().lower()] = v.strip()
        else:
            free.append(seg)
    if quote and "problem" not in f:  # reply: pesan yang di-reply menjadi problem; teks bebas pertama = judul
        if free and "judul" not in f:
            f["judul"] = free.pop(0)
        f["problem"] = " ".join(quote.split())
    if free and "judul" not in f and len(free) >= 2:
        f["judul"] = free.pop(0)
    if free:
        f.setdefault("problem", free[0])
    if not f.get("problem"):
        return None, ("Tulis problem-nya. Contoh: */kirim semua gangguan Kabel Utama | Kabel utama loss, posisi pasti di (lokasi) | rc: sedang ditelusuri*"
                      if not close else "Tulis problem-nya. Contoh: */kirim semua pulih Kabel Utama | Kabel utama sudah tersambung | down: Kamis, 26 November 2026 (11:40 WIB)*")
    if not close:
        f.setdefault("down", _tgl_wib(time.time()))  # tercatat supaya surat pulih memakai waktu down yang sama
    return f, None


def _notif_from(close, f):
    return _notif(close, f.get("judul"), f["problem"], f.get("impact"), f.get("rc"), f.get("down"), f.get("up"), f.get("status"))


def _notif_args(text, close, quote=""):
    f, err = _notif_fields(text, close, quote)
    return (None, err) if err else (_notif_from(close, f), None)


def _dm_bold(t):
    """Balasan DM lewat Hermes mengubah *tebal* menjadi miring; **tebal** tetap tebal."""
    return re.sub(r"(?<!\*)\*([^*\n]+)\*(?!\*)", r"**\1**", t)


_INTENT_PULIH = re.compile(r"^(?:ya |ok |oke |sip )?(?:sudah |udah |telah |sdh )?(?:pulih|normal|beres|selesai|teratasi|up)\b[\s,.!:-]*(?:kembali\b[\s,.!:-]*)?(.*)$", re.I | re.S)
_INTENT_UPDATE = re.compile(r"^(?:update|kabar terbaru|info terbaru|perbarui|pembaruan)\b[\s,.!:-]*(.*)$", re.I | re.S)


def _reply_intent(text):
    """Jawaban singkat yang di-reply ke surat gangguan: 'sudah pulih [keterangan]' atau 'update <isi>'. -> (jenis, keterangan) atau None."""
    t = " ".join(str(text).split())
    if not t or len(t) > 300 or t.startswith("/") or t.endswith("?"):
        return None
    m = _INTENT_PULIH.match(t)
    if m:
        return "pulih", m.group(1).strip()
    m = _INTENT_UPDATE.match(t)
    return ("update", m.group(1).strip()) if m else None


def _parse_letter(q):
    """Baca isi surat gangguan dari teks pesan yang di-reply (surat itu sendiri atau pesan 'Notifikasi terkirim'-nya).
    Tahan terhadap *tebal* maupun _miring_ pada label. -> dict atau {} bila bukan surat."""
    def fld(name):
        m = re.search(name + r"[:\s]*[*_]{0,2}:?[*_]{0,2}[ \t]*([^\n]+)", q)
        return m.group(1).strip() if m else None
    if not re.search(r"Gangguan Internet|Problem[*_]*\s*:", q):
        return {}
    t = re.search(r"Gangguan Internet(?::[ \t]*([^*_\n]+))?", q)
    g = re.search(r"Ke \d+ grup:[ \t]*([^\n]+)", q)
    return {"judul": (t.group(1).strip() if t and t.group(1) else None), "problem": fld(r"Problem"), "down": fld(r"Down time"),
            "groups": [x.strip() for x in g.group(1).split(",")] if g else []}


def _kirim_follow(kind, quote, extra):
    """Surat susulan (pulih/pembaruan) ke grup yang sama. Surat dikenali dari catatan kirim (log) atau, bila tidak ada
    (mis. dikirim sebelum catatan ada), dibaca langsung dari pesan yang di-reply."""
    g = _gload()
    reg = g.get("groups") or {}
    log = g.setdefault("log", [])
    qn = " ".join(str(quote).split())
    if re.search(r"Internet Sudah Normal Kembali", qn):
        return "Pesan itu sudah surat *pulih*. Reply surat gangguannya untuk mengabari pulih atau update."
    hit = next((e for e in reversed(log) if (e.get("f") or {}).get("problem") and e.get("tpl") == "gangguan"
                and " ".join(str(e["f"]["problem"]).split()) in qn), None)
    if hit and not hit.get("open"):
        return "Gangguan itu sudah pernah dikabari *pulih*. Bila ada gangguan baru, kirim surat gangguan baru."
    if hit:
        f, jids = dict(hit["f"]), [j for j in hit.get("jids", []) if j in reg]
    else:  # tidak ada di catatan: baca dari isi pesan yang di-reply
        pl = _parse_letter(str(quote))
        if not pl.get("problem"):
            return ("Saya belum menemukan surat gangguan di pesan itu. Reply *surat gangguannya* (atau pesan *Notifikasi terkirim*-nya), "
                    "lalu tulis *sudah pulih* atau *update (isi)*.")
        f = {k: pl.get(k) for k in ("judul", "problem", "down")}
        want = {n.lower() for n in pl["groups"]}
        jids = [j for j, v in reg.items() if v["name"].lower() in want]
        if not jids:
            return ("Surat gangguan dikenali (*%s*) tetapi grup tujuannya tidak terbaca dari pesan itu. Reply pesan *Notifikasi terkirim*-nya, "
                    "atau kirim manual dengan */kirim (grup) pulih ...*" % f["problem"][:60])
        hit = {"t": time.time(), "by": "reply", "to": [reg[j]["name"] for j in jids], "jids": jids, "tpl": "gangguan", "f": f, "open": True,
               "text": f["problem"][:120]}
        log.append(hit)
        del log[:-30]
    if not jids:
        return "Grup tujuan gangguan itu sudah tidak ada di daftar. Kirim manual dengan */kirim*."
    if kind == "update":
        if not extra:
            return "Tulis isi pembaruannya. Contoh: *update teknisi sudah di lokasi*"
        f["rc"] = extra
        msg = _notif_from(False, f)
    else:
        msg = _notif_from(True, {"judul": f.get("judul"), "problem": f["problem"], "down": f.get("down"), "up": _tgl_wib(time.time()), "rc": extra or None})
    ok, bad = _g_send(jids, reg, msg)
    if ok:
        if kind == "update":
            hit["f"]["rc"] = extra
        else:
            hit["open"] = False
    _gsave(g)
    names = [reg[j]["name"] for j in ok]
    out = ["%s *Notifikasi %s*" % ("✅" if ok else "❌", ("pulih" if kind == "pulih" else "pembaruan") + (" terkirim" if ok else " GAGAL terkirim"))]
    out += ["\U0001f465 Ke %d grup: %s" % (len(names), ", ".join(names))] if names else []
    out += ["⚠️ %s: %s" % b for b in bad]
    return "\n".join(out + ([] if not ok else ["", "\U0001f4dd *Isi pesan:*", _dm_bold(msg)]))


# ---- reply ke PESAN APA PUN: jawaban singkat dijalankan terhadap pelanggan/PON yang disebut di pesan itu ----
_ctxmsg = {}  # id -> teks jawaban (mis. pertanyaan "pelanggan yang mana?"), diambil perintah /konteks


_CAUSE_WORDS = {"penyebab", "penyebabnya", "kenapa", "mengapa", "sebab", "sebabnya", "alasan", "alasannya"}


def _cause_from(k, same_pon=0):
    """Kesimpulan penyebab dari hasil verifikasi 3 sumber (MikroTik, OLT, GenieACS). Aturan tetap, bukan model; None = belum bisa disimpulkan."""
    st = k.get("_st") or {}
    mt, olt, cpe, rx = st.get("mt"), st.get("olt"), st.get("cpe"), k.get("_rx")
    if mt is False:
        return "\U0001f7e2 Sesi PPPoE sudah aktif lagi di MikroTik (pelanggan sudah online)"
    if mt is None or olt is None:
        return None
    if olt:
        base = ("\U0001f526 ONU tidak mengirim sinyal ke OLT: kabel/fiber putus atau modem/ONU mati listrik" if rx is None else
                "\U0001f526 ONU offline di OLT (Rx terakhir %s dBm): kabel/fiber putus atau modem/ONU mati listrik" % rx)
        return base + (" · %d ONU lain di PON yang sama juga offline: kemungkinan gangguan jalur bersama" % same_pon if same_pon >= 2 else "")
    if cpe:
        return "\U0001f4e1 ONU hidup di OLT tetapi modem offline dan PPPoE putus: periksa modem/router pelanggan (mati, lepas dari ONU, atau restart)"
    if cpe is None:
        return "\U0001f4e1 ONU hidup di OLT tetapi tidak ada sesi PPPoE (modem tidak terdaftar di GenieACS): periksa modem/router pelanggan atau akun PPPoE"
    return "\U0001f510 ONU dan modem hidup tetapi sesi PPPoE tidak terbentuk: periksa akun PPPoE (password), status isolir, atau pengaturan WAN modem"


def _pon_off(k):
    """ONU lain yang offline di PON yang sama dengan pelanggan ini."""
    p = k.get("_pon")
    if not p:
        return 0
    try:
        n = sum(1 for x in _onus() if [_f(x, "oltId"), _f(x, "ponIndex")] == list(p) and _f(x, "status") != "online")
    except NocError:
        return 0
    return max(0, n - (1 if (k.get("_st") or {}).get("olt") else 0))


def _penyebab(arg):
    """Penyebab pelanggan offline, dikonfirmasi LANGSUNG ke MikroTik, OLT, dan GenieACS lalu disimpulkan dengan aturan tetap."""
    c, msg = _one(arg)
    if not c:
        return msg
    rid = next((_f(a, "routerId", "router_id") for a in _alerts_of(c) if _f(a, "status") == "active" and _f(a, "type") == "offline"), None)
    k = {"ref": {"cid": _f(c, "id"), "rid": rid}, "seen": 1}
    _, lines = _verify(None, k)
    why = _cause_from(k, _pon_off(k))
    out = ["\U0001f50d *Penyebab %s*" % _f(c, "name"), _LINE, "", "\U0001f50e *Verifikasi langsung*"] + lines
    out += ["", "\U0001f3af *Dugaan penyebab:* " + (why or "belum bisa disimpulkan (ada sumber yang belum menjawab); ulangi sebentar lagi")]
    extra = _quick(c)
    if extra:
        out += ["", "\U0001f4cc *Catatan dari data aplikasi*"] + extra
    out += ["", "\U0001f916 Butuh analisa lebih dalam? Tulis *Hermes (pertanyaan Anda)* agar dijawab model."]
    return "\n".join(out)


def _quote_customers(quote):
    """Pelanggan yang namanya/PPPoE-nya disebut di teks pesan yang di-reply, urut kemunculan."""
    ql = " ".join(str(quote).lower().split())
    hits, seen = [], set()
    for c in _dataset("customers"):
        for key in (_f(c, "name"), _pppoe(c)):
            k = " ".join(str(key or "").lower().split())
            if len(k) >= 4 and k in ql and _f(c, "id") not in seen:
                seen.add(_f(c, "id"))
                hits.append((ql.index(k), c))
                break
    return [c for _, c in sorted(hits, key=lambda x: x[0])]


def _reply_cmd(text, quote):
    """Jawaban singkat (<= 4 kata) yang di-reply ke pesan apa pun: 'cek', 'redaman', 'wifi', 'ping', 'riwayat', 'sudah online belum?', ...
    Subjek (pelanggan / PON) diambil dari isi pesan yang di-reply, maksudnya diurai mesin bahasa biasa (_natural_cust).
    -> perintah ('/optik marsam01') atau None (bukan urusan NOC: biarkan model menjawab dengan kutipannya)."""
    t = _norm(text).strip("?!. ")
    words = t.split()
    cause = bool(set(words) & _CAUSE_WORDS)
    if not t or len(words) > (8 if cause else 4) or t.startswith("/"):
        return None
    cs = _quote_customers(quote)
    if cause and cs:  # "cek di mikrotik apa penyebabnya?" -> penyebab terverifikasi tiap pelanggan di pesan itu (maks 4)
        names = [_pppoe(c) or _f(c, "name") for c in cs[:4]]
        return "/penyebab " + names[0] if len(names) == 1 else "/multi\n" + "\n".join("/penyebab " + n for n in names)
    if cs:
        first = _natural_cust("%s %s" % (t, _pppoe(cs[0]) or _f(cs[0], "name")))
        if first and len(cs) > 1:
            _ctxmsg["x"] = ("\U0001f4cb *Pesan itu memuat %d pelanggan:*\n%s\n\nTulis nama yang dimaksud, mis. *%s %s*." % (
                len(cs), "\n".join("• %s" % _f(c, "name") for c in cs[:8]), t.split()[0], _f(cs[0], "name")))
            return "/konteks x"
        return first
    pon = re.search(r"\bpon\s*(\d{1,2})\b", str(quote), re.I)
    return _natural_cust("%s pon %s" % (t, pon.group(1))) if pon else None


def _konteks(arg):
    return _ctxmsg.pop(arg.strip(), "Konteks sudah kedaluwarsa.")


def _strip_filler(body):
    """Buang kata pengisi di depan ('kirim notifikasi ke grup ...'), isi pesan tetap utuh (huruf asli)."""
    while True:
        parts = body.split(None, 1)
        if len(parts) == 2 and parts[0].lower() in ("notifikasi", "notif", "pesan", "ke", "grup", "grub"):
            body = parts[1]
        else:
            return body


def _gload():
    try:
        return json.load(open(_GROUPS_FILE))
    except (OSError, ValueError):
        return {}


def _gsave(g):
    tmp = _GROUPS_FILE + ".tmp"
    with open(tmp, "w") as f:
        json.dump(g, f)
    os.replace(tmp, _GROUPS_FILE)


def _bridge_groups():
    """Grup/komunitas tempat bot berada (dari bridge), cache 60 dtk. None bila bridge tidak menjawab."""
    hit = _cache.get("_grp")
    if hit and time.time() - hit[0] < 60:
        return hit[1]
    try:
        with urllib.request.urlopen("http://127.0.0.1:%s/groups" % _env("WHATSAPP_BRIDGE_PORT", "3000"), timeout=15) as r:
            rows = json.load(r)
    except (urllib.error.URLError, TimeoutError, OSError, ValueError):
        return None
    _cache["_grp"] = (time.time(), rows)
    return rows


def _operator(key):
    """Pengirim perintah adalah salah satu nomor penerima terdaftar (nomor tak terpetakan = ditolak)."""
    who = _phone(_senders.get(key))
    return len(who) >= 8 and any(who.endswith(r) or r.endswith(who) for r in _recipients())


def _line_txt(ln):
    if ln.get("manual"):
        return "manual saja"
    bits = (["OLT " + ln["olt"]] if ln.get("olt") else []) + (["PON %s" % ln["pon"]] if ln.get("pon") is not None else [])
    return " ".join(bits) or "semua jalur"


def _peel_line(s):
    """Ambil penentu jalur dari ujung teks: 'semua' | 'manual' | 'olt X' | 'pon N'. -> (nama, jalur atau None)."""
    toks, ln = s.split(), None
    while toks:
        if len(toks) >= 2 and toks[-2].lower() == "pon" and toks[-1].isdigit() and "pon" not in (ln or {}):
            ln = dict(ln or {}, pon=int(toks[-1]))
            del toks[-2:]
        elif len(toks) >= 2 and toks[-2].lower() == "olt" and "olt" not in (ln or {}):
            ln = dict(ln or {}, olt=toks[-1].lower())
            del toks[-2:]
        elif toks[-1].lower() in ("semua", "manual"):
            ln = {"manual": 1} if toks[-1].lower() == "manual" else (ln or {})
            toks.pop()
            break
        else:
            break
    return " ".join(toks), ln


def _g_hits(ln, olt, pon):
    """Apakah grup berjalur `ln` terkena gangguan di OLT `olt` (nama) / PON `pon` (None = tingkat OLT atau server)."""
    if ln.get("manual"):
        return False
    if ln.get("olt") and ln["olt"] not in str(olt or "").lower():
        return False
    return ln.get("pon") is None or pon is None or ln["pon"] == pon


def _g_pick(reg, q):
    """Cari grup terdaftar dari nomor urut atau potongan nama. -> (daftar jid, pesan_galat)."""
    keys = list(reg)
    q = q.strip()
    if q.isdigit():
        return ([keys[int(q) - 1]], None) if 0 < int(q) <= len(keys) else ([], "Nomor %s tidak ada. Ketik */grup* untuk daftar." % q)
    hit = [k for k in keys if q.lower() in reg[k]["name"].lower()]
    if len(hit) == 1:
        return hit, None
    if not hit:
        return [], "Tidak ada grup terdaftar bernama “%s”. Ketik */grup* untuk daftar." % q
    return [], "Ada %d grup cocok (%s). Tulis nama lebih lengkap atau nomornya." % (len(hit), ", ".join(reg[k]["name"] for k in hit))


def _pub(tpl, text):
    """Pesan untuk grup: judul, jam, isi, penutup. Tanpa data pribadi pelanggan."""
    ico, title, tail = _GTPL[tpl]
    return "\n".join(["%s *%s*" % (ico, title), "\U0001f552 %s WIB" % _wib().strftime("%H:%M"), _LINE, text.strip()] + (["", tail] if tail else [])
                     + ["", "_— Tim NOC_"])


def _g_send(jids, reg, msg):
    """Kirim ke tiap grup berurutan (jeda agar tidak dianggap spam). -> (jid_terkirim, [(nama, alasan)])."""
    live = {x["id"]: x for x in (_bridge_groups() or [])}
    ok, bad = [], []
    for i, j in enumerate(jids):
        name = reg[j]["name"]
        if j in live and not live[j].get("canSend", True):
            bad.append((name, "bot bukan admin (grup hanya admin yang bisa kirim)"))
        elif _wa_send(j, msg):
            ok.append(j)
        else:
            bad.append((name, "bridge WhatsApp gagal mengirim"))
        if i < len(jids) - 1:
            time.sleep(_GROUP_GAP_S)
    return ok, bad


def _kirim(arg):
    """Kirim notifikasi ke grup/komunitas terdaftar. LANGSUNG terkirim (tanpa verifikasi): /kirim <tujuan> [gangguan|pemeliharaan|pulih|info] <isi>."""
    if not _operator(_norm("/kirim " + arg)):
        return "\U0001f512 Hanya nomor penerima terdaftar yang boleh mengirim ke grup."
    reg = (_gload().get("groups") or {})
    if not reg:
        return "Belum ada grup terdaftar. Ketik */grup cari* lalu */grup tambah (nama grup)*."
    q = _quoted.pop(_norm("/kirim " + arg), None)
    quote = ""
    if q and q.get("intent") and time.time() - q["t"] <= 120:
        return _kirim_follow(q["intent"], q["q"], q["extra"])
    if q and time.time() - q["t"] <= 120:
        if q["own"]:
            return ("\U0001f512 Pesan bot tidak diteruskan ke grup (memuat data pelanggan seperti nama, PPPoE, redaman). "
                    "Tulis ulang isinya lewat */kirim <tujuan> gangguan ...*")
        if not q["q"]:
            return "Pesan yang di-reply tidak berisi teks (gambar/berkas belum didukung). Kirim teksnya lewat */kirim*."
        quote = q["q"]
    rest, jids, err = arg.strip(), [], None
    if not rest and not quote:
        return "Tulis isi pesannya. Contoh: */kirim semua info besok ada pemeliharaan jaringan*, atau reply sebuah pesan lalu ketik *kirim*."
    t1, _, tail = rest.partition(" ")
    if not rest and quote:  # reply + "kirim" saja: ke semua grup terdaftar
        jids = list(reg)
    elif t1.lower() == "semua":
        jids, rest = list(reg), tail
    elif t1.lower() in ("pon", "olt"):
        mm = re.match(r"((?:(?:pon\s+\d+|olt\s+\S+)\s*)+)", rest, re.I)
        sel, toks = {}, (mm.group(1).split() if mm else [])
        rest = rest[mm.end():] if mm else rest
        while len(toks) >= 2:
            if toks[0].lower() == "pon":
                sel["pon"] = int(toks[1])
            else:
                sel["olt"] = toks[1].lower()
            del toks[:2]
        jids = [k for k, v in reg.items() if not v["line"].get("manual") and all(v["line"].get(a) is not None and (str(v["line"][a]) == str(b) if a == "pon" else b in str(v["line"][a])) for a, b in sel.items())]
        if not jids:
            return "Tidak ada grup terdaftar untuk jalur itu. Ketik */grup* untuk melihat jalur tiap grup."
    else:  # nomor urut, atau nama grup (boleh beberapa kata, mis. "TES NOTIF")
        toks = rest.split(None, 4)
        for k in range(0 if t1.isdigit() else min(4, len(toks)), 0, -1):
            hit = [x for x in reg if " ".join(toks[:k]).lower() in reg[x]["name"].lower()]
            if len(hit) == 1:
                jids, rest = hit, (rest.split(None, k) + [""])[k]
                break
        else:
            jids, err = _g_pick(reg, t1)
            rest = tail
    if err:
        return err
    first, _, after = rest.strip().partition(" ")
    first = _ALIAS.get(first.lower(), first.lower())
    tpl, text = (first, after) if first in _KIRIM_TPL else (None if quote else "info", rest)
    if not text.strip() and not quote:
        return "Tulis isi pesannya. Contoh: */kirim semua info besok ada pemeliharaan jaringan* atau */kirim semua gangguan Kabel Utama | Kabel utama loss*"
    flds = None
    if tpl in ("gangguan", "pulih"):
        flds, err = _notif_fields(text, tpl == "pulih", quote)
        if err:
            return err
        msg = _notif_from(tpl == "pulih", flds)
    else:  # reply tanpa template: pesan yang di-reply dikirim apa adanya (diawali penjelasan bila ada)
        body = "\n\n".join(x for x in (text.strip(), quote) if x)
        msg = _pub(tpl, body) if tpl else body
    ok, bad = _g_send(jids, reg, msg)
    okj, ok = ok, [reg[j]["name"] for j in ok]
    g = _gload()
    g.setdefault("log", []).append({"t": time.time(), "by": _phone(_senders.get(_norm("/kirim " + arg))), "to": ok, "jids": okj, "tpl": tpl, "f": flds,
                                  "open": tpl == "gangguan" and bool(okj), "text": (text or quote)[:120]})
    del g["log"][:-30]
    _gsave(g)
    out = ["%s *Notifikasi %s*" % ("✅" if ok else "❌", "terkirim" if ok else "GAGAL terkirim"), _LINE]
    if ok:
        out.append("\U0001f465 Ke %d grup: %s" % (len(ok), ", ".join(ok)))
    out += ["⚠️ %s: %s" % b for b in bad]
    return "\n".join(out + ["", "\U0001f4dd *Isi pesan:*", _dm_bold(msg)] + (["", "💡 Kabar pulih: reply pesan ini dengan *sudah pulih*."] if ok and tpl == "gangguan" else []))


def _grup(arg):
    """Atur grup/komunitas tujuan: daftar, cari, tambah/atur, hapus, otomatis, cek."""
    if not _operator(_norm("/grup " + arg)):
        return "\U0001f512 Hanya nomor penerima terdaftar yang boleh mengatur grup."
    g = _gload()
    reg = g.setdefault("groups", {})
    cmd, _, a = arg.strip().partition(" ")
    cmd, a = cmd.lower(), a.strip()
    if cmd == "cari":
        rows = _bridge_groups()
        if rows is None:
            return "⚠️ Bridge WhatsApp tidak menjawab; daftar grup belum bisa dibaca."
        rows = [r for r in rows if r["id"] not in reg and (not a or a.lower() in r["name"].lower())]
        out = ["\U0001f50d *Grup/komunitas bot* (belum terdaftar)", _LINE]
        for r in sorted(rows, key=lambda r: r["name"].lower())[:25]:
            kind = "\U0001f4e3 pengumuman komunitas" if r.get("announce") else "\U0001f3d8️ induk komunitas (tidak dipakai)" if r.get("community") else "\U0001f465 grup"
            out.append("• *%s* · %s · %s anggota%s" % (r["name"], kind, r["size"], "" if r.get("canSend", True) else " · ⚠️ bot bukan admin"))
        return "\n".join(out + ([] if rows else ["(tidak ada)"]) + ["", "\U0001f4a1 */grup tambah (nama) [semua|manual|olt X|pon N]*"])
    if cmd in ("tambah", "atur"):
        name, ln = _peel_line(a)
        if not name:
            return "Pakai: */grup tambah (nama grup) [semua|manual|olt X|pon N]*"
        rows = _bridge_groups()
        if rows is None:
            return "⚠️ Bridge WhatsApp tidak menjawab; grup belum bisa dicari."
        hit = [r for r in rows if name.lower() in r["name"].lower() and not (r.get("community") and not r.get("announce"))]
        if len(hit) != 1:
            return ("Tidak ada grup bernama “%s”. Ketik */grup cari*." % name) if not hit else \
                "Ada %d grup cocok (%s). Tulis nama lebih lengkap." % (len(hit), ", ".join(r["name"] for r in hit[:6]))
        r = hit[0]
        reg[r["id"]] = {"name": r["name"], "line": ln if ln is not None else (reg.get(r["id"]) or {}).get("line", {"manual": 1})}
        _gsave(g)
        return "✅ *%s* terdaftar · jalur: *%s*%s" % (r["name"], _line_txt(reg[r["id"]]["line"]), "" if ln is not None else " (belum dipilih; ubah dengan */grup atur ...*)")
    if cmd == "hapus":
        jids, err = _g_pick(reg, a)
        if err:
            return err
        name = reg.pop(jids[0])["name"]
        _gsave(g)
        return "\U0001f5d1️ *%s* dihapus dari daftar (bot tetap di grupnya)." % name
    if cmd == "otomatis":
        sub = a.lower()
        if sub in ("hidup", "mati"):
            g["auto"] = sub == "hidup"
            if g["auto"]:
                g["baseline_pending"] = True
            _gsave(g)
            return ("\U0001f514 Notifikasi otomatis ke grup *HIDUP*. Hanya gangguan yang terverifikasi, dan gangguan yang sudah berlangsung sekarang tidak diumumkan."
                    if g["auto"] else "\U0001f515 Notifikasi otomatis ke grup *MATI*. Kirim manual tetap bisa.")
        if sub == "cek":
            cur = _group_incidents()
            if not cur:
                return "✅ Tidak ada gangguan terverifikasi saat ini (tidak ada yang akan dikirim ke grup)."
            return "\n".join(["\U0001f50e *Gangguan terverifikasi sekarang*", _LINE] + ["• " + _inc_text(c) for c in cur.values()])
        return "Pakai: */grup otomatis hidup* · *mati* · *cek*"
    out = ["\U0001f465 *Grup & komunitas terdaftar*", _LINE]
    for n, v in enumerate(reg.values(), 1):
        out.append("%d. *%s* — %s" % (n, v["name"], _line_txt(v["line"])))
    out += [] if reg else ["(belum ada)"]
    out += ["", "%s Otomatis (terverifikasi): *%s*" % ("\U0001f514" if g.get("auto") else "\U0001f515", "HIDUP" if g.get("auto") else "MATI"), "",
            "*/grup cari* · *tambah (nama) [semua|manual|olt X|pon N]* · *hapus (nama)* · *otomatis hidup|mati|cek*",
            "*/kirim <semua|nama|nomor|pon N> [gangguan|pemeliharaan|pulih|info] <isi>*"]
    return "\n".join(out)


def _inc_text(c):
    if c["kind"] == "pon":
        return "jalur *PON %s* (%s): %s dari %s pelanggan terputus" % (c["pon"], c["olt"], c["n"], c["total"])
    if c["kind"] == "olt":
        return "*%s*: semua jalur PON terdampak, %s dari %s pelanggan terputus" % (c["olt"], c["n"], c["total"])
    return "*sisi server/jaringan pusat*: %s dari %s pelanggan (ONU hidup) tidak punya sesi internet" % (c["n"], c["total"])


def _group_incidents():
    """Gangguan TERVERIFIKASI sesaat: {kunci: info}. PON: >= 3 ONU offline dan >= separuh ONU port itu, data OLT segar, dan sesi
    PPPoE MikroTik pelanggannya >= 80% tidak aktif. OLT: semua port PON-nya (>= 2) terkena. Server: ONU hidup tetapi tidak
    punya sesi PPPoE (>= 10 dan >= 40%). Melempar NocError bila data NOC tidak terjangkau."""
    onus, olts = _onus(), _get("/api/olts").get("data") or []
    custs = {_f(c, "id"): c for c in _dataset("customers")}

    def fresh(ts):
        a = _age_s(ts)
        return a is not None and a <= _INC_FRESH_S

    def pppoe_off(x):
        c = custs.get(_f(x, "customerId"))
        return None if c is None or not fresh(_f(c, "lastUpdatedAt", "last_updated_at")) else not _f(c, "isOnline", "is_online")

    out, ports = {}, {}
    for o in olts:
        oid, oname = _f(o, "id"), _f(o, "name")
        mine_olt = [x for x in onus if _f(x, "oltId") == oid]
        for idx in sorted({_f(x, "ponIndex") for x in mine_olt if _f(x, "ponIndex") is not None}):
            mine = [x for x in mine_olt if _f(x, "ponIndex") == idx]
            if len(mine) < _INC_MIN_ONU:
                continue
            ports.setdefault(oid, []).append(idx)
            off = [x for x in mine if _f(x, "status") != "online"]
            if len(off) < _INC_MIN_ONU or len(off) * 2 < len(mine) or not any(fresh(_f(x, "capturedAt")) for x in mine):
                continue
            chk = [v for v in map(pppoe_off, off) if v is not None]
            if len(chk) >= _INC_MIN_ONU and sum(chk) * 5 >= len(chk) * 4:
                out["pon:%s:%s" % (oid, idx)] = {"kind": "pon", "oid": oid, "olt": oname, "pon": idx, "n": len(off), "total": len(mine)}
        hit = [i for i in ports.get(oid, []) if "pon:%s:%s" % (oid, i) in out]
        if len(hit) >= 2 and len(hit) == len(ports[oid]):
            rows = [out.pop("pon:%s:%s" % (oid, i)) for i in hit]
            out["olt:%s" % oid] = {"kind": "olt", "oid": oid, "olt": oname, "pon": None, "n": sum(r["n"] for r in rows), "total": sum(r["total"] for r in rows)}
    up = [x for x in onus if _f(x, "status") == "online" and _f(x, "customerId")]
    chk = [v for v in map(pppoe_off, up) if v is not None]
    bad = sum(chk)
    if len(chk) >= 20 and bad >= _SERVER_MIN and bad * 100 >= len(chk) * _SERVER_PCT:
        out["server"] = {"kind": "server", "oid": None, "olt": None, "pon": None, "n": bad, "total": len(chk)}
    return out


def _inc_pub(k, back=False):
    judul, problem = {
        "pon": ("Jalur PON %s" % k.get("pon"), "Jalur PON %s (%s) terputus, sekitar %s pelanggan di jalur ini terdampak" % (k.get("pon"), k.get("olt"), k.get("n"))),
        "olt": ("Perangkat Pusat %s" % k.get("olt"), "Seluruh jalur PON pada %s terputus, sekitar %s pelanggan terdampak" % (k.get("olt"), k.get("n"))),
        "server": ("Server / Jaringan Pusat", "Sesi internet banyak pelanggan terputus walau perangkat pelanggan menyala (gangguan sisi server/jaringan pusat)"),
    }[k["kind"]]
    return _notif(back, judul, problem, down=_tgl_wib(k["first"]), up=_tgl_wib(time.time()) if back else None,
                  rc="Gangguan telah selesai ditangani, koneksi kembali normal" if back else None)


def _group_cycle():
    g = _gload()
    reg = g.get("groups") or {}
    if not g.get("auto") or all(v["line"].get("manual") for v in reg.values()):
        return
    now = time.time()
    try:
        cur = _group_incidents()
    except NocError:
        return  # data NOC tidak ada: tidak menilai, tidak mengumumkan apa pun
    inc = g.setdefault("inc", {})
    for key, c in cur.items():
        k = inc.setdefault(key, {"first": now, "seen": 0, "announced": False, "sent_to": [], "tries": 0})
        k.update(c, seen=k["seen"] + 1, clear=0)
    back = []
    for key in [x for x in inc if x not in cur]:
        inc[key]["clear"] = inc[key].get("clear", 0) + 1
        if inc[key]["clear"] >= _INC_CLEAR:  # pulih: beberapa pemeriksaan berturut-turut tanpa gangguan
            k = inc.pop(key)
            if k.get("announced"):
                back.append(k)
    if g.pop("baseline_pending", False):  # baru dihidupkan: gangguan yang sudah berlangsung tidak diumumkan
        for k in inc.values():
            k["announced"] = True
        back = []
    sent = [t for t in g.get("sent", []) if t > now - 3600]
    done = []
    jobs = [(k, True) for k in back] + [(k, False) for k in inc.values()
                                         if not k["announced"] and k["seen"] >= _INC_SEEN and now - k["first"] >= _INC_MIN_S]
    for k, is_back in jobs:
        if len(sent) >= _GROUP_MAX_PER_HOUR:
            break
        todo = [j for j, v in reg.items() if _g_hits(v["line"], k.get("olt"), k.get("pon")) and (is_back or j not in k["sent_to"])
                and (not is_back or j in k.get("sent_to", []))]
        ok, bad = _g_send(todo, reg, _inc_pub(k, is_back)) if todo else ([], [])
        sent += [now] * bool(todo)
        if not is_back:
            k["sent_to"] += ok
            k["tries"] += 1
            k["announced"] = not bad or k["tries"] >= _GROUP_TRIES
        if ok:
            done.append((k, is_back, [reg[j]["name"] for j in ok]))
    g["sent"] = sent
    _gsave(g)
    for k, is_back, ok in done:  # salinan ke 3 nomor: apa yang terkirim ke grup dan kenapa
        for ph in _recipients():
            _wa_send(_chat_of(ph), "\U0001f4e3 *Notifikasi %s terkirim ke grup*\n%s\n\U0001f465 %s\n\U0001f50e %s%s" % (
                "pulih" if is_back else "gangguan", _LINE, ", ".join(ok), _inc_text(k), "" if is_back else " (terverifikasi OLT + MikroTik)") + _TAG_NOC)


# ---- Telegram: menu tombol (bot Telegram Hermes yang sama), fungsi dan data sama dengan WhatsApp ----
# Hanya pengguna di NOC_TG_USERS (bawaan: NOC_ALERT_TELEGRAM_CHAT) dan hanya di chat pribadi. Alur kirim: jenis -> grup -> isi -> pratinjau -> kirim.
_TG_TTL = 1800
_tgs = {}  # chat -> {"t": waktu, "await": kolom yang sedang ditunggu, "flow": alur kirim, "pick": daftar pilihan, "mode": ...}
_TG_APP = {"id": None}
_TG_ASK = {"judul": "*judul* gangguan, mis. Kabel Utama", "problem": "*problem*, mis. Kabel utama Loss Puts, posisi pasti di (lokasi)",
           "rc": "*RC* (penyebab / penanganan)", "impact": "*impact* (dampak ke pelanggan)",
           "down": "*Down time*, mis. Kamis, 26 November 2026 (11:40 WIB)", "up": "*Up time*, mis. Kamis, 26 November 2026 (14:05 WIB)",
           "text": "*isi pesan* yang akan dikirim",
           "hermes": "*pertanyaan* untuk Hermes (dijawab model, memakai token)"}
_TG_TPL = {"gangguan": "\U0001f6a8 Gangguan", "pulih": "✅ Pulih", "pemeliharaan": "\U0001f6e0️ Pemeliharaan", "info": "\U0001f4e2 Info umum"}


def _tg_users():
    return {x.strip() for x in (_env("NOC_TG_USERS") or _env("NOC_ALERT_TELEGRAM_CHAT")).split(",") if x.strip()}


def _tg_api(method, **p):
    token = _env("TELEGRAM_BOT_TOKEN")
    if not token:
        return None
    req = urllib.request.Request("https://api.telegram.org/bot%s/%s" % (token, method), data=json.dumps(p).encode(), headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=12) as r:
            return json.load(r)
    except (urllib.error.URLError, TimeoutError, OSError, ValueError):
        return None


def _wa2tg(t):
    """Format WhatsApp (*tebal*, _miring_) -> HTML Telegram."""
    import html
    t = html.escape(str(t), quote=False)
    t = re.sub(r"\*([^*\n]+)\*", r"<b>\1</b>", t)
    return re.sub(r"(?<!\w)_([^_\n]+)_(?!\w)", r"<i>\1</i>", t)


def _kb(*rows):
    return {"inline_keyboard": [[{"text": t, "callback_data": "noc:" + d} for t, d in r] for r in rows]}


def _tg_send(chat, text, kb=None, mid=None):
    """Kirim (atau ubah pesan `mid`) dengan format HTML; format gagal -> teks polos. Teks panjang dipecah per 3800 huruf."""
    chunks, cur = [], ""
    for ln in str(text).split("\n"):
        if len(cur) + len(ln) + 1 > 3800:
            chunks.append(cur)
            cur = ""
        cur += ln + "\n"
    chunks.append(cur.rstrip("\n") or "-")
    r = None
    for i, c in enumerate(chunks):
        last = i == len(chunks) - 1
        for mode in ("HTML", None):
            body = dict(chat_id=chat, text=_wa2tg(c) if mode else c)
            if mode:
                body["parse_mode"] = mode
            if kb and last:
                body["reply_markup"] = kb
            if mid and i == 0:
                body["message_id"] = int(mid)
            r = _tg_api("editMessageText" if mid and i == 0 else "sendMessage", **body)
            if r:
                break
    return r


def _tg_state(chat):
    st = _tgs.get(chat)
    if not st or time.time() - st["t"] > _TG_TTL:
        if len(_tgs) > 50:
            _tgs.clear()
        st = _tgs[chat] = {"t": time.time()}
    st["t"] = time.time()
    return st


def _tg_menu():
    return "\U0001f3e0 *Menu NOC*\nPilih dengan tombol di bawah.", _kb(
        [("\U0001f4ca Ringkasan", "r:ringkas"), ("\U0001f6a8 Alert", "r:alert")],
        [("\U0001f534 Offline", "r:offline"), ("\U0001f526 Sinyal lemah", "r:lemah")],
        [("\U0001f4e1 Router", "r:router"), ("\U0001f3e2 OLT & PON", "r:olt")],
        [("\U0001f4cc Cek PON", "ponpick"), ("\U0001f464 Pelanggan", "pel")],
        [("\U0001f4b3 Tunggakan", "r:tunggakan"), ("\u26d4 Isolir", "r:isolir")],
        [("\U0001f50c Koneksi sistem", "r:koneksi"), ("\U0001f514 Notifikasi WA", "notif")],
        [("\U0001f4e1 Panel langsung", "live"), ("\U0001f4c4 Ekspor offline (CSV)", "csv")],
        [("\U0001f4e3 Kirim notifikasi ke grup", "kirim")],
        [("\U0001f465 Kelola grup", "grup"), ("\U0001f916 Tanya Hermes", "hermes")])


_PEL = [("\U0001f50d Cek", "cek"), ("\U0001f9ed Penyebab", "penyebab"), ("\U0001f4f6 Redaman", "optik"), ("\U0001f4b3 Tagihan", "tagihan"),
        ("\U0001f3d3 Ping", "ping"), ("\U0001f511 WiFi", "wifi"), ("\U0001f4dc Riwayat", "riwayat"), ("\U0001fa7a Diagnosa", "diagnosa"),
        ("\U0001f4f1 Perangkat", "perangkat"), ("\U0001f4e6 Paket", "paket")]
_tg_wifi = set()  # kunci "/wifi <nama>" yang dibuka dari menu Telegram (pengguna Telegram sudah dibatasi NOC_TG_USERS)
_tg_live = {}  # chat -> panel status langsung {"mid", "until", "t"}


_HOME = [("\U0001f3e0 Menu", "menu")]


def _tg_groups_view(note=""):
    g = _gload()
    reg = g.get("groups") or {}
    out = ["\U0001f465 *Grup & komunitas terdaftar*", _LINE] + ["%d. *%s* — %s" % (n, v["name"], _line_txt(v["line"])) for n, v in enumerate(reg.values(), 1)]
    out += [] if reg else ["(belum ada)"]
    out += ["", "%s Otomatis (terverifikasi): *%s*" % ("\U0001f514" if g.get("auto") else "\U0001f515", "HIDUP" if g.get("auto") else "MATI")]
    return ((note + "\n\n") if note else "") + "\n".join(out), _kb(
        [("➕ Tambah grup", "g+"), ("\U0001f6e3️ Ubah jalur", "gc")],
        [("\U0001f5d1️ Hapus grup", "g-"), ("\U0001f514 Otomatis: %s" % ("matikan" if g.get("auto") else "hidupkan"), "ga")],
        [("\U0001f50e Cek gangguan terverifikasi", "gk")], _HOME)


def _tg_targets(chat, mid, st):
    fl = st["flow"]
    reg = _gload().get("groups") or {}
    fl["jids"] = list(reg)
    if not reg:
        return _tg_send(chat, "Belum ada grup terdaftar. Buka *Kelola grup* untuk menambahkan.", _kb([("\U0001f465 Kelola grup", "grup")], _HOME), mid)
    rows = [[("%s %s" % ("☑️" if i in fl["sel"] else "⬜", reg[j]["name"]), "ks:%d" % i)] for i, j in enumerate(fl["jids"])]
    rows += [[("☑️ Pilih semua", "ks:all")], [("➡️ Lanjut", "kn"), ("❌ Batal", "kx")]]
    return _tg_send(chat, "\U0001f4e3 *%s*\nPilih grup tujuan (ketuk untuk memilih):" % _TG_TPL.get(fl["tpl"], "Kirim pesan"), _kb(*rows), mid)


def _tg_compose(fl):
    f, tpl = fl["f"], fl["tpl"]
    if tpl == "gangguan":
        f.setdefault("down", _tgl_wib(time.time()))  # tercatat, dipakai surat pulih nanti
    if tpl in ("gangguan", "pulih"):
        return _notif(tpl == "pulih", f.get("judul") or None, f.get("problem") or "-", f.get("impact") or None, f.get("rc") or None,
                      f.get("down") or None, f.get("up") or None)
    return f.get("text", "") if tpl == "raw" else _pub(tpl, f.get("text", ""))


def _tg_ask(chat, st, field, mid=None):
    st["await"] = field
    skip = [("⏭️ Lewati", "kk")] if field == "judul" else []
    _tg_send(chat, "✏️ Ketik %s" % (_TG_ASK.get(field) or ("*nama pelanggan* (atau PPPoE) untuk /%s" % field[4:] if field.startswith("cmd:") else field)), _kb(skip + [("❌ Batal", "kx")]), mid)


def _tg_preview(chat, st):
    fl = st["flow"]
    reg = _gload().get("groups") or {}
    names = [reg[fl["jids"][i]]["name"] for i in sorted(fl["sel"]) if fl["jids"][i] in reg]
    if fl["tpl"] in ("gangguan", "pulih"):
        edit = [[("✏️ Judul", "ke:judul"), ("✏️ Problem", "ke:problem")], [("✏️ RC", "ke:rc"), ("✏️ Impact", "ke:impact")],
                [("\U0001f550 Down time", "ke:down"), ("\U0001f551 Up time", "ke:up")]]
    else:
        edit = [[("✏️ Ubah isi", "ke:text")]]
    _tg_send(chat, "\U0001f4dd *Pratinjau*\n\U0001f465 Ke: %s\n%s\n%s" % (", ".join(names) or "-", _LINE, _tg_compose(fl)),
             _kb([("✅ Kirim sekarang", "ksend")], *edit, [("\U0001f501 Ganti grup", "kg"), ("❌ Batal", "kx")]))


def _tg_advance(chat, st, mid=None):
    q = st["flow"]["queue"]
    if q:
        _tg_ask(chat, st, q.pop(0), mid)
    else:
        st["await"] = None
        _tg_preview(chat, st)


def _tg_pon_rows():
    idx = sorted({_f(p, "ponIndex") for p in _dataset("olt-pon-ports") if _f(p, "ponIndex") is not None})
    return [[("PON %s" % i, "pon:%s" % i) for i in idx[k:k + 4]] for k in range(0, len(idx), 4)]


def _tg_line_picker(chat, st, mid):
    jid, name = st["gsel"]
    rows = [[("Manual (tidak otomatis)", "gl:m"), ("Semua jalur", "gl:s")]] + [[(t, "gl:p" + d.split(":")[1]) for t, d in r] for r in _tg_pon_rows()]
    _tg_send(chat, "\U0001f6e3️ Jalur untuk *%s*\nGangguan di jalur ini yang akan diumumkan otomatis ke grup tersebut." % name, _kb(*rows, [("❌ Batal", "gx")]), mid)


def _tg_do(chat, mid, st, act, arg):
    if act == "menu":
        _tg_send(chat, *_tg_menu())
    elif act == "home":
        st.pop("await", None)
        _tg_send(chat, *_tg_menu(), mid=mid)
    elif act == "r":
        _tg_send(chat, _safe(COMMANDS[arg][0])(""), _kb(_HOME))
    elif act == "ponpick":
        _tg_send(chat, "\U0001f4cc Pilih port PON:", _kb(*_tg_pon_rows(), _HOME), mid)
    elif act == "pon":
        _tg_send(chat, _safe(_pon)(arg), _kb(_HOME))
    elif act == "cek":
        _tg_ask(chat, st, "cek", mid)
    elif act in ("notif", "nh", "nm", "nc"):
        arg = {"nh": "hidup", "nm": "mati", "nc": "cek"}.get(act, "")
        _tg_send(chat, _safe(_notifikasi)(arg), _kb([("\U0001f514 Hidupkan", "nh"), ("\U0001f515 Matikan", "nm")], [("\U0001f50e Pratinjau", "nc")], _HOME), mid if act != "nc" else None)
    elif act == "pel":
        rows = [[(x, "ask:" + y), (x2, "ask:" + y2)] for (x, y), (x2, y2) in zip(_PEL[::2], _PEL[1::2])]
        _tg_send(chat, "\U0001f464 *Pelanggan*\nPilih yang ingin dilihat, lalu ketik nama atau PPPoE pelanggan:", _kb(*rows, _HOME), mid)
    elif act == "ask":
        _tg_ask(chat, st, "cmd:" + arg, mid)
    elif act == "hermes":
        _tg_ask(chat, st, "hermes", mid)
    elif act == "cs":  # tombol di notifikasi pelanggan mati: p=penyebab, r=redaman, g=ping, c=cek
        code, _, pp = arg.partition(":")
        _tg_send(chat, _safe(COMMANDS[{"p": "penyebab", "r": "optik", "g": "ping", "c": "cek"}[code]][0])(pp), _kb([("\U0001f9ed Penyebab", "cs:p:" + pp)], _HOME))
    elif act == "live":
        _tg_live[chat] = {"mid": mid, "until": time.time() + 900, "t": time.time()}
        _tg_live_render(chat, mid)
    elif act == "csv":
        _tg_csv(chat)
    elif act == "kirim":
        st.pop("flow", None)
        _tg_send(chat, "\U0001f4e3 *Kirim notifikasi ke grup*\nPilih jenis pesan:", _kb(
            [("\U0001f6a8 Gangguan", "kt:gangguan"), ("✅ Pulih", "kt:pulih")], [("\U0001f6e0️ Pemeliharaan", "kt:pemeliharaan"), ("\U0001f4e2 Info umum", "kt:info")], _HOME), mid)
    elif act == "kt":
        st["flow"] = {"tpl": arg, "sel": [], "f": {}, "queue": []}
        _tg_targets(chat, mid, st)
    elif act in ("ks", "kg", "kn", "kk", "ke", "ksend", "kx"):
        _tg_flow(chat, mid, st, act, arg)
    elif act == "grup":
        _tg_send(chat, *_tg_groups_view(), mid=mid)
    elif act == "ga":
        g = _gload()
        g["auto"] = not g.get("auto")
        if g["auto"]:
            g["baseline_pending"] = True
        _gsave(g)
        _tg_send(chat, *_tg_groups_view("Otomatis %s." % ("HIDUP: hanya gangguan terverifikasi; yang sudah berlangsung tidak diumumkan" if g["auto"] else "MATI")), mid=mid)
    elif act == "gk":
        cur = _group_incidents()
        _tg_send(chat, "\U0001f50e *Gangguan terverifikasi sekarang*\n" + _LINE + "\n" + ("\n".join("• " + _inc_text(c) for c in cur.values()) if cur else "✅ Tidak ada (tidak ada yang akan dikirim ke grup)"),
                 _kb([("\U0001f465 Grup", "grup")], _HOME))
    elif act in ("g+", "gc", "g-"):
        reg = _gload().get("groups") or {}
        if act == "g+":
            rows = [r for r in (_bridge_groups() or []) if r["id"] not in reg and r.get("canSend", True) and not (r.get("community") and not r.get("announce"))]
            st["pick"] = [(r["id"], r["name"]) for r in rows[:20]]
        else:
            st["pick"] = [(j, v["name"]) for j, v in reg.items()]
        st["mode"] = act
        _tg_send(chat, ("Pilih grup yang ditambahkan:" if act == "g+" else "Pilih grup untuk diubah jalurnya:" if act == "gc" else "Pilih grup yang dihapus dari daftar:")
                 if st["pick"] else "Tidak ada grup yang bisa dipilih.", _kb(*[[(n, "gp:%d" % i)] for i, (_, n) in enumerate(st["pick"])], [("❌ Batal", "gx")]), mid)
    elif act == "gp":
        st["gsel"] = st["pick"][int(arg)]
        if st["mode"] == "g-":
            reg = _gload()
            reg["groups"].pop(st["gsel"][0], None)
            _gsave(reg)
            _tg_send(chat, *_tg_groups_view("\U0001f5d1️ %s dihapus dari daftar (bot tetap di grupnya)." % st["gsel"][1]), mid=mid)
        else:
            _tg_line_picker(chat, st, mid)
    elif act == "gl":
        jid, name = st["gsel"]
        line = {"manual": 1} if arg == "m" else {} if arg == "s" else {"pon": int(arg[1:])}
        g = _gload()
        g.setdefault("groups", {})[jid] = {"name": name, "line": line}
        _gsave(g)
        _tg_send(chat, *_tg_groups_view("✅ *%s* — jalur: %s" % (name, _line_txt(line))), mid=mid)
    elif act == "gx":
        _tg_send(chat, *_tg_groups_view(), mid=mid)


def _tg_flow(chat, mid, st, act, arg):
    fl = st.get("flow")
    if act == "kx":
        st.pop("flow", None)
        st.pop("await", None)
        return _tg_send(chat, "❌ Dibatalkan.", _kb(_HOME), mid)
    if not fl:
        return _tg_send(chat, "Alur kirim sudah kedaluwarsa. Mulai lagi dari menu.", _kb([("\U0001f4e3 Kirim notifikasi", "kirim")], _HOME), mid)
    if act == "ks":
        fl["sel"] = list(range(len(fl["jids"]))) if arg == "all" and len(fl["sel"]) < len(fl["jids"]) else [] if arg == "all" else sorted(set(fl["sel"]) ^ {int(arg)})
        return _tg_targets(chat, mid, st)
    if act == "kg":
        st.pop("await", None)
        return _tg_targets(chat, mid, st)
    if act == "kn":
        if not fl["sel"]:
            return _tg_send(chat, "⚠️ Pilih minimal satu grup dulu.")
        fl["queue"] = [f for f in (["judul", "problem"] if fl["tpl"] in ("gangguan", "pulih") else ["text"]) if f not in fl["f"]]
        return _tg_advance(chat, st, mid)
    if act == "kk":  # lewati judul
        fl["f"]["judul"] = ""
        return _tg_advance(chat, st, mid)
    if act == "ke":
        fl["queue"] = [arg]
        return _tg_advance(chat, st, mid)
    if act == "ksend":
        reg = _gload().get("groups") or {}
        jids = [fl["jids"][i] for i in fl["sel"] if fl["jids"][i] in reg]
        if not jids:
            return _tg_send(chat, "⚠️ Grup tujuan tidak ada lagi di daftar.", _kb(_HOME))
        msg = _tg_compose(fl)
        ok, bad = _g_send(jids, reg, msg)
        names = [reg[j]["name"] for j in ok]
        g = _gload()
        g.setdefault("log", []).append({"t": time.time(), "by": "telegram:" + chat, "to": names, "jids": ok, "tpl": fl["tpl"],
                                        "f": dict(fl["f"]) if fl["tpl"] in ("gangguan", "pulih") else None, "open": fl["tpl"] == "gangguan" and bool(ok),
                                        "text": (fl["f"].get("problem") or fl["f"].get("text") or "")[:120]})
        del g["log"][:-30]
        _gsave(g)
        st.pop("flow", None)
        st.pop("await", None)
        out = ["%s *Notifikasi %s*" % ("✅" if ok else "❌", "terkirim" if ok else "GAGAL terkirim")]
        out += ["\U0001f465 Ke %d grup: %s" % (len(names), ", ".join(names))] if names else []
        out += ["⚠️ %s: %s" % b for b in bad]
        if ok:
            out += ["", "\U0001f4dd *Isi pesan:*", msg, "", "\U0001f4a1 Kabar pulih: reply pesan ini dengan *sudah pulih*."]
        _tg_send(chat, "\n".join(out), _kb([("\U0001f4e3 Kirim lagi", "kirim")], _HOME))


def _tg_callback(q):
    """Tombol ditekan (jalan di thread, bukan di loop Telegram)."""
    uid, msg = str((q.get("from") or {}).get("id", "")), q.get("message") or {}
    chat, mid = str((msg.get("chat") or {}).get("id", "")), msg.get("message_id")
    if uid not in _tg_users() or chat != uid:
        _tg_api("answerCallbackQuery", callback_query_id=q.get("id"), text="⛔ Tidak diizinkan", show_alert=True)
        return
    _tg_api("answerCallbackQuery", callback_query_id=q.get("id"))
    act, _, arg = str(q.get("data", ""))[4:].partition(":")
    try:
        _tg_do(chat, mid, _tg_state(chat), act, arg)
    except NocError as e:
        _tg_send(chat, _TPL[e.kind] % {"code": e.code}, _kb(_HOME))
    except Exception as e:
        _nlog.warning("tombol Telegram gagal: %s", e, exc_info=True)
        _tg_send(chat, "⚠️ Gagal: %s" % e, _kb(_HOME))


def _tg_text(event, text):
    """Pesan Telegram dari pengguna terdaftar: /menu, ketikan yang diminta menu, dan reply + 'kirim'. -> {'action':'skip'} bila ditangani."""
    src = getattr(event, "source", None)
    plat = getattr(src, "platform", "")
    if str(getattr(plat, "value", plat)).lower() != "telegram":
        return None
    uid, chat = str(getattr(src, "user_id", "")), str(getattr(src, "chat_id", ""))
    if uid not in _tg_users() or chat != uid:
        return None
    t = text.strip()
    st = _tg_state(chat)
    skip = {"action": "skip", "reason": "ditangani menu NOC"}
    if t.lower() in ("/menu", "menu", "/start"):
        st.pop("await", None)
        _tg_send(chat, *_tg_menu())
        return skip
    rq = str(getattr(event, "reply_to_text", None) or "").strip()
    it = _reply_intent(t) if rq else None
    if it:  # reply singkat "sudah pulih" / "update ..." ke surat yang pernah dikirim
        _tg_send(chat, _kirim_follow(it[0], rq, it[1]), _kb(_HOME))
        return skip
    rc = _reply_cmd(t, rq) if rq else None
    if rc:  # reply singkat ke pesan apa pun: jalankan terhadap pelanggan/PON yang disebut di pesan itu
        n, _, a = rc.lstrip("/").partition("\n" if rc.startswith("/multi") else " ")
        _tg_send(chat, _safe(COMMANDS[n.strip()][0])(a), _kb(_HOME))
        return skip
    if t.lower() in ("kirim", "/kirim") and (rq or getattr(event, "reply_to_message_id", None)):
        if getattr(event, "reply_to_is_own_message", False):
            _tg_send(chat, "\U0001f512 Pesan bot tidak diteruskan ke grup (memuat data pelanggan). Pakai tombol *Kirim notifikasi* dan tulis ulang isinya.", _kb(_HOME))
        elif not rq:
            _tg_send(chat, "Pesan yang di-reply tidak berisi teks (gambar/berkas belum didukung).", _kb(_HOME))
        else:
            st["flow"] = {"tpl": "raw", "sel": [], "f": {"text": rq}, "queue": []}
            _tg_targets(chat, None, st)
        return skip
    fld = st.get("await")
    if fld == "hermes" and t and t.lower() not in ("batal", "/batal"):
        st.pop("await", None)
        return {"action": "rewrite", "text": t}  # langsung ke model (tanpa templat NOC)
    if fld and t:
        if t.lower() in ("batal", "/batal"):
            st.pop("await", None)
            st.pop("flow", None)
            _tg_send(chat, "❌ Dibatalkan.", _kb(_HOME))
        elif fld.startswith("cmd:"):
            st.pop("await", None)
            cmd = fld[4:]
            if cmd == "wifi":
                _tg_wifi.add("/wifi " + _norm(t))
            try:
                out = _safe(COMMANDS[cmd][0])(t)
            finally:
                _tg_wifi.discard("/wifi " + _norm(t))
            _tg_send(chat, out, _kb([("\u21a9\ufe0f Lagi", "ask:" + cmd), ("\U0001f464 Pelanggan", "pel")], _HOME))
        elif fld == "cek":
            st.pop("await", None)
            _tg_send(chat, _safe(_cek)(t), _kb([("\U0001f50d Cek lagi", "cek")], _HOME))
        elif st.get("flow"):
            st["flow"]["f"][fld] = t
            _tg_advance(chat, st)
        return skip
    return None


async def _tg_on_cb(update, context):
    q = update.callback_query
    if q is not None and str(q.data or "").startswith("noc:"):
        await asyncio.to_thread(_tg_callback, q.to_dict())
        from telegram.ext import ApplicationHandlerStop
        raise ApplicationHandlerStop


def _tg_install():
    """Pasang penangan tombol 'noc:*' ke aplikasi Telegram milik Hermes (dipanggil berkala; aman diulang)."""
    run = getattr(sys.modules.get("gateway.run"), "_gateway_runner_ref", lambda: None)()
    ad = next((a for pl, a in (getattr(run, "adapters", None) or {}).items() if str(getattr(pl, "value", pl)).lower() == "telegram"), None)
    app = getattr(ad, "_app", None)
    if app is None or _TG_APP["id"] == id(app):
        return
    from telegram.ext import CallbackQueryHandler
    app.add_handler(CallbackQueryHandler(_tg_on_cb, pattern=r"^noc:"), group=-1)
    _TG_APP["id"] = id(app)
    _nlog.warning("noc-notify: menu tombol Telegram terpasang")


def _tg_doc(chat, name, data, caption=""):
    """Kirim berkas ke Telegram (multipart)."""
    token = _env("TELEGRAM_BOT_TOKEN")
    if not token:
        return False
    b = "----noc%d" % time.time_ns()
    parts = [('--%s\r\nContent-Disposition: form-data; name="%s"\r\n\r\n%s\r\n' % (b, k, v)).encode() for k, v in (("chat_id", chat), ("caption", caption))]
    parts.append(('--%s\r\nContent-Disposition: form-data; name="document"; filename="%s"\r\nContent-Type: text/csv\r\n\r\n' % (b, name)).encode() + data + b"\r\n")
    parts.append(("--%s--\r\n" % b).encode())
    req = urllib.request.Request("https://api.telegram.org/bot%s/sendDocument" % token, data=b"".join(parts), headers={"Content-Type": "multipart/form-data; boundary=" + b})
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status == 200
    except (urllib.error.URLError, TimeoutError, OSError):
        return False


def _tg_csv(chat):
    import csv
    import io
    rows = [c for c in _dataset("customers") if not _f(c, "isOnline", "is_online")]
    buf = io.StringIO()
    w = csv.writer(buf)
    w.writerow(["Nama", "PPPoE", "Billing", "Diperbarui"])
    for c in rows:
        w.writerow([_f(c, "name"), _pppoe(c), _f(c, "billingStatus", "billing_status"), _f(c, "lastUpdatedAt", "last_updated_at")])
    ok = _tg_doc(chat, "pelanggan-offline-%s.csv" % _wib().strftime("%Y%m%d-%H%M"), ("\ufeff" + buf.getvalue()).encode("utf-8"), "Pelanggan offline: %d" % len(rows))
    if not ok:
        _tg_send(chat, "\u26a0\ufe0f Gagal mengirim berkas.", _kb(_HOME))


def _tg_live_render(chat, mid, stopped=False):
    foot = ("\u23f9\ufe0f Pembaruan otomatis berhenti. Tekan *Perbarui* untuk menyalakan lagi." if stopped else
            "\U0001f504 Diperbarui otomatis tiap menit (15 menit).")
    _tg_send(chat, "%s\n\n\U0001f550 %s WIB \u00b7 %s" % (_safe(_ringkas)(""), _wib().strftime("%H:%M:%S"), foot),
             _kb([("\U0001f504 Perbarui", "live"), ("\U0001f3e0 Menu", "menu")]), mid)


def _tg_live_tick():
    """Panel status langsung: ubah pesan yang sama tiap menit selama 15 menit (dipanggil dari thread pemantau)."""
    now = time.time()
    for chat, d in list(_tg_live.items()):
        if now > d["until"]:
            _tg_live.pop(chat, None)
            _tg_live_render(chat, d["mid"], True)
        elif now - d["t"] >= 60:
            d["t"] = now
            _tg_live_render(chat, d["mid"])


def _tg_mirror(pend, back):
    """Salinan notifikasi ke Telegram dengan tombol per pelanggan (Penyebab / Redaman / Ping). True bila terkirim ke minimal satu pengguna."""
    users = sorted(_tg_users())
    if not users:
        return False
    cust = {_f(c, "id"): c for c in _dataset("customers")}
    rows = []
    for k in [x for x in pend if x.get("kind") == "off"][:4]:
        c = cust.get((k.get("ref") or {}).get("cid"))
        pp = _pppoe(c) if c else None
        if pp:
            rows.append([("\U0001f9ed %s" % str(k.get("name"))[:16], "cs:p:" + pp), ("\U0001f4f6 Redaman", "cs:r:" + pp), ("\U0001f3d3 Ping", "cs:g:" + pp)])
    rows.append([("\U0001f4ca Ringkasan", "r:ringkas"), ("\U0001f3e0 Menu", "menu")])
    text = _compose(pend, back).replace(_TAG_NOTIF, "")
    return any(_tg_send(u, text, _kb(*rows)) for u in users)


COMMANDS = {
    "noc": (_help, "Daftar perintah NOC"),
    "ringkas": (_ringkas, "Ringkasan jaringan"),
    "alert": (_alert, "Alert aktif"),
    "router": (_router, "Status router"),
    "offline": (_offline, "Pelanggan offline"),
    "lemah": (_lemah, "Pelanggan sinyal lemah"),
    "cpe": (_cpe, "Info modem GenieACS"),
    "wifi": (_wifi, "Nama & sandi WiFi"),
    "olt": (_olt, "Status OLT dan port PON"),
    "pon": (_pon, "Kondisi satu port PON (contoh: pon 4)"),
    "onu": (_onu, "Info ONU"),
    "bermasalah": (_bermasalah, "ONU bermasalah"),
    "bantu": (_bantu, "Bantuan singkat"),
    "ping": (_ping, "Tes ping dari router"),
    "ip": (_ip, "IP dan MAC pelanggan"),
    "notifikasi": (_notifikasi, "Notifikasi otomatis gangguan"),
    "konfirmasi": (_konfirmasi, "Konfirmasi tanya Hermes"),
    "koneksi": (_koneksi, "Status koneksi sistem"),
    "mikrotik": (_mikrotik, "Detail router MikroTik"),
    "device": (_device, "Daftar perangkat (router, OLT)"),
    "obrolan": (_obrolan, "Template obrolan"),
    "multi": (_multi, "Beberapa perintah sekaligus"),
    "tagihan": (_tagihan, "Tagihan & pembayaran pelanggan"),
    "tunggakan": (_tunggakan, "Daftar tunggakan"),
    "isolir": (_isolir, "Pelanggan diisolir"),
    "laporan": (_laporan, "Keuangan bulan ini"),
    "trafik": (_trafik, "Trafik jaringan / pelanggan"),
    "diagnosa": (_diagnosa, "Diagnosa pelanggan (lag, putus)"),
    "lag": (_diagnosa, "Alias /diagnosa"),
    "cek": (_cek, "Profil ringkas pelanggan"),
    "status": (_status_cmd, "Status online pelanggan"),
    "optik": (_optik, "Redaman/optik pelanggan"),
    "alamat": (_alamat, "Alamat dan lokasi pelanggan"),
    "perangkat": (_perangkat, "Perangkat terhubung ke modem"),
    "paket": (_paket, "Paket dan pemakaian"),
    "ssid": (_ssid, "Nama WiFi pelanggan"),
    "pilih": (_pilih, "Pilih dari daftar /cek"),
    "detail": (_detail, "Detail pelanggan"),
    "riwayat": (_riwayat, "Gangguan 7 hari pelanggan"),
    "grup": (_grup, "Atur grup/komunitas tujuan notifikasi"),
    "kirim": (_kirim, "Kirim notifikasi ke grup/komunitas"),
    "konteks": (_konteks, "Jawaban konteks reply"),
    "penyebab": (_penyebab, "Penyebab pelanggan offline (terverifikasi)"),
}


def register(ctx):
    ctx.register_hook("pre_gateway_dispatch", _on_dispatch)
    ctx.register_hook("transform_llm_output", _label_model)
    _start_notifier()
    for name, (fn, desc) in COMMANDS.items():
        h = _safe(fn)
        ctx.register_command(name, handler=_threaded(h) if name in ("ping", "multi") else h, description=desc)
