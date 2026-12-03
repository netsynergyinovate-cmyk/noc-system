"""Panel Telegram admin: SATU pesan bertombol inline yang berganti isi, beranda ringkas, dan chat yang membersihkan diri.

- Tombol inline membawa labelnya sendiri (callback_data "adm:<label>", label panjang -> hash). Menekan tombol menjalankan
  langkah menu yang sama dengan mengetik label (`_tg_step`), lalu MENGUBAH pesan itu (editMessageText), bukan kirim baru.
- Ketikan yang dibaca menu (cari, brand, balasan, ...) dihapus setelah dibaca; hasilnya tampil di panel.
- Petugas kebersihan (`janitor_cycle`, tiap 10 menit) menghapus pesan lebih tua dari NOC_TG_KEEP_HOURS (bawaan 12, 1–47:
  bot hanya boleh menghapus pesan < 48 jam). Nomor pesan chat pribadi berurutan, jadi rentang di antara titik yang
  diketahui (pesan masuk, kiriman plugin ini & plugin noc) ikut terhapus. Panel aktif & berkas CSV tidak dihapus.
- Alur bertahap plugin noc (notifikasi, grup) dibuka sebagai pesan baru milik plugin noc; laporan & perintah pelanggan
  plugin noc dipanggil langsung (COMMANDS) dan tampil di panel.
"""
from __future__ import annotations

import asyncio
import hashlib
import json
import logging
import re
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime
from pathlib import Path
from typing import Any, Optional

logger = logging.getLogger(__name__)

S_INC, S_CUS, S_BILL, S_WA = "\U0001f6a8 Insiden", "\U0001f464 Pelanggan", "\U0001f4b0 Tagihan", "\U0001f4ac WhatsApp"
L_REFRESH, L_CLEAN, L_KEEP = "\U0001f504 Segarkan", "\U0001f9f9 Bersihkan chat", "\U0001f9f9 Batas simpan chat"
L_NET, L_PREV, L_NEXT = "\U0001f4ca Laporan jaringan", "◀️ Sebelumnya", "▶️ Berikutnya"
L_HANDLE, L_DIAG_C, L_DIAG_R, L_ANN = "✅ Tandai ditangani", "\U0001fa7a Diagnosa pelanggan", "\U0001f504 Hasil diagnosa", "\U0001f4e3 Umumkan gangguan"
L_ANN_EDIT, L_ANN_SEND = "✏️ Ubah teks", "\U0001f4e8 Kirim pengumuman"
L_SEARCH, L_REMIND, L_INBOX, L_REPLY = "\U0001f50d Cari pelanggan", "\U0001f9fe Kirim pengingat", "\U0001f4e5 Kotak masuk", "✍️ Balas"
L_RETRY = "\U0001f501 Kirim ulang WA gagal"
# Laporan & perintah pelanggan plugin noc (dipanggil langsung lewat COMMANDS-nya): label -> nama perintah.
NET_CMDS = {"\U0001f4ca Ringkasan": "ringkas", "\U0001f534 Offline": "offline", "\U0001f526 Sinyal lemah": "lemah",
            "\U0001f4e1 Router": "router", "\U0001f3e2 OLT & PON": "olt", "\U0001f50c Koneksi sistem": "koneksi",
            "\U0001f4b3 Tunggakan": "tunggakan", "⛔ Isolir": "isolir"}
CARD_CMDS = {"\U0001f50d Cek lengkap": "cek", "\U0001f9ed Penyebab": "penyebab", "\U0001f4f6 Redaman": "optik",
             "\U0001f3d3 Ping": "ping", "\U0001f4dc Riwayat": "riwayat"}
L_CSV = "\U0001f4c4 Ekspor offline CSV"
# Alur bertahap milik plugin noc (pesan baru dengan menunya sendiri, hanya pemilik): label -> aksi _tg_do plugin noc.
NOC_FLOW = {"\U0001f514 Notifikasi WA": "notif", "\U0001f465 Kelola grup": "grup", "\U0001f4e3 Kirim ke grup": "kirim"}
L_NOTIF, L_GROUPS, L_TOGROUP = NOC_FLOW
L_NBC = "\U0001f4f1 Nomor bot"
_ITEM = re.compile(r"^(\d+)\. (\U0001f6a8|\U0001f464|\U0001f4ac) ")  # "3. 👤 Budi": butir daftar ke-3
PAGE = 5
ANNOUNCE_GAP_S, ANNOUNCE_MAX, ANNOUNCE_EVERY_S = 8, 150, 1800
LABELS = {S_INC, S_CUS, S_BILL, S_WA, L_REFRESH, L_CLEAN, L_KEEP, L_NET, L_PREV, L_NEXT, L_HANDLE, L_DIAG_C, L_DIAG_R, L_ANN,
          L_ANN_EDIT, L_ANN_SEND, L_SEARCH, L_REMIND, L_INBOX, L_REPLY, L_RETRY, L_CSV, L_NBC, *NET_CMDS, *CARD_CMDS, *NOC_FLOW}
KINDS = {"cust", "reply", "ann_text", "keep_h"}  # input ketik milik panel

_ctx: dict[str, dict[str, Any]] = {}  # chat -> daftar & pilihan terakhir (insiden, pelanggan, chat WA, pengumuman)
_panel: dict[str, int] = {}  # chat -> message_id panel aktif
_long: dict[str, str] = {}  # hash -> label yang terlalu panjang untuk callback_data
_locks: dict[str, threading.Lock] = {}
_APP: dict[str, Any] = {"id": None}


def _p() -> Any:
    return sys.modules[__package__]


def _a() -> Any:
    return _p().admin


def ctx(chat: str) -> dict[str, Any]:
    return _ctx.setdefault(chat, {})


def _head(crumb: str, note: str = "") -> str:
    return ((note + "\n\n") if note else "") + f"\U0001f3e0 › {crumb}\n"


# ---------- Telegram ----------

def tg(method: str, **params: Any) -> Any:
    """Panggil Bot API. Hasil `result`, True untuk "message is not modified", None bila gagal."""
    token = _a()._env("TELEGRAM_BOT_TOKEN")
    req = urllib.request.Request(f"https://api.telegram.org/bot{token}/{method}", data=json.dumps(params).encode(),
                                 headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=15) as res:
            return json.load(res).get("result")
    except urllib.error.HTTPError as exc:
        desc = exc.read().decode(errors="replace")[:200]
        if "not modified" in desc:
            return True
        logger.info("bot-pelanggan/panel: %s gagal: %s", method, desc)
    except (urllib.error.URLError, OSError, ValueError) as exc:
        logger.warning("bot-pelanggan/panel: %s gagal: %s", method, exc)
    return None


def cb_data(label: str) -> str:
    if len(label.encode()) <= 60:
        return "adm:" + label
    h = hashlib.sha1(label.encode()).hexdigest()[:16]
    if len(_long) > 2000:
        _long.clear()
    _long[h] = label
    return "adm:#" + h


def label_of(data: str) -> Optional[str]:
    body = data[4:]
    return _long.get(body[1:]) if body.startswith("#") else body


def keyboard(rows: list[list[str]]) -> dict[str, Any]:
    return {"inline_keyboard": [[{"text": t, "callback_data": cb_data(t)} for t in r] for r in rows if r]}


def send(chat: str, text: str, rows: list[list[str]]) -> Optional[int]:
    """Pesan baru bertombol inline (notifikasi, laporan pagi). message_id dicatat untuk petugas kebersihan."""
    return _new(chat, text, rows)


def _new(chat: str, text: str, rows: list[list[str]]) -> Optional[int]:
    body: dict[str, Any] = {"chat_id": chat, "text": _a()._cut(text)}
    if rows:
        body["reply_markup"] = keyboard(rows)
    res = tg("sendMessage", **body)
    mid = res.get("message_id") if isinstance(res, dict) else None
    if mid:
        mark(chat, mid)
    return mid


def show(chat: str, step: tuple, mid: Optional[int] = None, typed: Optional[int] = None) -> None:
    """Tampilkan hasil langkah di panel: ubah pesan `mid`/panel aktif; bila tak bisa, kirim panel baru & hapus yang lama."""
    text, rows = step[0], step[1]
    for phone, msg in (step[2] if len(step) > 2 else []):  # pesan WA ikutan (mis. pelanggan diberi tahu sesi ditutup)
        wa_send(phone, msg)
    c = ctx(chat)
    fresh = c.pop("fresh", False)
    old = _panel.get(chat)
    target = None if fresh else (mid or old)
    ok = bool(target) and tg("editMessageText", chat_id=chat, message_id=target, text=_a()._cut(text),
                             reply_markup=keyboard(rows)) is not None
    if not ok:
        if fresh:  # buang keyboard balasan lama (menu plugin noc) dari area ketik
            tmp = tg("sendMessage", chat_id=chat, text="⌛", reply_markup={"remove_keyboard": True})
            if isinstance(tmp, dict):
                tg("deleteMessage", chat_id=chat, message_id=tmp["message_id"])
        target = _new(chat, text, rows)
        if target:
            tg("pinChatMessage", chat_id=chat, message_id=target, disable_notification=True)
            if old and old != target:
                tg("deleteMessage", chat_id=chat, message_id=old)
    if target:
        _panel[chat] = target
        _remember_panel(chat, target)
    if typed:
        tg("deleteMessage", chat_id=chat, message_id=typed)


def flash(chat: str, text: str) -> None:
    """Status sementara di panel (proses lama), tanpa tombol."""
    if chat in _panel:
        tg("editMessageText", chat_id=chat, message_id=_panel[chat], text=text)


def _lock(chat: str) -> threading.Lock:
    return _locks.setdefault(chat, threading.Lock())


def on_text(chat: str, uid: str, role: str, text: str, typed: Optional[int]) -> None:
    with _lock(chat):
        try:
            step = _p()._tg_step(chat, uid, role, text)
        except Exception as exc:  # noqa: BLE001 - pengguna harus tahu perintahnya gagal
            logger.exception("bot-pelanggan/panel: langkah gagal")
            step = home(role, f"❌ Gagal: {exc}")
        if step:
            show(chat, step, typed=typed)


def on_callback(q: dict[str, Any]) -> None:
    uid, msg = str((q.get("from") or {}).get("id", "")), q.get("message") or {}
    chat, mid = str((msg.get("chat") or {}).get("id", "")), msg.get("message_id")
    role = _a().role_of(uid)
    if not role or chat != uid:
        tg("answerCallbackQuery", callback_query_id=q.get("id"), text="⛔ Tidak diizinkan", show_alert=True)
        return
    label = label_of(str(q.get("data", "")))
    if not label:
        tg("answerCallbackQuery", callback_query_id=q.get("id"), text="Tombol kedaluwarsa, ketik /menu", show_alert=True)
        return
    tg("answerCallbackQuery", callback_query_id=q.get("id"), text="⏳ Memproses…")
    with _lock(chat):
        if label != _p().LBL_CANCEL:  # tombol lain = tinggalkan isian ketik yang sedang ditunggu
            _a()._await.pop(chat, None)
            _p()._tg_await.pop(chat, None)
        _panel[chat] = mid or _panel.get(chat, 0)
        try:
            step = _p()._tg_step(chat, uid, role, label) or home(role)
        except Exception as exc:  # noqa: BLE001
            logger.exception("bot-pelanggan/panel: tombol %s gagal", label)
            step = home(role, f"❌ Gagal: {exc}")
        show(chat, step, mid=mid)


async def _on_cb_async(update: Any, context: Any) -> None:
    q = update.callback_query
    if q is not None and str(q.data or "").startswith("adm:"):
        await asyncio.to_thread(on_callback, q.to_dict())
        from telegram.ext import ApplicationHandlerStop
        raise ApplicationHandlerStop


def install() -> None:
    """Pasang penangan tombol 'adm:*' di aplikasi Telegram Hermes (aman diulang) + catat kiriman plugin noc."""
    run = getattr(sys.modules.get("gateway.run"), "_gateway_runner_ref", lambda: None)()
    ad = next((a for pl, a in (getattr(run, "adapters", None) or {}).items()
               if str(getattr(pl, "value", pl)).lower() == "telegram"), None)
    app = getattr(ad, "_app", None)
    if app is not None and _APP["id"] != id(app):
        from telegram.ext import CallbackQueryHandler
        app.add_handler(CallbackQueryHandler(_on_cb_async, pattern=r"^adm:"), group=-1)
        _APP["id"] = id(app)
        logger.warning("bot-pelanggan/panel: tombol inline admin terpasang")
    noc = sys.modules.get("hermes_plugins.noc")
    orig = getattr(noc, "_tg_api", None)
    if orig is not None and not getattr(orig, "_marked", False):
        def wrapped(method: str, **p: Any) -> Any:
            res = orig(method, **p)
            mid = ((res or {}).get("result") or {}).get("message_id") if isinstance(res, dict) else None
            if mid and method.startswith("send") and _a().role_of(str(p.get("chat_id", ""))):
                mark(str(p["chat_id"]), mid)
            return res
        wrapped._marked = True  # type: ignore[attr-defined]
        noc._tg_api = wrapped


def is_panel_text(chat: str, text: str) -> bool:
    P = _p()
    pending = _a()._await.get(chat)
    return (text in LABELS or text in (P.LBL_HOME, P.LBL_SET, "/start", "/menu") or text.lower() == "menu"
            or bool(_ITEM.match(text)) or bool(pending and pending[0] in KINDS))


# ---------- Petugas kebersihan chat ----------

def keep_hours() -> int:
    v = _a()._env("NOC_TG_KEEP_HOURS", "12")
    return min(47, max(1, int(v))) if v.isdigit() else 12


def _jan(st: dict[str, Any], chat: str) -> dict[str, Any]:
    return st.setdefault("jan", {}).setdefault(chat, {"marks": [], "done": 0, "keep": [], "panel": 0})


def mark(chat: str, mid: Any, keep: bool = False) -> None:
    """Catat titik (nomor pesan, waktu) chat pribadi; `keep` = jangan dihapus petugas kebersihan (CSV)."""
    try:
        mid = int(mid)
    except (TypeError, ValueError):
        return
    A = _a()
    with A._state_lock:
        st = A._load_state()
        j = _jan(st, chat)
        if not j["marks"] or mid > j["marks"][-1][0]:
            j["marks"] = (j["marks"] + [[mid, time.time()]])[-500:]
        if keep:
            j["keep"] = (j["keep"] + [mid])[-50:]
        A._save_state(st)


def _remember_panel(chat: str, mid: int) -> None:
    A = _a()
    with A._state_lock:
        st = A._load_state()
        _jan(st, chat)["panel"] = mid
        A._save_state(st)
    mark(chat, mid)


def janitor_cycle(now: Optional[float] = None, only: Optional[str] = None) -> int:
    """Hapus pesan lama. `only` = bersihkan chat itu sekarang juga (semua kecuali panel). Jumlah nomor yang dicoba."""
    now, A = now or time.time(), _a()
    cut_t = now - keep_hours() * 3600
    with A._state_lock:
        st = A._load_state()
        jobs = []
        for chat, j in st.get("jan", {}).items():
            if only and chat != only:
                continue
            marks = j["marks"]
            hi = max([m for m, _ in marks] + [j["panel"]]) if only else max((m for m, t in marks if t <= cut_t), default=0)
            recent = [m for m, t in marks if t > now - 47 * 3600]  # > 48 jam: Telegram menolak
            lo = max(j["done"] + 1, min(recent, default=hi + 1)) if not j["done"] else j["done"] + 1
            lo = max(lo, hi - 5000)  # shortcut: maks 5000 nomor per siklus; sisa ikut siklus berikutnya
            if hi < lo:
                continue
            protect = {j["panel"], _panel.get(chat, 0)} | (set() if only else set(j["keep"]))
            jobs.append((chat, [i for i in range(lo, hi + 1) if i not in protect]))
            j["done"] = hi
            j["marks"] = [m for m in marks if m[0] > hi]
            j["keep"] = [k for k in j["keep"] if k > hi]
        A._save_state(st)
    total = 0
    for chat, ids in jobs:
        for i in range(0, len(ids), 100):
            if tg("deleteMessages", chat_id=chat, message_ids=ids[i:i + 100]) is None:
                logger.info("bot-pelanggan/panel: sebagian pesan %s tidak bisa dihapus (terlalu lama?)", chat)
            total += len(ids[i:i + 100])
    return total


# ---------- Sumber data ----------

def noc_cmd(name: str, arg: str = "") -> str:
    """Jalankan perintah plugin noc (laporan/pelanggan) -> teks polos."""
    noc = sys.modules.get("hermes_plugins.noc")
    if noc is None or name not in getattr(noc, "COMMANDS", {}):
        return f"❌ Perintah {name} tidak tersedia (plugin noc tidak termuat)."
    try:
        out = noc._safe(noc.COMMANDS[name][0])(arg)
    except Exception as exc:  # noqa: BLE001 - satu laporan gagal tidak boleh merusak panel
        return f"❌ {name} gagal: {exc}"
    return re.sub(r"\*([^*\n]+)\*", r"\1", str(out))


def wa_send(phone: str, text: str) -> Optional[str]:
    """Kirim teks WA lewat bridge. None bila berhasil, selain itu pesan kesalahan."""
    P = _p()
    try:
        P._bridge("/send", {"chatId": P._jid(phone), "message": text})
        return None
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return f"bridge WhatsApp gagal: {exc}"[:200]


def _wib(ms_or_iso: Any) -> str:  # angka = detik epoch, teks = ISO
    from datetime import timedelta, timezone
    wib = timezone(timedelta(hours=7))
    if isinstance(ms_or_iso, (int, float)):
        t = datetime.fromtimestamp(ms_or_iso, wib)  # alert API: detik epoch
    else:
        t = datetime.fromisoformat(str(ms_or_iso).replace("Z", "+00:00")).astimezone(wib)
    return t.strftime("%d/%m %H.%M")


# ---------- Beranda ----------

def home(role: str, note: str = "") -> tuple[str, list[list[str]]]:
    A = _a()
    d, err = A._noc("GET", "/api/bot/report?range=day")
    gw = A.gateway_state()
    lines = [f"\U0001f3e0 NOC · {datetime.now(A.WIB).strftime('%d/%m %H.%M')} WIB · peran {role}"]
    if d:
        if role != "kasir":
            lines.append(f"\U0001f465 {d['customers']['total']} pelanggan · \U0001f534 {d['customers']['offline']} offline · "
                         f"\U0001f6a8 {d['alerts']['active']} alert aktif")
        if role != "teknisi":
            lines.append(f"\U0001f4b3 Tunggakan {d['unpaid']['count']} invoice · {A._rp(d['unpaid']['total'])}")
        lines.append(f"\U0001f4ac WhatsApp {gw.get('whatsapp', '?')} · kirim kemarin {d['whatsapp']['sent']}, gagal {d['whatsapp']['failed']}")
    else:
        lines.append(err)
    rows = {"pemilik": [[S_INC, S_CUS], [S_BILL, S_WA], [A.L_SRV, _p().LBL_SET]],
            "teknisi": [[S_INC, S_CUS], [A.L_SRV, A.L_DIAG]],
            "kasir": [[S_BILL, S_CUS]]}[role]
    return ((note + "\n\n") if note else "") + "\n".join(lines), [*rows, [L_REFRESH, L_CLEAN]]


# ---------- Insiden ----------

def inc_view(chat: str, page: int = 0, note: str = "") -> tuple[str, list[list[str]]]:
    A, P = _a(), _p()
    data, err = A._noc("GET", f"/api/alerts?status=active&limit={PAGE}&offset={page * PAGE}")
    if data is None:
        return _head(S_INC, note) + err, [[L_NET], [P.LBL_HOME]]
    total = 0
    try:  # total untuk navigasi halaman ada di meta, bukan data
        total = int(P._noc_request("GET", "/api/alerts?status=active&limit=1")["meta"]["total"])
    except Exception:  # noqa: BLE001
        total = len(data) + page * PAGE
    c = ctx(chat)
    c.update(inc=data, pg=("inc", page))
    lines = [f"{page * PAGE + i}. [{a['severity']}] {a.get('title') or a['type']} · sejak {_wib(a['startedAt'])}"
             for i, a in enumerate(data, 1)]
    body = (f"{total} alert aktif:\n" + "\n".join(lines)) if lines else "✅ Tidak ada alert aktif."
    rows = [[f"{page * PAGE + i}. \U0001f6a8 {(a.get('title') or a['type'])[:40]}"] for i, a in enumerate(data, 1)]
    nav = ([L_PREV] if page else []) + ([L_NEXT] if (page + 1) * PAGE < total else [])
    return _head(S_INC, note) + body, [*rows, *([nav] if nav else []), [L_NET], [P.LBL_HOME]]


def inc_detail(chat: str, role: str, note: str = "") -> tuple[str, list[list[str]]]:
    a = ctx(chat).get("alert")
    if not a:
        return inc_view(chat, 0, "⌛ Pilihan kedaluwarsa.")
    ctx(chat)["src"] = "inc"
    lines = [f"{a.get('title') or a['type']}", f"Jenis: {a['type']} · tingkat {a['severity']}",
             f"Sejak: {_wib(a['startedAt'])} WIB", a.get("message") or ""]
    if a.get("offlineCause"):
        lines.append(f"Penyebab (bukti OLT): {a['offlineCause']}")
    rows = [[L_HANDLE]] + ([[L_DIAG_C]] if a.get("customerId") else []) \
        + ([[L_ANN]] if a.get("routerId") and role == "pemilik" else []) + [[S_INC, _p().LBL_HOME]]
    return _head(f"{S_INC} › detail", note) + "\n".join(x for x in lines if x), rows


def _diag_text(run: dict[str, Any]) -> str:
    if run.get("status") in ("queued", "running"):
        return f"\U0001fa7a Diagnosa {run.get('customerName') or ''} masih {run['status']}… tekan {L_DIAG_R}."
    if run.get("status") == "failed":
        return f"❌ Diagnosa gagal: {run.get('error') or '-'}"
    scope = {"own": "pelanggan sendiri", "shared": "gangguan bersama", "unknown": "belum pasti"}.get(run.get("verdictScope") or "", "-")
    return (f"\U0001fa7a Hasil diagnosa {run.get('customerName') or run.get('pppoeUsername') or ''}\n"
            f"Lapisan: {run.get('verdictLayer') or 'normal (semua lapisan aman)'} · cakupan: {scope}\n"
            f"{run.get('verdictDetail') or ''}")


def diag_start(chat: str, customer_id: str) -> str:
    A = _a()
    run, err = A._noc("POST", "/api/anomalies/diagnostics", {"customerId": customer_id})
    if run is None:
        return err
    ctx(chat)["run"] = run["id"]
    for _ in range(6):  # tunggu sebentar; selebihnya tombol "Hasil diagnosa"
        if run.get("status") in ("done", "failed"):
            break
        time.sleep(5)
        run = A._noc("GET", f"/api/anomalies/diagnostics/{run['id']}")[0] or run
    return _diag_text(run)


# ---------- Pengumuman gangguan ----------

def ann_default() -> str:
    s, _ = _a()._noc("GET", "/api/bot/settings")
    brand = (s or {}).get("brand") or "Tim NOC"
    return ("\U0001f4e2 Info Gangguan\nHalo Kak, saat ini ada gangguan jaringan di area Kakak dan tim teknisi kami sedang "
            f"menanganinya. Mohon maaf atas ketidaknyamanannya \U0001f64f Kami kabari lagi setelah normal.\n\n— {brand}")


def ann_view(chat: str, note: str = "") -> tuple[str, list[list[str]]]:
    ann = ctx(chat).get("ann")
    if not ann:
        return inc_view(chat, 0, "⌛ Pengumuman kedaluwarsa.")
    names = ", ".join(r["name"] for r in ann["to"][:8]) + (" …" if len(ann["to"]) > 8 else "")
    return (_head(f"{S_INC} › pengumuman", note) + f"Penerima: {len(ann['to'])} pelanggan (nomor utama bot): {names}\n\n"
            f"Teks:\n{ann['text']}"), [[L_ANN_SEND], [L_ANN_EDIT], [S_INC, _p().LBL_HOME]]


def _ann_run(chat: str, uid: str, to: list[dict[str, str]], text: str) -> None:
    ok, fail = 0, 0
    for r in to:
        err = wa_send(r["phone"], text)
        if err:
            fail += 1
        else:
            ok += 1
            _p()._record_reply(r["phone"], text)
        time.sleep(ANNOUNCE_GAP_S)  # kiriman massal beruntun berisiko nomor bot diblokir WhatsApp
    _a()._audit(uid, "pemilik", "announce_done", f"{ok} terkirim", failed=fail)
    send(chat, f"\U0001f4e3 Pengumuman selesai: {ok} terkirim, {fail} gagal.", [[_p().LBL_HOME]])


# ---------- Pelanggan ----------

def cus_view(chat: str, note: str = "") -> tuple[str, list[list[str]]]:
    P, A = _p(), _a()
    A._await[chat] = ("cust", time.time())
    rows = [[k for k in NET_CMDS if NET_CMDS[k] in ("offline", "lemah")], [k for k in NET_CMDS if NET_CMDS[k] in ("isolir", "tunggakan")]]
    return _head(S_CUS, note) + "Ketik nama pelanggan atau ID PPPoE:", [*rows, [P.LBL_HOME]]


def cus_list(chat: str, q: str) -> tuple[str, list[list[str]]]:
    d, err = _a()._noc("GET", f"/api/bot/search?q={urllib.parse.quote(q)}")
    if d is None:
        return cus_view(chat, err)
    found = d["customers"][:PAGE]
    ctx(chat)["cust"] = found
    if not found:
        return cus_view(chat, f"\U0001f50d Tidak ada pelanggan yang cocok dengan \"{q}\".")
    if len(found) == 1:
        ctx(chat)["card"] = found[0]
        return card(chat, _a().role_of(chat) or "pemilik")
    return _head(f"{S_CUS} › \"{q}\"") + "Pilih pelanggan:", \
        [*([f"{i}. \U0001f464 {c['name'][:40]}"] for i, c in enumerate(found, 1)), [L_SEARCH, _p().LBL_HOME]]


def card_rows(role: str) -> list[list[str]]:
    cmds = list(CARD_CMDS)
    if role == "kasir":
        return [[L_REMIND], [L_SEARCH, _p().LBL_HOME]]
    rows = [cmds[0:2], cmds[2:4], [cmds[4], L_DIAG_C]]
    if role == "pemilik":
        rows.append([L_REMIND, L_NBC])
    return [*rows, [L_SEARCH, _p().LBL_HOME]]


def card(chat: str, role: str, note: str = "", body: str = "") -> tuple[str, list[list[str]]]:
    c = ctx(chat).get("card")
    if not c:
        return cus_view(chat, "⌛ Pilihan kedaluwarsa, cari lagi.")
    ctx(chat)["src"] = "card"
    u, net = c["unpaid"], ("\U0001f7e2 online" if c["online"] else "\U0001f534 offline")
    info = (f"{c['name']} ({c['code']})\n{net} · billing {c['billing']} · "
            f"nomor bot {c['botPhones']}/3" + (f"\nTunggakan {u['n']} invoice · {_a()._rp(u['total'])}" if u["n"] else ""))
    return _head(f"{S_CUS} › {c['name'][:30]}", note) + (body or info), card_rows(role)


def remind_send(code: str) -> str:
    """Kirim pengingat tagihan (gambar invoice + teks) ke pelanggan lewat bridge."""
    A, P = _a(), _p()
    r, err = A._noc("GET", f"/api/bot/customers/{urllib.parse.quote(code)}/reminder")
    if r is None:
        return err
    path = f"/tmp/remind-{r['invoiceCode'].replace('/', '_')}.png"
    try:
        Path(path).write_bytes(P._noc_raw("GET", f"/api/bot/invoices/{urllib.parse.quote(r['invoiceCode'])}/image"))
        P._bridge("/send-media", {"chatId": P._jid(r["phone"]), "filePath": path, "mediaType": "image", "caption": r["caption"]})
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return f"❌ Pengingat gagal dikirim: {exc}"[:200]
    finally:
        Path(path).unlink(missing_ok=True)
    P._record_reply(r["phone"], r["caption"])
    return f"✅ Pengingat {r['invoiceCode']} terkirim ke {r['phone']}."


# ---------- WhatsApp ----------

def wa_view(note: str = "") -> tuple[str, list[list[str]]]:
    A, P = _a(), _p()
    gw = A.gateway_state()
    ob, err = A._noc("GET", "/api/bot/outbox/stats")
    lines = [f"Status: WhatsApp {gw.get('whatsapp', '?')} · Telegram {gw.get('telegram', '?')}"]
    lines.append(f"Antrean 24 jam: terkirim {ob['last24h']['sent']} · gagal {ob['last24h']['failed']} · menunggu {ob['pendingTotal']}"
                 if ob else f"Antrean: {err}")
    failed = bool(ob and ob["last24h"]["failed"])
    return _head(S_WA, note) + "\n".join(lines), \
        [[L_INBOX, P.LBL_SES], [P.LBL_OP, P.LBL_NB], [L_NOTIF, L_GROUPS], [L_TOGROUP], *([[L_RETRY]] if failed else []), [P.LBL_HOME]]


def inbox_view(chat: str, page: int = 0, note: str = "") -> tuple[str, list[list[str]]]:
    d, err = _a()._noc("GET", "/api/bot/chats")
    if d is None:
        return wa_view(err)
    c = ctx(chat)
    c.update(chats=d, pg=("inbox", page))
    part = d[page * PAGE:(page + 1) * PAGE]
    lines = []
    for i, r in enumerate(part, page * PAGE + 1):
        last = r.get("last") or {}
        who = {"u": "pelanggan", "b": "bot", "a": "petugas"}.get(last.get("r", ""), "-")
        flag = "⏸ " if r["paused"] else ("⏳ " if r["waiting"] else "")
        lines.append(f"{i}. {flag}{r.get('name') or r['phone']} · {_wib(last['at']) if last.get('at') else '-'} ({who}): "
                     f"{(last.get('t') or '')[:70]}")
    nav = ([L_PREV] if page else []) + ([L_NEXT] if (page + 1) * PAGE < len(d) else [])
    body = "Chat 24 jam terakhir (⏳ menunggu balasan, ⏸ ditangani petugas):\n" + "\n".join(lines) if lines \
        else "Tidak ada chat pelanggan 24 jam terakhir."
    return _head(f"{S_WA} › kotak masuk", note) + body, \
        [*([f"{i}. \U0001f4ac {(r.get('name') or r['phone'])[:40]}"] for i, r in enumerate(part, page * PAGE + 1)),
         *([nav] if nav else []), [S_WA, _p().LBL_HOME]]


def chat_view(chat: str, note: str = "") -> tuple[str, list[list[str]]]:
    r, P = ctx(chat).get("chat"), _p()
    if not r:
        return inbox_view(chat, 0, "⌛ Pilihan kedaluwarsa.")
    last = r.get("last") or {}
    return _head(f"{S_WA} › {(r.get('name') or r['phone'])[:30]}", note) + \
        (f"{r.get('name') or '-'} · {r['phone']}\nPesan terakhir: {last.get('t') or '-'}"), \
        [[L_REPLY], *([[P.PFX_SES_CLOSE + r["phone"]]] if r["paused"] else []), [L_INBOX, P.LBL_HOME]]


def reply_send(chat: str, uid: str, text: str) -> str:
    r, A, P = ctx(chat).get("chat"), _a(), _p()
    if not r:
        return "⌛ Pilihan kedaluwarsa."
    _, err = A._noc("POST", "/api/bot/sessions", {"phone": r["phone"], "action": "pause"})  # bot diam agar tidak menyela
    if err:
        return err
    err = wa_send(r["phone"], text)
    if err:
        return "❌ " + err
    r["paused"] = True
    P._record_reply(r["phone"], text)
    A._audit(uid, "pemilik", "wa_reply", r["phone"])
    return f"✅ Terkirim ke {r['phone']}. Bot diam 60 menit; tekan Tutup sesi bila selesai."


# ---------- Router langkah panel ----------

def _need(role: str, *roles: str) -> bool:
    return role in roles


def confirmed(chat: str, uid: str, role: str, key: str) -> tuple[str, list[list[str]]]:
    """Aksi panel setelah ✅ Ya (dipanggil admin._confirmed)."""
    A = _a()
    if key.startswith("alert:") and _need(role, "pemilik", "teknisi"):
        _, err = A._noc("POST", f"/api/alerts/{key[6:]}/handle")
        A._audit(uid, role, "alert_handled", key[6:])
        return inc_view(chat, 0, err or "✅ Alert ditandai ditangani.")
    if key.startswith("remind:") and _need(role, "pemilik", "kasir"):
        note = remind_send(key[7:])
        A._audit(uid, role, "reminder", key[7:], result=note)
        return card(chat, role, note)
    if key == "ann:send" and role == "pemilik":
        ann = ctx(chat).pop("ann", None)
        if not ann:
            return inc_view(chat, 0, "⌛ Pengumuman kedaluwarsa.")
        with A._state_lock:
            st = A._load_state()
            wait = int(st.get("ann_at", 0) + ANNOUNCE_EVERY_S - time.time())
            if wait <= 0:
                st["ann_at"] = time.time()
                A._save_state(st)
        if wait > 0:
            return inc_view(chat, 0, f"⏳ Pengumuman berikutnya baru boleh {wait // 60 + 1} menit lagi.")
        to = ann["to"][:ANNOUNCE_MAX]
        A._audit(uid, role, "announce", ann["where"], recipients=len(to))
        threading.Thread(target=_ann_run, args=(chat, uid, to, ann["text"]), daemon=True).start()
        return inc_view(chat, 0, f"\U0001f4e3 Mengirim ke {len(to)} pelanggan di latar (±{len(to) * ANNOUNCE_GAP_S // 60 + 1} menit).")
    return home(role, "⛔ Tidak diizinkan.")


def _on_input(chat: str, uid: str, role: str, kind: str, text: str) -> tuple[str, list[list[str]]]:
    A = _a()
    if kind == "cust":
        return cus_list(chat, text.strip()[:60])
    if kind == "reply" and role == "pemilik":
        return chat_view(chat, reply_send(chat, uid, text[:4000]))
    if kind == "ann_text" and role == "pemilik" and ctx(chat).get("ann"):
        ctx(chat)["ann"]["text"] = text[:1500]
        return ann_view(chat, "✅ Teks diubah.")
    if kind == "keep_h" and role == "pemilik":
        if not text.strip().isdigit() or not 1 <= int(text) <= 47:
            return A.cfg_view("❌ Isi angka jam 1–47.")
        A._save_env("NOC_TG_KEEP_HOURS", text.strip())
        A._audit(uid, role, "keep_hours", text.strip())
        return A.cfg_view(f"✅ Pesan lebih tua dari {text.strip()} jam dihapus otomatis.")
    return home(role, "⛔ Tidak diizinkan.")


def step(chat: str, uid: str, role: str, text: str) -> Optional[tuple]:
    """Langkah panel -> (teks, tombol). None = bukan untuk panel (lanjut ke menu admin/pengaturan)."""
    A, P = _a(), _p()
    c = ctx(chat)
    if text in (P.LBL_HOME, "/start", "/menu") or text.lower() == "menu":
        A._await.pop(chat, None)
        c["fresh"] = text != P.LBL_HOME  # perintah ketik = panel baru di bawah; tombol Menu = ganti isi panel
        return home(role)
    if text == L_REFRESH:
        return home(role)
    if text == L_CLEAN:
        n = janitor_cycle(only=chat)
        return home(role, f"\U0001f9f9 Chat dibersihkan ({n} nomor pesan diperiksa; pesan > 48 jam tidak bisa dihapus bot).")
    pending = A._await.get(chat)
    if text == P.LBL_CANCEL and not pending and chat not in A._confirm and chat not in P._tg_await:
        return home(role, "Dibatalkan.")  # tombol Batal di panel lama: tidak ada yang ditunggu
    if pending and pending[0] in KINDS and text != P.LBL_CANCEL and not text.startswith("/"):
        A._await.pop(chat, None)
        return _on_input(chat, uid, role, pending[0], text)
    m = _ITEM.match(text)
    if m:
        n, kind = int(m.group(1)) - 1, m.group(2)
        if kind == "\U0001f6a8" and _need(role, "pemilik", "teknisi"):
            items, page = c.get("inc") or [], c.get("pg", ("", 0))[1]
            i = n - page * PAGE
            if not 0 <= i < len(items):
                return inc_view(chat, 0, "⌛ Daftar sudah berubah.")
            c["alert"] = items[i]
            return inc_detail(chat, role)
        if kind == "\U0001f464":
            items = c.get("cust") or []
            if not 0 <= n < len(items):
                return cus_view(chat, "⌛ Daftar kedaluwarsa, cari lagi.")
            c["card"] = items[n]
            return card(chat, role)
        if kind == "\U0001f4ac" and role == "pemilik":
            items = c.get("chats") or []
            if not 0 <= n < len(items):
                return inbox_view(chat, 0, "⌛ Daftar sudah berubah.")
            c["chat"] = items[n]
            return chat_view(chat)
        return home(role, "⛔ Menu ini bukan untuk peran Anda.")
    if text in (L_PREV, L_NEXT):
        kind, page = c.get("pg", ("", 0))
        page = max(0, page + (1 if text == L_NEXT else -1))
        if kind == "inc" and _need(role, "pemilik", "teknisi"):
            return inc_view(chat, page)
        if kind == "inbox" and role == "pemilik":
            return inbox_view(chat, page)
        return home(role)
    # Menu per bagian (peran dicek per bagian)
    if text in (S_INC, L_NET, L_HANDLE, L_DIAG_R, L_CSV) or (text in NET_CMDS and NET_CMDS[text] not in ("tunggakan", "isolir")):
        if not _need(role, "pemilik", "teknisi"):
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        if text == S_INC:
            return inc_view(chat)
        if text == L_NET:
            keys = [k for k, v in NET_CMDS.items() if v not in ("tunggakan", "isolir")]
            return _head(f"{S_INC} › laporan jaringan") + "Pilih laporan:", \
                [keys[0:2], keys[2:4], keys[4:6], [L_CSV], [S_INC, P.LBL_HOME]]
        if text == L_CSV:
            noc = sys.modules.get("hermes_plugins.noc")
            if noc is None:
                return home(role, "❌ Plugin noc tidak termuat.")
            noc._tg_csv(chat)
            return home(role, "\U0001f4c4 CSV pelanggan offline dikirim di atas.")
        if text == L_HANDLE:
            a = c.get("alert")
            return A._ask_confirm(chat, f"alert:{a['id']}", "tandai alert ditangani") if a else inc_view(chat)
        if text == L_DIAG_R:
            run, err = A._noc("GET", f"/api/anomalies/diagnostics/{c.get('run', '')}") if c.get("run") else (None, "⌛ Belum ada diagnosa.")
            body = _diag_text(run) if run else err
            if c.get("src") == "card":
                return card(chat, role, body)
            return _head(S_INC) + body, [[L_DIAG_R], [S_INC, P.LBL_HOME]]
        return _head(f"{S_INC} › laporan jaringan") + noc_cmd(NET_CMDS[text]), [[L_NET], [S_INC, P.LBL_HOME]]
    if text == L_DIAG_C:
        if not _need(role, "pemilik", "teknisi"):
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        src = c.get("src")
        cust_id = (c.get("card") or {}).get("id") if src == "card" else (c.get("alert") or {}).get("customerId")
        if not cust_id:
            return home(role, "⌛ Pilih pelanggan dulu.")
        flash(chat, "⏳ Mendiagnosa pelanggan (router, ONT, billing, log)… ±30 detik")
        res = diag_start(chat, cust_id)
        return card(chat, role, res) if src == "card" else (_head(f"{S_INC} › diagnosa") + res, [[L_DIAG_R], [S_INC, P.LBL_HOME]])
    if text in (L_ANN, L_ANN_SEND, L_ANN_EDIT):
        if role != "pemilik":
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        if text == L_ANN:
            a = c.get("alert") or {}
            if not a.get("routerId"):
                return inc_view(chat, 0, "⌛ Pilih insiden router dulu.")
            to, err = A._noc("GET", f"/api/bot/recipients?routerId={a['routerId']}")
            if to is None:
                return inc_detail(chat, role, err)
            if not to:
                return inc_detail(chat, role, "Tidak ada pelanggan dengan nomor bot di router ini.")
            c["ann"] = {"where": f"router {a['routerId']}", "to": to, "text": ann_default()}
            return ann_view(chat)
        if not c.get("ann"):
            return inc_view(chat, 0, "⌛ Pengumuman kedaluwarsa.")
        if text == L_ANN_EDIT:
            A._await[chat] = ("ann_text", time.time())
            return "Ketik teks pengumuman (maks 1500 huruf):", [[P.LBL_CANCEL]]
        return A._ask_confirm(chat, "ann:send", f"kirim pengumuman ke {len(c['ann']['to'])} pelanggan",
                              "Pesan WhatsApp dikirim ke pelanggan sungguhan, jeda 8 detik per nomor.")
    if text in (S_CUS, L_SEARCH):
        return cus_view(chat)
    if text in CARD_CMDS:
        if not _need(role, "pemilik", "teknisi"):
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        cd = c.get("card")
        if not cd:
            return cus_view(chat, "⌛ Pilih pelanggan dulu.")
        flash(chat, f"⏳ {text} {cd['name']}…")
        return card(chat, role, body=noc_cmd(CARD_CMDS[text], cd["code"]))
    if text == L_REMIND:
        if not _need(role, "pemilik", "kasir"):
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        cd = c.get("card")
        if not cd:
            return cus_view(chat, "⌛ Pilih pelanggan dulu.")
        r, err = A._noc("GET", f"/api/bot/customers/{urllib.parse.quote(cd['code'])}/reminder")
        if r is None:
            return card(chat, role, err)
        return A._ask_confirm(chat, f"remind:{cd['code']}", f"kirim pengingat {r['invoiceCode']} ke {r['phone']}",
                              "Gambar invoice + teks pengingat dikirim ke WhatsApp pelanggan.")
    if text in (S_BILL,) or (text in NET_CMDS and NET_CMDS[text] in ("tunggakan", "isolir")):
        if not _need(role, "pemilik", "kasir"):
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        keys = [k for k, v in NET_CMDS.items() if v in ("tunggakan", "isolir")]
        rows = [[P.LBL_RCPT, P.LBL_VER], [A.L_RPT_DAY, A.L_RPT_WEEK], keys, [P.LBL_HOME]]
        if text == S_BILL:
            return _head(S_BILL) + "Struk Kasir, verifikasi nomor, laporan, tunggakan & isolir.", rows
        return _head(S_BILL) + noc_cmd(NET_CMDS[text]), rows
    if text == L_NBC and role == "pemilik" and c.get("card"):
        return P._cmd_nomorbot([c["card"]["code"]]), P._nb_rows(c["card"]["code"])
    if text in (S_WA, L_INBOX, L_REPLY, L_RETRY, L_NBC, *NOC_FLOW) and role != "pemilik":
        return home(role, "⛔ Menu ini bukan untuk peran Anda.")
    if text == S_WA:
        return wa_view()
    if text == L_INBOX:
        return inbox_view(chat)
    if text == L_REPLY:
        if not c.get("chat"):
            return inbox_view(chat, 0, "⌛ Pilih chat dulu.")
        A._await[chat] = ("reply", time.time())
        return f"Ketik balasan untuk {c['chat'].get('name') or c['chat']['phone']} (dikirim lewat WA bot):", [[P.LBL_CANCEL]]
    if text in NOC_FLOW:
        noc = sys.modules.get("hermes_plugins.noc")
        if noc is None:
            return wa_view("❌ Plugin noc tidak termuat.")
        threading.Thread(target=noc._tg_press, args=(chat, noc._tg_state(chat), NOC_FLOW[text], ""), daemon=True).start()
        return wa_view(f"{text}: menunya dibuka di pesan baru di bawah.")
    if text == L_RETRY:
        return A._ask_confirm(chat, "act:retry_wa", A.ACTIONS["retry_wa"][0])
    if text == P.LBL_SET:
        A._await.pop(chat, None)
        return A.cfg_view() if role == "pemilik" else home(role, "⛔ Menu ini bukan untuk peran Anda.")
    if text == L_KEEP:
        if role != "pemilik":
            return home(role, "⛔ Menu ini bukan untuk peran Anda.")
        A._await[chat] = ("keep_h", time.time())
        return f"Pesan lebih tua dari berapa jam dihapus otomatis? (1–47, sekarang {keep_hours()})", [[P.LBL_CANCEL]]
    return None
