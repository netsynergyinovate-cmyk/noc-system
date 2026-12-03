"""Bot WhatsApp pelanggan ISP di Hermes yang sama dengan asisten operator NOC.

Hook `pre_gateway_dispatch` (jalan SEBELUM auth & agent; Hermes memanggilnya sinkron di event loop):
  - operator (WHATSAPP_ALLOWED_USERS) -> None: tetap ke plugin `noc` + agent seperti biasa.
  - grup                              -> None: tidak disentuh.
  - nomor di NOC_BOT_IGNORE           -> skip (diam).
  - pelanggan / calon pelanggan       -> skip SEKARANG, lalu task async:
        POST /api/bot/inbound ke NOC -> reply (balas langsung) | mute | llm.
        llm: plugin memanggil model sendiri (tanpa tools) dengan soul.md + konteks NOC pengirim.
    Pelanggan tidak pernah sampai ke agent, jadi tidak pernah menyentuh tool terminal/file operator.

Nama folder `bot-pelanggan` sengaja < `noc` (Hermes memuat plugin urut abjad; hook pertama yang
mengembalikan aksi menang).
"""
from __future__ import annotations

import asyncio
import base64
import hashlib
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
from pathlib import Path
from typing import Any, Optional

from . import admin, panel  # menu Telegram admin & panel inline; memakai helper di bawah saat dipanggil

logger = logging.getLogger(__name__)

OWNER_PREFIX = "[owner reply] "
NOC_TIMEOUT_S = 120  # ganti WiFi menunggu modem membaca ulang nilai (2 band)
LLM_TIMEOUT_S = 60
SOUL = (Path(__file__).with_name("soul.md")).read_text(encoding="utf-8")
FAIL_TEXT = "🙏 Pesan Kakak sudah kami terima dan kami teruskan ke petugas. Mohon ditunggu sebentar ya, Kak, kami balas secepatnya. 😊"

_locks: dict[str, asyncio.Lock] = {}
_tasks: set[asyncio.Task] = set()


def _env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


def _digits(v: str) -> str:
    return re.sub(r"\D", "", v.split("@", 1)[0].split(":", 1)[0])


def _aliases(identifier: str) -> set[str]:
    try:
        from gateway.whatsapp_identity import expand_whatsapp_aliases
        return {a for a in expand_whatsapp_aliases(identifier) if a}
    except ImportError:  # pragma: no cover - versi Hermes lama
        d = _digits(identifier)
        return {d} if d else set()


def _phone_of(chat_id: str) -> str:
    """Nomor telepon pengirim. WhatsApp bisa memakai LID (bukan nomor); pilih alias berbentuk nomor."""
    if chat_id.endswith("@s.whatsapp.net"):
        return _digits(chat_id)
    aliases = sorted(a for a in _aliases(chat_id) if a.isdigit())
    phones = [a for a in aliases if a.startswith("62") and 10 <= len(a) <= 15]
    return (phones or aliases or [_digits(chat_id)])[0]


def _is_operator(src: Any) -> bool:
    raw = _env("WHATSAPP_ALLOWED_USERS")
    if not raw or raw == "*":
        return False
    allowed: set[str] = set()
    for entry in raw.split(","):
        if entry.strip():
            allowed |= _aliases(entry.strip())
    mine = _aliases(src.chat_id or "") | _aliases(src.user_id or "")
    return bool(allowed & mine)


def _ignored() -> set[str]:
    return {_digits(p) for p in _env("NOC_BOT_IGNORE").split(",") if p.strip()}


def _jid(target: str) -> str:
    try:
        from gateway.whatsapp_identity import to_whatsapp_jid
        return to_whatsapp_jid(target)
    except ImportError:  # pragma: no cover
        return target if "@" in target else f"{target}@s.whatsapp.net"


def _noc_request(method: str, path: str, body: Optional[dict[str, Any]] = None) -> dict[str, Any]:
    return json.loads(_noc_raw(method, path, body).decode("utf-8"))


def _noc_raw(method: str, path: str, body: Optional[dict[str, Any]] = None) -> bytes:
    base = _env("NOC_BOT_URL") or _env("NOC_API_URL")
    req = urllib.request.Request(
        f"{base.rstrip('/')}{path}",
        data=None if body is None else json.dumps(body).encode("utf-8"),
        method=method,
        headers={
            "Content-Type": "application/json",
            # Bawaan: key plugin `noc` (harus read-write, pemilik ber-izin cpe:manage).
            "Authorization": f"Bearer {_env('NOC_BOT_API_KEY') or _env('NOC_API_KEY')}",
        },
    )
    with urllib.request.urlopen(req, timeout=NOC_TIMEOUT_S) as res:
        return res.read()


def _post_noc(payload: dict[str, Any]) -> dict[str, Any]:
    return _noc_request("POST", "/api/bot/inbound", payload)


# ---------- Menu Telegram pemilik: kelola nomor operator & nomor pelanggan bot ----------

TG_HELP = (
    "Perintah bot pelanggan (khusus pemilik):\n"
    "/operator — daftar nomor operator WhatsApp\n"
    "/operator tambah 08xxx — nomor dilayani sebagai operator (agent + plugin noc)\n"
    "/operator hapus 08xxx — nomor diperlakukan sebagai pelanggan/tamu\n"
    "/nomorbot <ID pelanggan> — nomor WA yang terhubung ke pelanggan\n"
    "/nomorbot tambah <ID pelanggan> 08xxx — hubungkan langsung (tanpa izin nomor utama)\n"
    "/nomorbot hapus 08xxx — lepaskan nomor dari akun pelanggan"
)


def _tg_owners() -> set[str]:
    # Sama dengan plugin noc: pemilik menu Telegram.
    return {x.strip() for x in (_env("NOC_TG_USERS") or _env("NOC_ALERT_TELEGRAM_CHAT")).split(",") if x.strip()}


def _norm_phone(raw: str) -> str:
    d = re.sub(r"\D", "", raw)
    if d.startswith("0"):
        d = "62" + d[1:]
    return d if 8 <= len(d) <= 15 else ""


def _operators() -> list[str]:
    return [x.strip() for x in _env("WHATSAPP_ALLOWED_USERS").split(",") if x.strip()]


def _save_operators(items: list[str]) -> None:
    value = ",".join(items)
    from hermes_cli.config import save_env_value
    save_env_value("WHATSAPP_ALLOWED_USERS", value)  # bertahan setelah restart
    os.environ["WHATSAPP_ALLOWED_USERS"] = value  # berlaku seketika untuk plugin ini & plugin noc


def _cmd_operator(args: list[str]) -> str:
    ops = _operators()
    if not args:
        return "Nomor operator WhatsApp (%d):\n%s" % (len(ops), "\n".join(f"• {o}" for o in ops) or "• (kosong)")
    if len(args) != 2 or args[0] not in ("tambah", "hapus") or not _norm_phone(args[1]):
        return TG_HELP
    target = _norm_phone(args[1])
    same = lambda o: bool(_aliases(o) & _aliases(target)) or _digits(o) == target  # noqa: E731
    if args[0] == "tambah":
        if any(same(o) for o in ops):
            return f"{target} sudah operator."
        _save_operators([*ops, target])
        return f"✅ {target} sekarang operator ({len(ops) + 1} nomor)."
    rest = [o for o in ops if not same(o)]
    if len(rest) == len(ops):
        return f"{target} bukan operator."
    if not rest:
        return "Tidak bisa menghapus operator terakhir."
    _save_operators(rest)
    return (f"✅ {target} dihapus dari operator; sekarang dilayani sebagai pelanggan/tamu "
            f"(juga tidak lagi menerima notifikasi gangguan bila NOC_NOTIFY_USERS kosong).")


def _cmd_nomorbot(args: list[str]) -> str:
    q = urllib.parse.quote
    try:
        if len(args) == 1 and args[0] not in ("tambah", "hapus"):
            data = _noc_request("GET", f"/api/bot/phones?code={q(args[0])}")["data"]
            lines = [f"• {p['phone']}{' (utama)' if p['role'] == 'primary' else ''}" for p in data["phones"]]
            return f"{data['name']} ({args[0]}) — {len(lines)}/3 nomor:\n" + ("\n".join(lines) or "• belum ada")
        if len(args) == 3 and args[0] == "tambah" and _norm_phone(args[2]):
            data = _noc_request("POST", "/api/bot/phones", {"code": args[1], "phone": _norm_phone(args[2])})["data"]
            role = "nomor utama" if data["role"] == "primary" else "anggota keluarga"
            return f"✅ {_norm_phone(args[2])} terhubung ke {data['name']} sebagai {role}."
        if len(args) == 2 and args[0] == "hapus" and _norm_phone(args[1]):
            _noc_request("DELETE", f"/api/bot/phones?phone={q(_norm_phone(args[1]))}")
            return f"✅ {_norm_phone(args[1])} dilepas dari akun pelanggan."
    except urllib.error.HTTPError as exc:
        try:
            return "❌ " + json.loads(exc.read().decode("utf-8"))["error"]["message"]
        except Exception:  # noqa: BLE001
            return f"❌ NOC membalas HTTP {exc.code}."
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return f"❌ NOC tidak terjangkau: {exc}"
    return TG_HELP


# Tombol menu di area keyboard Telegram (reply keyboard): menekan tombol = mengirim labelnya sebagai pesan.
LBL_OP, LBL_NB = "\U0001f4f1 Operator WA", "\U0001f465 Nomor bot pelanggan"  # juga dipasang di menu utama plugin noc
LBL_OP_ADD, LBL_CANCEL, LBL_HOME = "➕ Tambah operator", "✖️ Batal", "\U0001f3e0 Menu"
LBL_SET = "⚙️ Pengaturan"  # tombol di menu utama plugin noc (aksi ext:set)
# Label tombol milik plugin noc (dipetakan di sana): notifikasi WA & kelola grup.
LBL_SES, LBL_SES_TAKE, PFX_SES_CLOSE = "\U0001f4ac Sesi admin", "⏸ Ambil alih nomor", "✅ Tutup sesi "
LBL_RCPT, PFX_RCPT_RESEND, PFX_RCPT_MORE = "\U0001f9fe Struk terkirim", "\U0001f501 Kirim ulang ", "▶️ Struk lebih lama "
LBL_VER, PFX_VER_OK, PFX_VER_SKIP = "\U0001f50e Verifikasi nomor", "✅ Hubungkan ", "⏭ Lewati "
PFX_OP_DEL, PFX_NB_DEL, PFX_NB_ADD = "➖ Hapus operator ", "➖ Lepas nomor ", "➕ Tambah nomor ke "
RESUMED_TEXT = ("🤖 Sesi dengan petugas sudah selesai, terima kasih sudah menunggu, Kak! 🙏\n"
                "Asisten otomatis aktif kembali. Ketik *MENU* kalau butuh bantuan lagi ya. 😊")
_wa_adapter: dict[str, Any] = {}  # adapter WhatsApp, untuk memberi tahu pelanggan saat sesi admin ditutup
# shortcut: calon nomor yang dilewati hanya diingat sampai Hermes restart; simpan di NOC bila perlu permanen.
_ver_skip: set[str] = set()
_tg_await: dict[str, tuple[str, str, float]] = {}  # chat -> (jenis input yang ditunggu, argumen, waktu)
TG_AWAIT_TTL_S = 600


def _tg_send_kb(chat: str, text: str, rows: list[list[str]]) -> None:
    panel.send(chat, text, rows)  # pesan baru bertombol inline (tombolnya menjalankan menu yang sama)


def _op_rows() -> list[list[str]]:
    return [*([PFX_OP_DEL + o] for o in _operators()), [LBL_OP_ADD], [LBL_HOME]]


def _nb_rows(code: str) -> list[list[str]]:
    try:
        phones = [p["phone"] for p in _noc_request("GET", f"/api/bot/phones?code={urllib.parse.quote(code)}")["data"]["phones"]]
    except Exception:  # noqa: BLE001 - daftar tombol hanya pelengkap; teks sudah memuat kesalahannya
        phones = []
    return [*([PFX_NB_DEL + p] for p in phones), [PFX_NB_ADD + code], [LBL_NB, LBL_HOME]]


def _wib(iso: str) -> str:
    from datetime import datetime, timedelta, timezone
    t = datetime.fromisoformat(iso.replace("Z", "+00:00")).astimezone(timezone(timedelta(hours=7)))
    return t.strftime("%H:%M")


def _noc_err(exc: Exception) -> str:
    if isinstance(exc, urllib.error.HTTPError):
        try:
            return "❌ " + json.loads(exc.read().decode("utf-8"))["error"]["message"]
        except Exception:  # noqa: BLE001
            return f"❌ NOC membalas HTTP {exc.code}."
    return f"❌ NOC tidak terjangkau: {exc}"


def _rp(n: int) -> str:
    return "Rp " + f"{int(n):,}".replace(",", ".")


def _wib_dt(iso: str) -> str:
    from datetime import datetime, timedelta, timezone
    return datetime.fromisoformat(iso.replace("Z", "+00:00")).astimezone(timezone(timedelta(hours=7))).strftime("%d/%m %H.%M")


def _rcpt_view(note: str = "", offset: int = 0) -> tuple[str, list[list[str]]]:
    try:
        rows = _noc_request("GET", f"/api/bot/receipts?limit=10&offset={offset}")["data"]
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return _noc_err(exc), [[panel.S_BILL, LBL_HOME]]
    lines = [f"• {_wib_dt(r['paidAt'])} {r['custName']} ({r.get('custId') or '-'}) {_rp(r['amount'])} → {r['phone']}\n"
             f"  {r['code']} · cek: {r['verifyUrl']}" for r in rows]
    title = f"\U0001f9fe Struk Kasir terkirim (no. {offset + 1}–{offset + len(rows)}, terbaru dulu):\n"
    body = (title + "\n".join(lines)) if lines else "\U0001f9fe Tidak ada struk Kasir (lagi)."
    more = [[f"{PFX_RCPT_MORE}{offset + 10}"]] if len(rows) == 10 else []
    return ((note + "\n\n") if note else "") + body, [*([PFX_RCPT_RESEND + r["code"]] for r in rows), *more, [panel.S_BILL, LBL_HOME]]


def _rcpt_resend(code: str) -> str:
    try:
        d = _noc_request("POST", "/api/bot/receipts", {"code": code})["data"]
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return _noc_err(exc)
    return f"\U0001f501 Struk {code} diantre ulang ke {d['to']}" + (f" (tanpa gambar: {d['image']})" if d.get("image") else " (teks + gambar).")


def _ver_view(note: str = "") -> tuple[str, list[list[str]]]:
    try:
        rows = [r for r in _noc_request("GET", "/api/bot/phones/candidates")["data"] if r["code"] not in _ver_skip]
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return _noc_err(exc), [[panel.S_BILL, LBL_HOME]]
    head = (note + "\n\n") if note else ""
    if not rows:
        return head + ("\U0001f50e Tidak ada calon nomor lagi: pelanggan dengan nomor HP di RunsNet sudah terhubung"
                       + (f" atau dilewati ({len(_ver_skip)})." if _ver_skip else ".")), [[panel.S_BILL, LBL_HOME]]
    c = rows[0]
    return (head + f"\U0001f50e Verifikasi nomor bot ({len(rows)} calon)\nPelanggan: {c['name']}\nID: {c['code']}\n"
            f"Status RunsNet: {c['status']}\nNomor HP RunsNet: {c['phone']}\n\n"
            "Hubungkan nomor ini sebagai nomor utama bot pelanggan?"), \
        [[f"{PFX_VER_OK}{c['code']} {c['phone']}"], [PFX_VER_SKIP + c["code"], PFX_NB_ADD + c["code"]], [panel.S_BILL, LBL_HOME]]


def _ses_view(note: str = "") -> tuple[str, list[list[str]]]:
    try:
        rows = _noc_request("GET", "/api/bot/sessions")["data"]
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return f"❌ NOC tidak terjangkau: {exc}", [[LBL_SES_TAKE], [panel.S_WA, LBL_HOME]]
    lines = [f"• {r['phone']}{' — ' + r['name'] if r.get('name') else ''} (bot diam s.d. {_wib(r['pausedUntil'])} WIB)" for r in rows]
    body = ("💬 Sesi admin — chat yang sedang ditangani petugas:\n" + "\n".join(lines)) if lines \
        else "💬 Tidak ada chat yang sedang ditangani petugas."
    return ((note + "\n\n") if note else "") + body, [*([PFX_SES_CLOSE + r["phone"]] for r in rows), [LBL_SES_TAKE], [panel.S_WA, LBL_HOME]]


def _ses_action(phone: str, action: str) -> Optional[str]:
    """None bila berhasil, selain itu pesan kesalahan."""
    try:
        _noc_request("POST", "/api/bot/sessions", {"phone": phone, "action": action})
        return None
    except urllib.error.HTTPError as exc:
        return f"❌ NOC membalas HTTP {exc.code}."
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return f"❌ NOC tidak terjangkau: {exc}"


def _tg_menu_step(chat: str, text: str):
    """Langkah menu terpandu -> (teks, tombol[, [(nomor WA, pesan)]]). None = bukan untuk menu bot pelanggan."""
    if text == LBL_SES:
        _tg_await.pop(chat, None)
        return _ses_view()
    if text.startswith(PFX_SES_CLOSE):
        phone = _norm_phone(text[len(PFX_SES_CLOSE):])
        err = _ses_action(phone, "resume") if phone else "❌ Nomor tidak valid."
        if err:
            return _ses_view(err)
        return (*_ses_view(f"✅ Sesi {phone} ditutup: asisten otomatis aktif lagi dan pelanggan diberi tahu."), [(phone, RESUMED_TEXT)])
    if text == LBL_RCPT:
        _tg_await.pop(chat, None)
        return _rcpt_view()
    if text.startswith(PFX_RCPT_RESEND):
        return _rcpt_view(_rcpt_resend(text[len(PFX_RCPT_RESEND):].strip()))
    if text.startswith(PFX_RCPT_MORE):
        off = text[len(PFX_RCPT_MORE):].strip()
        return _rcpt_view(offset=int(off) if off.isdigit() else 0)
    if text == LBL_VER:
        _tg_await.pop(chat, None)
        return _ver_view()
    if text.startswith(PFX_VER_OK):
        parts = text[len(PFX_VER_OK):].split()
        return _ver_view(_cmd_nomorbot(["tambah", *parts]) if len(parts) == 2 else "❌ Tombol tidak valid.")
    if text.startswith(PFX_VER_SKIP):
        _ver_skip.add(text[len(PFX_VER_SKIP):].strip())
        return _ver_view()
    if text == LBL_SES_TAKE:
        _tg_await[chat] = ("ses_take", "", time.time())
        return "Ketik nomor WhatsApp pelanggan yang mau diambil alih (mis. 0812xxxx):", [[LBL_CANCEL]]
    words = text.split()
    cmd = words[0].lower().split("@", 1)[0] if words else ""
    if cmd in ("/operator", "/nomorbot"):  # perintah ketik tetap didukung
        args = [w.lower() if i == 0 else w for i, w in enumerate(words[1:])]
        if cmd == "/operator":
            return _cmd_operator(args), _op_rows()
        code = args[1] if len(args) == 3 and args[0] == "tambah" else args[0] if len(args) == 1 else ""
        return _cmd_nomorbot(args), (_nb_rows(code) if code else [[LBL_NB, LBL_HOME]])
    if text == LBL_OP:
        _tg_await.pop(chat, None)
        return _cmd_operator([]), _op_rows()
    if text.startswith(PFX_OP_DEL):
        return _cmd_operator(["hapus", text[len(PFX_OP_DEL):]]), _op_rows()
    if text == LBL_OP_ADD:
        _tg_await[chat] = ("op_add", "", time.time())
        return "Ketik nomor WhatsApp operator baru (mis. 0812xxxx):", [[LBL_CANCEL]]
    if text == LBL_NB:
        _tg_await[chat] = ("nb_id", "", time.time())
        return "Ketik ID pelanggan (username PPPoE tanpa @domain):", [[LBL_CANCEL]]
    if text.startswith(PFX_NB_DEL):
        return _cmd_nomorbot(["hapus", text[len(PFX_NB_DEL):]]), [[LBL_NB, LBL_HOME]]
    if text.startswith(PFX_NB_ADD):
        code = text[len(PFX_NB_ADD):]
        _tg_await[chat] = ("nb_add", code, time.time())
        return f"Ketik nomor WhatsApp yang dihubungkan ke {code}:", [[LBL_CANCEL]]
    pending = _tg_await.get(chat)
    if pending and time.time() - pending[2] > TG_AWAIT_TTL_S:
        _tg_await.pop(chat, None)
        pending = None
    if text == LBL_CANCEL:
        if not pending:
            return None
        _tg_await.pop(chat, None)
        return admin.hub(admin.role_of(chat) or "pemilik", "Dibatalkan.")
    if not pending or text.startswith("/"):
        return None
    _tg_await.pop(chat, None)
    kind, arg, _ = pending
    if kind == "ses_take":
        phone = _norm_phone(text)
        err = _ses_action(phone, "pause") if phone else "❌ Nomor tidak valid."
        return _ses_view(err or f"⏸ Chat {phone} diambil alih: bot diam 60 menit. Balas pelanggan dari HP/WA bot "
                                "(setelah balasan Anda, bot aktif lagi bila 5 menit tidak ada balasan petugas), "
                                "atau tekan ✅ Tutup sesi bila selesai.")
    if kind == "op_add":
        return _cmd_operator(["tambah", text]), _op_rows()
    if kind == "nb_id":
        return _cmd_nomorbot([text]), _nb_rows(text)
    return _cmd_nomorbot(["tambah", arg, text]), _nb_rows(arg)


def _tg_step(chat: str, uid: str, role: Optional[str], text: str):
    """Menu admin dulu, lalu menu pengaturan (bila peran boleh); peran selain pemilik selalu dapat menunya sendiri."""
    if not role:
        return admin.step(chat, uid, "", text) if text.split()[:1] == ["/id"] else None
    step = panel.step(chat, uid, role, text)
    if step is None:
        step = admin.step(chat, uid, role, text)
    if step is None and admin.permitted(role, chat, text):
        step = _tg_menu_step(chat, text)
    return step if step is not None or role == "pemilik" else admin.hub(role)


async def _tg_reply(chat: str, text: str, uid: str = "", role: Optional[str] = "pemilik", typed: Any = None) -> None:
    # Hasil tampil di panel (pesan yang berganti isi); ketikan yang dibaca menu dihapus. Berurutan per chat (kunci panel).
    await asyncio.to_thread(panel.on_text, chat, uid or chat, role, text, typed)


def _is_menu_text(chat: str, text: str) -> bool:
    cmd = text.split()[0].lower().split("@", 1)[0] if text.split() else ""
    return (cmd in ("/operator", "/nomorbot") or panel.is_panel_text(chat, text)
            or text in (LBL_OP, LBL_NB, LBL_OP_ADD, LBL_SES, LBL_SES_TAKE, LBL_RCPT, LBL_VER)
            or text.startswith((PFX_OP_DEL, PFX_NB_DEL, PFX_NB_ADD, PFX_SES_CLOSE, PFX_RCPT_RESEND, PFX_RCPT_MORE,
                                PFX_VER_OK, PFX_VER_SKIP))
            or (chat in _tg_await and time.time() - _tg_await[chat][2] <= TG_AWAIT_TTL_S and not text.startswith("/")))


def _on_telegram(event: Any, gateway: Any) -> Optional[dict[str, Any]]:
    src = event.source
    uid, chat = str(src.user_id or ""), str(src.chat_id or "")
    text = (event.text or "").strip()
    if chat != uid:
        return None  # grup: biarkan plugin noc
    role = admin.role_of(uid)
    if not role and text.split()[:1] != ["/id"]:
        return None  # orang lain: biarkan gateway (auth Telegram Hermes)
    if role:
        panel.mark(chat, getattr(event, "message_id", None))  # titik untuk petugas kebersihan chat
    # Pemilik: hanya teks menu ini (sisanya menu/agent plugin noc). Teknisi/kasir: SEMUA pesan ditangani di sini,
    # tidak pernah sampai ke agent.
    if role == "pemilik" and not (_is_menu_text(chat, text) or admin.is_admin_text(chat, text)):
        return None
    for platform, adapter in (getattr(gateway, "adapters", None) or {}).items():
        if getattr(platform, "value", "") == "whatsapp":
            _wa_adapter["a"] = adapter
    task = asyncio.get_running_loop().create_task(_tg_reply(chat, text, uid, role, getattr(event, "message_id", None)))
    _tasks.add(task)
    task.add_done_callback(_tasks.discard)
    return {"action": "skip", "reason": "bot-pelanggan: menu Telegram"}


def _model_settings() -> tuple[str, str, str]:
    """(base_url, api_key, model): env NOC_BOT_LLM_* menang, selain itu model utama Hermes."""
    cfg: dict[str, Any] = {}
    try:
        from hermes_cli.config import load_config_readonly
        cfg = (load_config_readonly() or {}).get("model") or {}
    except Exception:  # noqa: BLE001 - config tak terbaca: pakai env saja
        logger.warning("bot-pelanggan: config Hermes tidak terbaca", exc_info=True)
    provider = str(cfg.get("provider") or "")
    base = _env("NOC_BOT_LLM_BASE_URL") or str(cfg.get("base_url") or "") or (
        "https://openrouter.ai/api/v1" if provider in ("openrouter", "") else ""
    )
    key = _env("NOC_BOT_LLM_API_KEY") or str(cfg.get("api_key") or "") or _env("OPENROUTER_API_KEY")
    model = _env("NOC_BOT_LLM_MODEL") or str(cfg.get("default") or "")
    return base.rstrip("/"), key, model


def _call_model(messages: list[dict[str, str]]) -> str:
    base, key, model = _model_settings()
    if not base or not model:
        raise RuntimeError("model belum dikonfigurasi")
    headers = {"Content-Type": "application/json"}
    if key:
        headers["Authorization"] = f"Bearer {key}"
    req = urllib.request.Request(
        f"{base}/chat/completions",
        # stream eksplisit false: 9router (proxy model di server) mengirim SSE bila tidak diminta lain.
        data=json.dumps(
            {"model": model, "messages": messages, "temperature": 0.4, "max_tokens": 600, "stream": False}
        ).encode("utf-8"),
        method="POST",
        headers=headers,
    )
    with urllib.request.urlopen(req, timeout=LLM_TIMEOUT_S) as res:
        body = json.loads(res.read().decode("utf-8"))
    text = str(body["choices"][0]["message"]["content"] or "").strip()
    return re.sub(r"\*\*(.+?)\*\*", r"*\1*", text)  # markdown tebal -> tebal WhatsApp


def _ask_model(prompt: str) -> str:
    # Riwayat percakapan sudah ada di prompt (disimpan NOC, bertahan walau Hermes restart).
    return _call_model([{"role": "system", "content": SOUL}, {"role": "user", "content": prompt}])


def _record_reply(phone: str, text: str) -> None:
    """Jawaban model ikut dicatat di riwayat NOC supaya pesan berikutnya dipahami dalam konteks."""
    try:
        _noc_request("POST", "/api/bot/history", {"phone": phone, "text": text[:4000]})
    except (urllib.error.URLError, OSError, ValueError) as exc:
        logger.warning("bot-pelanggan: gagal mencatat jawaban model: %s", exc)


async def _send(adapter: Any, target: str, text: str) -> None:
    try:
        await adapter.send(target, text)
    except Exception:  # noqa: BLE001 - satu pengiriman gagal tidak boleh menghentikan yang lain
        logger.warning("bot-pelanggan: gagal kirim ke %s", target, exc_info=True)


async def _handle(adapter: Any, chat: str, payload: dict[str, Any]) -> None:
    lock = _locks.setdefault(chat, asyncio.Lock())
    async with lock:  # pesan beruntun dari satu chat diproses berurutan (state machine)
        try:
            res = await asyncio.to_thread(_post_noc, payload)
        except (urllib.error.URLError, OSError, ValueError) as exc:
            logger.error("bot-pelanggan: NOC tidak terjangkau: %s", exc)
            if payload.get("fromOwner"):
                return
            res = {
                "action": "llm",
                "text": "[KONTEKS NOC — data resmi sistem]\nData pelanggan sedang tidak bisa diakses. "
                "Jangan menyebut data akun/tagihan; jawab umum dan sarankan ketik ADMIN bila perlu.\n\n"
                "[PESAN PELANGGAN]\n" + payload["text"],
            }
        admin = _env("NOC_BOT_ADMIN_CHAT") or _env("WHATSAPP_HOME_CHANNEL")
        if res.get("adminNotice") and admin:
            await _send(adapter, _jid(admin), f"🔔 {res['adminNotice']}")
        for n in res.get("notify") or []:
            await _send(adapter, _jid(n["phone"]), n["text"])

        action = res.get("action")
        if action == "reply" and res.get("text"):
            await _send(adapter, chat, res["text"])
        elif action == "llm" and res.get("text"):
            answer = ""
            for attempt in range(2):  # proxy model kadang 503 sesaat: coba ulang sekali
                try:
                    answer = await asyncio.to_thread(_ask_model, res["text"])
                    break
                except Exception as exc:  # noqa: BLE001 - model gagal: pelanggan tetap dapat jawaban jujur
                    logger.error("bot-pelanggan: model gagal (percobaan %d): %s", attempt + 1, exc)
                    if attempt == 0:
                        await asyncio.sleep(3)
            if not answer:
                # Pesan pelanggan tidak boleh hilang: teruskan ke petugas agar dibalas manual.
                if admin and not res.get("adminNotice"):
                    await _send(adapter, _jid(admin), f"🔔 Asisten belum bisa menjawab {payload['phone']}, mohon dibalas manual: {payload['text'][:300]}")
                answer = res.get("fallback") or FAIL_TEXT  # cadangan dari NOC: basa-basi sesuai topik
            await _send(adapter, chat, answer)
            if answer != FAIL_TEXT:
                await asyncio.to_thread(_record_reply, payload["phone"], answer)


def on_inbound(event: Any = None, gateway: Any = None, **_: Any) -> Optional[dict[str, Any]]:
    src = getattr(event, "source", None)
    platform = getattr(getattr(src, "platform", None), "value", "")
    try:
        if platform == "telegram":
            return _on_telegram(event, gateway)
        if platform != "whatsapp" or src.chat_type != "dm":
            return None
        return _on_whatsapp_dm(event, gateway, src)
    except Exception:  # noqa: BLE001
        logger.exception("bot-pelanggan: gagal memproses pesan masuk")
        # Fail-closed: DM WhatsApp yang gagal diproses TIDAK boleh jatuh ke agent operator (tool terminal).
        return {"action": "skip", "reason": "bot-pelanggan: error"} if platform == "whatsapp" else None


def _on_whatsapp_dm(event: Any, gateway: Any, src: Any) -> Optional[dict[str, Any]]:
    from_owner = bool((getattr(event, "metadata", None) or {}).get("whatsapp_from_owner"))
    if not from_owner and _is_operator(src):
        return None  # operator: plugin noc + agent seperti biasa

    phone = _phone_of(src.chat_id or "")
    if not phone or phone in _ignored():
        return {"action": "skip", "reason": "bot-pelanggan: dikecualikan"}
    adapter = (getattr(gateway, "adapters", None) or {}).get(src.platform)
    if adapter is None:
        logger.error("bot-pelanggan: adapter WhatsApp tidak ada, pesan %s tidak dibalas", phone)
        return {"action": "skip", "reason": "bot-pelanggan: tanpa adapter"}

    text = event.text or ""
    if from_owner and text.startswith(OWNER_PREFIX):
        text = text[len(OWNER_PREFIX):]
    payload: dict[str, Any] = {"phone": phone, "text": text[:4000], "fromOwner": from_owner}
    if src.user_name and not from_owner:
        payload["name"] = str(src.user_name)[:100]

    if _env("NOC_KASIR") == "on" and not from_owner:  # salinan untuk Aplikasi Kasir, tidak menahan balasan bot
        media = [str(u) for u in (getattr(event, "media_urls", None) or [])]
        types = [str(t) for t in (getattr(event, "media_types", None) or [])]
        threading.Thread(target=_inbox_copy, args=(dict(payload), media, types), daemon=True).start()

    image = _first_image(event) if not from_owner else None
    job = _handle_image(adapter, src.chat_id, payload, *image) if image else _handle(adapter, src.chat_id, payload)
    task = asyncio.get_running_loop().create_task(job)
    _tasks.add(task)
    task.add_done_callback(_tasks.discard)
    return {"action": "skip", "reason": "bot-pelanggan"}


# ---------- Bukti transfer: foto dibaca model vision (Gemini), diperiksa & dilunasi oleh NOC ----------

VISION_TIMEOUT_S = 60
VISION_PROMPT = """Gambar ini dikirim pelanggan ISP lewat WhatsApp.
Bila BUKAN bukti transfer/pembayaran (bank, m-banking, ATM, e-wallet), jawab: {"isReceipt": false}
Bila bukti transfer, salin isinya apa adanya sebagai JSON:
{"isReceipt": true,
 "success": true bila struk menyatakan berhasil/sukses, selain itu false,
 "amount": nominal transfer dalam rupiah sebagai angka bulat (tanpa biaya admin), atau null,
 "recipientName": nama penerima, "recipientAccount": nomor rekening penerima persis (termasuk tanda *),
 "senderName": nama pengirim, "bank": aplikasi/bank pengirim (mis. SeaBank, BRImo, ATM BRI, DANA),
 "reference": no. transaksi / no. referensi / no. ref,
 "paidAt": tanggal & jam transaksi "YYYY-MM-DDTHH:MM" (jam di struk, WIB) atau null}
Jangan menebak: yang tidak terbaca isi "" atau null."""
READ_TEXT = {"recipientName": 80, "recipientAccount": 40, "senderName": 80, "bank": 40, "reference": 80}  # batas = validator NOC


def _first_image(event: Any) -> Optional[tuple[str, str]]:
    """(path, mime) gambar pertama <= 5 MB di pesan, atau None."""
    for path, mime in zip(getattr(event, "media_urls", None) or [], getattr(event, "media_types", None) or []):
        p, mime = Path(str(path)), str(mime)
        if mime.startswith("image/") and p.is_absolute() and p.is_file() and p.stat().st_size <= MEDIA_MAX:
            return str(p), mime
    return None


def _read_receipt(data: bytes, mime: str) -> Optional[dict[str, Any]]:
    """Isi struk (field ReceiptRead NOC) atau None bila gambar bukan bukti transfer. Error = exception."""
    key = _env("GOOGLE_API_KEY") or _env("GEMINI_API_KEY")
    if not key:
        raise RuntimeError("GOOGLE_API_KEY belum diisi")
    model = _env("NOC_BOT_VISION_MODEL", "gemini-flash-lite-latest")  # alias: nama model lama dicabut Google (2.5-flash 404 untuk kunci baru)
    body = {
        "contents": [{"parts": [{"text": VISION_PROMPT}, {"inline_data": {"mime_type": mime, "data": base64.b64encode(data).decode()}}]}],
        "generationConfig": {"responseMimeType": "application/json", "temperature": 0},
    }
    req = urllib.request.Request(
        f"https://generativelanguage.googleapis.com/v1beta/models/{urllib.parse.quote(model)}:generateContent",
        data=json.dumps(body).encode(),
        method="POST",
        headers={"Content-Type": "application/json", "x-goog-api-key": key},
    )
    with urllib.request.urlopen(req, timeout=VISION_TIMEOUT_S) as res:
        out = json.loads(res.read().decode("utf-8"))
    raw = json.loads(out["candidates"][0]["content"]["parts"][0]["text"])
    if not isinstance(raw, dict) or raw.get("isReceipt") is not True:
        return None
    amount = raw.get("amount")
    if isinstance(amount, str):  # "Rp250.000" / "250,000.00" -> 250000
        amount = int(re.sub(r"\D", "", re.sub(r"[.,]\d{2}$", "", amount.strip())) or 0)
    paid = str(raw.get("paidAt") or "")
    return {
        "success": raw.get("success") is True,
        "amount": int(amount) if isinstance(amount, (int, float)) and 0 < amount <= 100_000_000 else None,
        **{k: str(raw.get(k) or "").strip()[:n] for k, n in READ_TEXT.items()},
        "paidAt": paid[:16] if re.match(r"^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?", paid) else None,
    }


async def _handle_image(adapter: Any, chat: str, payload: dict[str, Any], path: str, mime: str) -> None:
    """Gambar dari pelanggan: bukti transfer -> /api/bot/payment-proof; gambar lain -> alur pesan biasa."""
    admin = _env("NOC_BOT_ADMIN_CHAT") or _env("WHATSAPP_HOME_CHANNEL")
    data = Path(path).read_bytes()
    read = None
    for attempt in range(2):
        try:
            read = await asyncio.to_thread(_read_receipt, data, mime)
            break
        except Exception as exc:  # noqa: BLE001 - model gagal: petugas diberi tahu, pesan tetap diproses biasa
            if attempt == 0 and isinstance(exc, urllib.error.HTTPError) and exc.code in (429, 503):
                await asyncio.sleep(3)  # Gemini "high demand" biasanya sesaat: coba ulang sekali
                continue
            logger.error("bot-pelanggan: gambar dari %s gagal dibaca: %s", payload["phone"], exc)
            if admin:
                await _send(adapter, _jid(admin), f"🔔 Gambar dari {payload['phone']} gagal dibaca otomatis ({str(exc)[:120]}). Bila itu bukti bayar, mohon cek manual.")
            break
    if read is None:
        await _handle(adapter, chat, payload)
        return
    body = {"phone": payload["phone"], "imageHash": hashlib.sha256(data).hexdigest(), "read": read}
    if payload.get("name"):
        body["name"] = payload["name"]
    async with _locks.setdefault(chat, asyncio.Lock()):  # urut dengan pesan teks chat yang sama (state proof_name)
        try:
            res = await asyncio.to_thread(_noc_request, "POST", "/api/bot/payment-proof", body)
        except (urllib.error.URLError, OSError, ValueError) as exc:
            logger.error("bot-pelanggan: bukti transfer %s gagal dikirim ke NOC: %s", payload["phone"], exc)
            res = {"text": FAIL_TEXT, "adminNotice": f"🧾 Bukti transfer dari {payload['phone']} ({read.get('amount')}, {read.get('bank')}) gagal diproses NOC: {exc}. Mohon cek manual."}
        if res.get("adminNotice") and admin:
            await _send(adapter, _jid(admin), f"🔔 {res['adminNotice']}")
        if res.get("text"):
            await _send(adapter, chat, res["text"])
            await asyncio.to_thread(_record_reply, payload["phone"], res["text"])


INVOICE_EVERY_S = 600  # NOC memutuskan apa yang dikirim (H-3 / lunas, jam 08-20 WIB); plugin hanya mengantar
INVOICE_GAP_S = 8  # jeda antar-pesan: kiriman massal beruntun berisiko nomor bot diblokir WhatsApp
INVOICE_MAX_PER_CYCLE = 40


def _bridge(path: str, body: dict[str, Any]) -> None:
    req = urllib.request.Request(
        f"http://127.0.0.1:{_env('WHATSAPP_BRIDGE_PORT', '3000')}{path}",
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    urllib.request.urlopen(req, timeout=60).read()


def _invoice_cycle() -> int:
    """Kirim invoice PNG yang diminta NOC lewat bridge, lalu tandai terkirim. Jumlah terkirim."""
    if _env("NOC_BOT_INVOICE") != "on":  # saklar dibaca tiap siklus: bisa dinyalakan/dimatikan dari Telegram
        return 0
    sent = 0
    for n in _noc_request("GET", "/api/bot/invoices/notices")["data"][:INVOICE_MAX_PER_CYCLE]:
        path = f"/tmp/invoice-{n['invoiceCode']}-{n['kind']}-{n['phone']}.png"
        try:
            Path(path).write_bytes(_noc_raw("GET", f"/api/bot/invoices/{urllib.parse.quote(n['invoiceCode'])}/image"))
            _bridge("/send-media", {"chatId": _jid(n["phone"]), "filePath": path, "mediaType": "image", "caption": n["caption"]})
            # Ditandai SETELAH terkirim: gagal kirim = dicoba lagi siklus berikutnya.
            _noc_request("POST", "/api/bot/invoices/notices", {k: n[k] for k in ("invoiceCode", "kind", "phone", "caption")})
            logger.info("bot-pelanggan: invoice %s (%s) terkirim ke %s", n["invoiceCode"], n["kind"], n["phone"])
            sent += 1
        except (urllib.error.URLError, OSError, ValueError) as exc:  # satu nomor gagal tidak menahan antrean
            logger.error("bot-pelanggan: invoice %s ke %s gagal: %s", n["invoiceCode"], n["phone"], exc)
        finally:
            Path(path).unlink(missing_ok=True)
        time.sleep(INVOICE_GAP_S)
    return sent


KASIR_EVERY_S = 10  # antrean Aplikasi Kasir: struk diharapkan cepat sampai
KASIR_GAP_S = 2
MEDIA_MAX = 5 * 1024 * 1024
MIME_EXT = {"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "application/pdf": ".pdf"}


def _inbox_copy(payload: dict[str, Any], media: list[str], types: list[str]) -> None:
    """Salinan DM masuk (teks + media pertama <= 5 MB) ke NOC, diambil Aplikasi Kasir lewat /api/v1/wa/inbox."""
    body = {k: payload[k] for k in ("phone", "text", "name") if k in payload}
    for path, mime in zip(media, types):
        p = Path(path)
        if p.is_absolute() and p.is_file() and p.stat().st_size <= MEDIA_MAX:
            body.update(mediaBase64=base64.b64encode(p.read_bytes()).decode(), mediaMime=mime[:100], fileName=p.name[:120])
            break
    try:
        _noc_request("POST", "/api/bot/inbox", body)
    except (urllib.error.URLError, OSError, ValueError) as exc:
        logger.error("bot-pelanggan: salinan pesan masuk %s gagal: %s", payload.get("phone"), exc)


def _outbox_cycle() -> int:
    """Kirim antrean pesan aplikasi luar (Kasir) lewat bridge, lalu laporkan hasilnya ke NOC. Jumlah terkirim."""
    if _env("NOC_KASIR") != "on":
        return 0
    sent = 0
    for m in _noc_request("GET", "/api/bot/outbox")["data"]:
        path = ""
        try:
            if m.get("mediaBase64"):
                path = f"/tmp/wa-outbox-{m['id']}{MIME_EXT.get(m.get('mediaMime') or '', '.bin')}"
                Path(path).write_bytes(base64.b64decode(m["mediaBase64"]))
                body = {"chatId": _jid(m["phone"]), "filePath": path,
                        "mediaType": "document" if m.get("mediaMime") == "application/pdf" else "image"}
                if m.get("text"):
                    body["caption"] = m["text"]
                if m.get("fileName"):
                    body["fileName"] = m["fileName"]
                _bridge("/send-media", body)
            else:
                _bridge("/send", {"chatId": _jid(m["phone"]), "message": m["text"]})
            result: dict[str, Any] = {"id": m["id"], "ok": True}
            sent += 1
        except urllib.error.HTTPError as exc:
            if exc.code == 503:  # WhatsApp belum tersambung: tunda tanpa menghabiskan jatah coba ulang
                logger.warning("bot-pelanggan: bridge belum tersambung, antrean kasir ditunda")
                return sent
            result = {"id": m["id"], "ok": False, "error": f"bridge HTTP {exc.code}: {exc.read()[:200].decode(errors='replace')}"}
        except urllib.error.URLError as exc:  # bridge mati: tunda
            logger.warning("bot-pelanggan: bridge tidak terjangkau (%s), antrean kasir ditunda", exc.reason)
            return sent
        except (OSError, ValueError) as exc:
            # shortcut: timeout dianggap gagal lalu dicoba ulang, jadi pesan bisa dobel; cukup untuk struk kasir.
            result = {"id": m["id"], "ok": False, "error": str(exc)[:200]}
        finally:
            if path:
                Path(path).unlink(missing_ok=True)
        _noc_request("POST", "/api/bot/outbox", result)
        if not result["ok"]:
            logger.error("bot-pelanggan: pesan kasir %s ke %s gagal: %s", m["id"], m["phone"], result["error"])
        time.sleep(KASIR_GAP_S)
    return sent


def _run_loop(name: str, cycle: Any, every_s: int) -> None:
    import fcntl

    fd = os.open(f"/tmp/bot-pelanggan-{name}.lock", os.O_CREAT | os.O_RDWR)
    while True:  # satu pengirim saja walau ada proses Hermes lain yang memuat plugin
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            break
        except OSError:
            time.sleep(60)
    time.sleep(90)  # beri waktu bridge WhatsApp tersambung setelah startup
    logger.warning("bot-pelanggan: pengirim %s aktif", name)
    while True:
        try:
            cycle()
        except Exception:  # noqa: BLE001 - satu siklus gagal (NOC/bridge mati) tidak boleh menghentikan loop
            logger.exception("bot-pelanggan: siklus %s gagal", name)
        time.sleep(every_s)


def register(ctx: Any) -> None:
    ctx.register_hook("pre_gateway_dispatch", on_inbound)
    # Hanya di proses gateway. Mengirim ke pelanggan sungguhan hanya bila saklarnya "on" (NOC_BOT_INVOICE / NOC_KASIR),
    # dibaca tiap siklus agar bisa diubah dari menu Telegram tanpa restart. Aplikasi Kasir: antrean kirim (pesan dari
    # /api/v1/wa/messages) + salinan pesan masuk (lihat _on_whatsapp_dm).
    if "gateway" not in " ".join(sys.argv):
        return
    for name, cycle, every in (("invoice", _invoice_cycle, INVOICE_EVERY_S), ("kasir", _outbox_cycle, KASIR_EVERY_S),
                               ("tg-watch", admin.watch_cycle, 300), ("tg-report", admin.report_cycle, 120),
                               ("tg-panel", panel.install, 30), ("tg-janitor", panel.janitor_cycle, 600)):
        threading.Thread(target=_run_loop, args=(name, cycle, every), name=f"bot-{name}", daemon=True).start()
