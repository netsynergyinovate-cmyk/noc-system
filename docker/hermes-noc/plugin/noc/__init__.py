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
            return None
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
        new = None
        head = text.strip().split(None, 1)
        if len(head) == 2 and head[0].lower().lstrip("/") in ("tanya", "tanyakan", "hermes", "ai"):
            return {"action": "rewrite", "text": head[1].strip()}  # eskalasi: pertanyaan ini sengaja dijawab MODEL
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
        orig = text
        lines = [l for l in text.splitlines() if l.strip()]
        if 2 <= len(lines) <= 8 and not text.lstrip().startswith("/multi"):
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
        if t.startswith("/wifi "):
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
        "\U0001f5a7 */device* — daftar perangkat · */mikrotik* — detail router (atau _cek mikrotik_)\n"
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
    if allowed:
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
    out = ["\U0001f5a7 *Perangkat (%s)*" % s.get("totalDevices", "-"), _LINE]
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
# kejadian bersamaan digabung; maksimal 6 pesan/jam; hanya ke nomor terdaftar. Status disimpan di berkas agar restart tidak mengirim ulang.
_NOTIFY_FILE = "/opt/data/noc_notify.json"
_NOTIFY_LOCK = "/opt/data/noc_notify.lock"
_NOTIFY_EVERY, _NOTIFY_MAX_PER_HOUR, _NOTIFY_MASS, _NOTIFY_COOLDOWN, _NOTIFY_VERIFY_MAX, _VERIFY_TIMEOUT = 15, 6, 5, 1800, 8, 4
_nlog = logging.getLogger("noc_notify")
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
                                       {"cid": _f(a, "customerId", "customer_id"), "rid": _f(a, "routerId", "router_id")})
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
        sess = [s for s in (_get("/api/routers/%s/pppoe" % rid, _VERIFY_TIMEOUT).get("data") or [])
                if c and str(_f(s, "name") or "").startswith(_custid(c))]
        return (not sess), "\U0001f5a7 MikroTik: sesi PPPoE *%s*" % ("tidak aktif" if not sess else "masih aktif (%s)" % _f(sess[0], "address"))

    def olt():
        items = (_get("/api/onus?limit=500", _VERIFY_TIMEOUT).get("data") or {}).get("items") or []
        o = next((x for x in items if _f(x, "customerId") == cid), None)
        if not o:
            return None, "\U0001f3e2 OLT: ONU belum terhubung ke pelanggan"
        off = _f(o, "status") != "online"
        rx, at = _f(o, "rxPower"), _f(o, "attenuation")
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
    waiting = {"mt": "\U0001f5a7 MikroTik: belum menjawab", "olt": "\U0001f3e2 OLT: belum menjawab", "cpe": "\U0001f4e1 GenieACS: belum menjawab"}
    res, down, router_down = dict(waiting), 0, False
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
            down += bool(d)
            router_down = router_down or (nm == "mt" and bool(d))
        if down >= 2:  # cukup 2 sumber sepakat; sumber ketiga diberi tenggang 2 dtk (GenieACS ±1,3 dtk)
            t_end = min(t_end, time.time() + 2)
    ex.shutdown(wait=False)
    return (down >= 2) or (router_down and k.get("seen", 0) >= 3), [res[n] for n in names]



def _off_block(k):
    """Satu pelanggan offline, rapi untuk layar HP: tiap info satu baris pendek, tanpa indentasi."""
    head, _, rest = k["line"].partition("\n")
    title, _, dur = head.partition(" \u00b7 ")
    why = rest.strip()
    if why:
        ico, _, txt = why.partition(" ")
        why = "%s *Penyebab:* %s" % (ico, txt) if txt and not ico[:1].isalnum() else "\u2754 *Penyebab:* " + why
    else:
        why = "\u2754 *Penyebab:* belum diketahui (lihat verifikasi di bawah)"
    out = [title] + (["\u23f1\ufe0f " + dur] if dur else []) + [why]
    if k.get("ev"):
        out += ["", "\U0001f50e *Verifikasi langsung*"] + list(k["ev"])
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
            out += ["", "\U0001f50e *Verifikasi langsung*"] + list(k["ev"])
    return "\n".join(out) + "\n\n\U0001f4a1 Ketik *alert* atau *cek (nama pelanggan)* untuk detail." + _TAG_NOTIF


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
    pb.extend({"kind": k.get("kind") or "dev", "name": k.get("name"), "age": k.get("age"), "ev": k.get("ev")} for k in back)
    del pb[:-20]
    back = pb
    budget = _NOTIFY_VERIFY_MAX  # batas verifikasi langsung per pemeriksaan (jaga beban router/OLT/GenieACS)
    for key, k in known.items():
        if k.get("notified") or k["kind"] != "off" or budget <= 0:
            continue
        budget -= 1
        k["confirmed"], k["ev"] = _verify(key, k)
        cid = (k.get("ref") or {}).get("cid")
        if k["confirmed"] and now - st.setdefault("cool", {}).get(cid, 0) < _NOTIFY_COOLDOWN:
            k["notified"] = True  # pelanggan ini baru saja diumumkan (sering kedip): tidak diulang
    pend = [k for k in known.values() if not k.get("notified") and ((k["kind"] == "off" and k.get("confirmed")) or (k["kind"] == "dev" and k["seen"] >= 3))]
    if pend or back:
        sent = [t for t in st.get("sent", []) if t > now - 3600]
        phones = _recipients()
        if len(sent) >= _NOTIFY_MAX_PER_HOUR:
            if now - st.get("held_at", 0) > 3600 and phones:  # satu catatan saja per jam
                for p in phones:
                    _wa_send(_chat_of(p), "⏸️ *Notifikasi NOC ditahan* (batas %d pesan/jam). Ketik *alert* untuk melihat semuanya." % _NOTIFY_MAX_PER_HOUR + _TAG_NOTIF)
                st["held_at"] = now
        elif phones:
            ok = sum(1 for p in phones if _wa_send(_chat_of(p), _compose(pend, back)))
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
                "• Maksimal %d pesan per jam; kejadian bersamaan digabung\n• Penerima: %s" % (_NOTIFY_EVERY, _NOTIFY_MAX_PER_HOUR, who))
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
        "\U0001f4ca Dipantau: %d kondisi · terkirim 1 jam terakhir: %d/%d" % (len(st.get("known", {})), sent, _NOTIFY_MAX_PER_HOUR), "",
        "*/notifikasi hidup* · *mati* · *cek* (pratinjau) · *uji* (kirim contoh ke chat ini saja)"])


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
}


def register(ctx):
    ctx.register_hook("pre_gateway_dispatch", _on_dispatch)
    ctx.register_hook("transform_llm_output", _label_model)
    _start_notifier()
    for name, (fn, desc) in COMMANDS.items():
        h = _safe(fn)
        ctx.register_command(name, handler=_threaded(h) if name in ("ping", "multi") else h, description=desc)
