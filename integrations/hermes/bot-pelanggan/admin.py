"""Menu Telegram admin NOC: server & WhatsApp, diagnosa + perbaikan oleh model, pengaturan bot, laporan, cari cepat,
akses bertingkat. Bagian dari plugin bot-pelanggan (helper NOC/Telegram/model dipakai dari __init__ paket ini).

Peran (chat pribadi saja):
  pemilik  NOC_TG_USERS (fallback NOC_ALERT_TELEGRAM_CHAT) — semua menu & aksi
  teknisi  NOC_TG_ADMINS "id:teknisi" — server & WA, diagnosa, restart (bukan deploy/bersihkan image), cari
  kasir    NOC_TG_ADMINS "id:kasir"   — struk terkirim, verifikasi nomor, laporan, cari

Aksi ke server HANYA dari daftar ACTIONS, dijalankan agen host `host/noc-admin.py` lewat SSH (forced command);
model tidak pernah menjalankan perintah bebas. Aksi manual minta konfirmasi; usulan model jalan setelah "Setujui".
Setiap aksi, ubah pengaturan, dan kelola admin dicatat ke audit_log NOC (POST /api/bot/audit).
"""
from __future__ import annotations

import json
import logging
import os
import re
import signal
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone
from typing import Any, Callable, Optional

logger = logging.getLogger(__name__)
WIB = timezone(timedelta(hours=7))
STATE_FILE = "/opt/data/noc_tg_admin.json"
TG_MAX = 3900  # batas pesan Telegram 4096
CONFIRM_TTL_S = 120
PROPOSAL_TTL_S = 1800

L_SRV, L_DIAG, L_CFG = "\U0001f5a5 Server & WA", "\U0001fa7a Diagnosa", "\U0001f6e0 Pengaturan bot"
L_RPT, L_FIND, L_ADM = "\U0001f4ca Laporan", "\U0001f50d Cari", "\U0001f465 Kelola admin"
L_RPT_DAY, L_RPT_WEEK = "\U0001f4c5 Laporan kemarin", "\U0001f5d3 Rekap 7 hari + CSV"
L_BRAND, L_HOURS, L_PM, L_TH = "\U0001f3f7 Ubah brand", "⏰ Ubah jam kirim", "\U0001f4b3 Metode bayar", "\U0001f4cf Ambang batas"
L_PM_ADD, L_TH_EDIT, L_ADM_ADD = "➕ Tambah metode", "✏️ Ubah ambang", "➕ Tambah admin"
PFX_LOG, PFX_DO, PFX_YES, PFX_OK = "\U0001f4dc Log ", "⚡ ", "✅ Ya, ", "✅ Setujui: "
PFX_TOGGLE, PFX_PM_DEL, PFX_ADM_DEL = "\U0001f501 ", "➖ Hapus metode ", "➖ Hapus admin "
LOG_SVCS = ("app", "backend", "hermes", "genieacs", "postgres")
ADMIN_LABELS = {L_SRV, L_DIAG, L_CFG, L_RPT, L_FIND, L_ADM, L_RPT_DAY, L_RPT_WEEK, L_BRAND, L_HOURS, L_PM, L_TH,
                L_PM_ADD, L_TH_EDIT, L_ADM_ADD}
ADMIN_PREFIXES = (PFX_LOG, PFX_DO, PFX_YES, PFX_OK, PFX_TOGGLE, PFX_PM_DEL, PFX_ADM_DEL)

# Saklar di .env Hermes (berlaku seketika; loop membaca nilainya tiap siklus). (nama, bawaan, peringatan saat dinyalakan)
TOGGLES = {
    "NOC_BOT_INVOICE": ("Invoice otomatis", "off",
                        "Pengingat H-3 & bukti lunas akan DIKIRIM KE PELANGGAN SUNGGUHAN (sesuai jam kirim)."),
    "NOC_KASIR": ("Antrean Kasir", "off", ""),
    "NOC_TG_AUTODIAG": ("Diagnosa otomatis", "on", ""),
    "NOC_TG_REPORT": ("Laporan pagi 07.00", "on", ""),
}

_await: dict[str, tuple[str, float]] = {}  # chat -> (jenis input yang ditunggu, waktu)
_confirm: dict[str, tuple[str, str, float]] = {}  # chat -> (kunci aksi, label tombol, waktu)
_proposals: dict[str, tuple[set[str], float]] = {}  # chat -> (aksi usulan diagnosa, waktu)
_state_lock = threading.Lock()


def _p() -> Any:
    return sys.modules[__package__]


def _env(name: str, default: str = "") -> str:
    return os.environ.get(name, "").strip() or default


def _save_env(name: str, value: str) -> None:
    from hermes_cli.config import save_env_value
    save_env_value(name, value)  # bertahan setelah restart
    os.environ[name] = value  # berlaku seketika


def _load_state() -> dict[str, Any]:
    try:
        with open(STATE_FILE, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError):
        return {}


def _save_state(st: dict[str, Any]) -> None:
    tmp = STATE_FILE + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(st, f)
    os.replace(tmp, STATE_FILE)


def _rp(n: Any) -> str:
    return "Rp " + f"{int(n or 0):,}".replace(",", ".")


def _cut(text: str) -> str:
    return text if len(text) <= TG_MAX else text[: TG_MAX - 20] + "\n… (dipotong)"


# ---------- Peran ----------

def admins() -> dict[str, str]:
    out: dict[str, str] = {}
    for item in _env("NOC_TG_ADMINS").split(","):
        uid, _, role = item.strip().partition(":")
        if uid.isdigit() and role in ("teknisi", "kasir"):
            out[uid] = role
    return out


def role_of(uid: str) -> Optional[str]:
    return "pemilik" if uid in _p()._tg_owners() else admins().get(uid)


def hub(role: str, note: str = "") -> tuple[str, list[list[str]]]:
    P = _p()
    head = (note + "\n\n") if note else ""
    if role == "teknisi":
        return head + "\U0001f527 Menu teknisi: server & WhatsApp, diagnosa, cari pelanggan.", [[L_SRV, L_DIAG], [L_FIND]]
    if role == "kasir":
        return head + "\U0001f4b0 Menu kasir: struk terkirim, verifikasi nomor, laporan, cari.", \
            [[P.LBL_RCPT, P.LBL_VER], [L_FIND, L_RPT]]
    return head + "⚙️ Pengaturan", P.SET_ROWS


def permitted(role: str, chat: str, text: str) -> bool:
    """Boleh diteruskan ke menu __init__ (struk, verifikasi, operator, sesi, nomor bot)?"""
    if role == "pemilik":
        return True
    if role != "kasir":
        return False
    P = _p()
    pending = P._tg_await.get(chat)
    return (text in (P.LBL_RCPT, P.LBL_VER, P.LBL_CANCEL)
            or text.startswith((P.PFX_RCPT_RESEND, P.PFX_RCPT_MORE, P.PFX_VER_OK, P.PFX_VER_SKIP, P.PFX_NB_ADD))
            or bool(pending and pending[0] == "nb_add" and not text.startswith("/")))


def is_admin_text(chat: str, text: str) -> bool:
    return (text in ADMIN_LABELS or text.startswith(ADMIN_PREFIXES) or text.split()[:1] == ["/id"]
            or (text == _p().LBL_CANCEL and chat in _confirm)
            or (chat in _await and time.time() - _await[chat][1] <= _p().TG_AWAIT_TTL_S and not text.startswith("/")))


def _audit(uid: str, role: str, action: str, target: str, **extra: Any) -> None:
    detail = {"telegram": uid, "role": role, **{k: str(v)[:300] for k, v in extra.items()}}
    try:
        _p()._noc_request("POST", "/api/bot/audit", {"action": f"tg_{action}", "target": target[:120], "detail": detail})
    except Exception:  # noqa: BLE001 - aksi sudah terjadi; jejak gagal dicatat di log Hermes
        logger.warning("bot-pelanggan/admin: audit %s gagal", action, exc_info=True)


# ---------- Sumber data: agen host, gateway, NOC ----------

def host(cmd: str) -> dict[str, Any]:
    """Panggil agen host daftar putih lewat SSH. Selalu dict {ok, ...}."""
    target = _env("NOC_HOST_SSH")
    if not target:
        return {"ok": False, "error": "agen host belum dipasang (NOC_HOST_SSH kosong)"}
    argv = ["ssh", "-F", "/dev/null", "-i", _env("NOC_HOST_SSH_KEY", "/opt/data/ssh/noc-admin"),
            "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", "-o", "StrictHostKeyChecking=accept-new",
            "-o", "UserKnownHostsFile=/opt/data/ssh/known_hosts", target, cmd]
    try:
        out = subprocess.run(argv, capture_output=True, text=True, timeout=150, check=False)
        lines = out.stdout.strip().splitlines()
        if not lines:
            return {"ok": False, "error": f"agen host tidak menjawab: {out.stderr.strip()[-160:]}"}
        return json.loads(lines[-1])
    except (subprocess.TimeoutExpired, OSError, ValueError) as exc:
        return {"ok": False, "error": f"agen host gagal: {exc}"[:200]}


def gateway_state() -> dict[str, str]:
    try:
        with open("/opt/data/gateway_state.json", encoding="utf-8") as f:
            plats = json.load(f).get("platforms") or {}
        return {k: str((v or {}).get("state") or "?") for k, v in plats.items()}
    except (OSError, ValueError, AttributeError):
        return {}


def noc_health() -> tuple[bool, int]:
    base = (_env("NOC_BOT_URL") or _env("NOC_API_URL")).rstrip("/")
    t0 = time.time()
    try:
        with urllib.request.urlopen(f"{base}/api/health", timeout=8) as res:
            return res.status == 200, int((time.time() - t0) * 1000)
    except (urllib.error.URLError, OSError, ValueError):
        return False, int((time.time() - t0) * 1000)


def _noc(method: str, path: str, body: Optional[dict[str, Any]] = None) -> tuple[Any, str]:
    """(data, "") atau (None, pesan kesalahan)."""
    P = _p()
    try:
        return P._noc_request(method, path, body).get("data"), ""
    except (urllib.error.URLError, OSError, ValueError) as exc:
        return None, P._noc_err(exc)


# ---------- Aksi daftar putih ----------

def _restart_gateway() -> dict[str, Any]:
    # Balasan Telegram dikirim dulu; s6 menyalakan gateway lagi (sama dengan watchdog plugin noc).
    threading.Timer(5, lambda: os.kill(os.getpid(), signal.SIGTERM)).start()
    return {"ok": True, "note": "gateway Hermes direstart 5 detik lagi; WA & Telegram tersambung lagi ±1 menit"}


def _retry_wa() -> dict[str, Any]:
    data, err = _noc("POST", "/api/bot/outbox/retry")
    return {"ok": True, "note": f"{data['count']} pesan gagal diantre ulang"} if data else {"ok": False, "error": err}


# id -> (label tombol, peran minimum, fungsi)
ACTIONS: dict[str, tuple[str, str, Callable[[], dict[str, Any]]]] = {
    "restart_app": ("Restart app NOC", "teknisi", lambda: host("restart app")),
    "restart_backend": ("Restart backend", "teknisi", lambda: host("restart backend")),
    "restart_genieacs": ("Restart GenieACS", "teknisi", lambda: host("restart genieacs")),
    "restart_gateway": ("Restart gateway Hermes", "teknisi", _restart_gateway),
    "retry_wa": ("Kirim ulang WA gagal", "teknisi", _retry_wa),
    "deploy_app": ("Deploy ulang app", "pemilik", lambda: host("deploy")),
    "prune_images": ("Bersihkan image lama", "pemilik", lambda: host("prune")),
}
_BY_LABEL = {v[0]: k for k, v in ACTIONS.items()}


def can_act(role: str, aid: str) -> bool:
    return aid in ACTIONS and (role == "pemilik" or (role == "teknisi" and ACTIONS[aid][1] == "teknisi"))


def run_action(uid: str, role: str, aid: str, via: str) -> str:
    label, _, fn = ACTIONS[aid]
    res = fn()
    _audit(uid, role, aid, label, via=via, ok=res.get("ok"), error=res.get("error", ""))
    if not res.get("ok"):
        return f"❌ {label} gagal: {res.get('error')}"
    extra = res.get("note") or res.get("restarted") or res.get("message") or res.get("output") or "selesai"
    return f"✅ {label}: {extra}"


# ---------- Server & WhatsApp ----------

def _dur(s: int) -> str:
    d, h, m = s // 86400, s % 86400 // 3600, s % 3600 // 60
    return (f"{d} h " if d else "") + f"{h} j {m} m"


def srv_text() -> tuple[str, dict[str, Any]]:
    h, gw, (ok, ms) = host("status"), gateway_state(), noc_health()
    ob, ob_err = _noc("GET", "/api/bot/outbox/stats")
    lines = ["\U0001f5a5 Server"]
    if h.get("ok"):
        used = 100 - round(h["mem_avail_mb"] * 100 / max(h["mem_total_mb"], 1))
        lines.append(f"• Hidup {_dur(h['uptime_s'])} · beban {h['load'][0]} ({h['cpus']} CPU) · RAM {used}% · "
                     f"disk {h['disk_pct']}% ({h['disk_free_gb']} GB kosong)")
        for c in h["containers"]:
            icon = "✅" if c["state"] == "running" and "unhealthy" not in c["status"] else "❌"
            lines.append(f"  {icon} {c['svc']}: {c['status']}")
    else:
        lines.append(f"• ⚠️ {h.get('error')}")
    lines.append(f"\U0001f310 NOC: {'✅ sehat' if ok else '❌ tidak menjawab'} ({ms} ms)")
    lines.append("\U0001f4ac WhatsApp: %s · Telegram: %s" % (gw.get("whatsapp", "?"), gw.get("telegram", "?")))
    if ob:
        d = ob["last24h"]
        lines.append(f"\U0001f4e4 Antrean WA 24 jam: terkirim {d['sent']} · gagal {d['failed']} · menunggu {ob['pendingTotal']}")
        for f in ob["failed"][:3]:
            lines.append(f"  ✖ {f['phone']} {f.get('ref') or ''}: {(f.get('error') or '')[:80]}")
    else:
        lines.append(f"\U0001f4e4 Antrean WA: {ob_err}")
    return "\n".join(lines), {"host": h, "gateway": gw, "noc_ok": ok, "noc_ms": ms, "outbox": ob}


def srv_view(role: str, note: str = "") -> tuple[str, list[list[str]]]:
    text, facts = srv_text()
    rows = [[PFX_LOG + "app", PFX_LOG + "backend", PFX_LOG + "hermes"]]
    acts = [aid for aid in ACTIONS if can_act(role, aid)
            and (aid != "retry_wa" or (facts["outbox"] or {}).get("last24h", {}).get("failed"))]
    rows += [[PFX_DO + ACTIONS[a][0] for a in acts[i:i + 2]] for i in range(0, len(acts), 2)]
    rows += [[L_DIAG], [_p().LBL_SET, _p().LBL_HOME]]
    return _cut(((note + "\n\n") if note else "") + text), rows


def log_view(svc: str) -> str:
    res = host(f"logs {svc} 40")
    if not res.get("ok"):
        return f"❌ Log {svc}: {res.get('error')}"
    return _cut(f"\U0001f4dc Log {svc} (40 baris terakhir, rahasia disensor):\n{res['log'][-3500:] or '(kosong)'}")


# ---------- Diagnosa oleh model ----------

DIAG_SYSTEM = (
    "Kamu teknisi NOC sebuah ISP. Dari data status server di bawah (JSON), tentukan apakah ada masalah, penyebab paling "
    "mungkin, dan aksi perbaikan. Aksi HANYA boleh dari daftar ini (id: arti): %s. Jangan mengarang aksi lain; jangan "
    "mengusulkan aksi bila sistem normal. Jawab HANYA satu objek JSON: {\"kondisi\": \"normal\"|\"bermasalah\", "
    "\"ringkasan\": \"...\", \"penyebab\": \"...\", \"aksi\": [\"id\", ...], \"saran_manual\": \"...\"}. Bahasa Indonesia, singkat."
)


def parse_diagnosis(raw: str) -> dict[str, Any]:
    m = re.search(r"\{.*\}", raw, re.S)
    try:
        d = json.loads(m.group(0)) if m else {}
    except ValueError:
        d = {}
    if not isinstance(d, dict) or not d:
        return {"kondisi": "?", "ringkasan": raw.strip()[:800], "penyebab": "", "aksi": [], "saran_manual": ""}
    d["aksi"] = [a for a in (d.get("aksi") or []) if isinstance(a, str) and a in ACTIONS][:3]
    return d


def diagnose(problems: Optional[list[str]] = None) -> tuple[str, list[str]]:
    """(teks diagnosa, id aksi usulan). Model tanpa tools: hanya membaca fakta, memilih dari ACTIONS."""
    text, facts = srv_text()
    facts["problems"] = problems or []
    for svc in ("app", "hermes"):
        res = host(f"logs {svc} 30")
        facts[f"log_{svc}"] = res.get("log", res.get("error", ""))[-2500:]
    menu = ", ".join(f"{k}: {v[0]}" for k, v in ACTIONS.items())
    try:
        raw = _p()._call_model([{"role": "system", "content": DIAG_SYSTEM % menu},
                                {"role": "user", "content": json.dumps(facts, ensure_ascii=False, default=str)[:12000]}])
    except Exception as exc:  # noqa: BLE001 - model gagal: tetap tampilkan data, tanpa usulan aksi
        return _cut(f"\U0001fa7a Diagnosa: model tidak menjawab ({exc}).\n\n{text}"), []
    d = parse_diagnosis(raw)
    lines = [f"\U0001fa7a Diagnosa — kondisi: {d.get('kondisi', '?')}", str(d.get("ringkasan") or "")]
    if d.get("penyebab"):
        lines.append(f"Penyebab: {d['penyebab']}")
    if d.get("saran_manual"):
        lines.append(f"Saran manual: {d['saran_manual']}")
    if d["aksi"]:
        lines.append("Aksi usulan (jalan setelah Anda tekan Setujui):\n" + "\n".join(f"• {ACTIONS[a][0]}" for a in d["aksi"]))
    lines.append("\n" + text)
    return _cut("\n".join(x for x in lines if x)), d["aksi"]


def diag_rows(chat: str, role: str, aids: list[str]) -> list[list[str]]:
    allowed = [a for a in aids if can_act(role, a)]
    _proposals[chat] = (set(allowed), time.time())
    return [*([PFX_OK + ACTIONS[a][0]] for a in allowed), [L_SRV, L_DIAG], [_p().LBL_SET, _p().LBL_HOME]]


# ---------- Pengaturan bot ----------

def _toggle_on(name: str) -> bool:
    return _env(name, TOGGLES[name][1]) == "on"


def cfg_view(note: str = "") -> tuple[str, list[list[str]]]:
    s, err = _noc("GET", "/api/bot/settings")
    pm, _ = _noc("GET", "/api/payment-methods")
    lines = ["\U0001f6e0 Pengaturan bot"]
    lines += [f"• {v[0]}: {'NYALA' if _toggle_on(k) else 'MATI'}" for k, v in TOGGLES.items()]
    if s:
        lines.append(f"• Brand invoice: {s['brand'] or '(bawaan PT Net Synergy Inovate)'}")
        lines.append(f"• Jam kirim invoice: {s['sendHours'][0]:02d}.00–{s['sendHours'][1]:02d}.00 WIB")
    else:
        lines.append(f"• Brand & jam kirim: {err}")
    lines.append(f"• Metode bayar: {len(pm or [])}")
    rows = [[PFX_TOGGLE + f"{v[0]}: {'matikan' if _toggle_on(k) else 'nyalakan'}"] for k, v in TOGGLES.items()]
    rows += [[L_BRAND, L_HOURS], [L_PM, L_TH], [_p().LBL_SET, _p().LBL_HOME]]
    return ((note + "\n\n") if note else "") + "\n".join(lines), rows


def pm_view(note: str = "") -> tuple[str, list[list[str]]]:
    pm, err = _noc("GET", "/api/payment-methods")
    if pm is None:
        return err, [[L_CFG]]
    lines = [f"{i}. {m['name']}" + (f" {m['accountNumber']}" if m.get("accountNumber") else "")
             + (f" a.n. {m['accountName']}" if m.get("accountName") else "") + f" ({m['kind']})" for i, m in enumerate(pm, 1)]
    body = "\U0001f4b3 Metode bayar (tampil di invoice):\n" + ("\n".join(lines) or "(belum ada)")
    return ((note + "\n\n") if note else "") + body, \
        [*([f"{PFX_PM_DEL}{i}. {m['name']}"] for i, m in enumerate(pm, 1)), [L_PM_ADD], [L_CFG, _p().LBL_HOME]]


def th_view(note: str = "") -> tuple[str, list[list[str]]]:
    th, err = _noc("GET", "/api/thresholds")
    if th is None:
        return err, [[L_CFG]]
    lines = [f"• {k}: ambang {v.get('threshold') if v.get('threshold') is not None else '-'} · tahan {v.get('forSeconds')} dtk"
             for k, v in th.items()]
    return (((note + "\n\n") if note else "") + "\U0001f4cf Ambang batas alert:\n" + "\n".join(lines)
            + "\n\nBerlaku untuk mesin aturan setelah backend direstart."), \
        [[L_TH_EDIT], [PFX_DO + ACTIONS["restart_backend"][0]], [L_CFG, _p().LBL_HOME]]


# ---------- Laporan ----------

def report_text(rng: str) -> str:
    d, err = _noc("GET", f"/api/bot/report?range={rng}")
    if d is None:
        return err
    day = lambda s: f"{s[8:10]}/{s[5:7]}/{s[:4]}"  # noqa: E731
    title = f"\U0001f4ca Laporan harian {day(d['lastDay'])}" if rng == "day" else \
        f"\U0001f4ca Rekap 7 hari {day(d['fromDay'])}–{day(d['lastDay'])}"
    return "\n".join([
        title,
        f"\U0001f465 Pelanggan: {d['customers']['total']} · offline sekarang {d['customers']['offline']}",
        f"\U0001f6a8 Alert aktif: {d['alerts']['active']} · baru di periode ini: {d['alerts']['started']}",
        f"\U0001f4b0 Pembayaran tercatat RunsNet: {d['runsnetPayments']['count']} · {_rp(d['runsnetPayments']['total'])}",
        f"\U0001f9fe Struk Kasir dikirim NOC: {d['kasir']['count']} · {_rp(d['kasir']['total'])}",
        f"\U0001f4cc Tunggakan sekarang: {d['unpaid']['count']} invoice · {_rp(d['unpaid']['total'])}",
        f"\U0001f4ac WhatsApp: terkirim {d['whatsapp']['sent']} · gagal {d['whatsapp']['failed']} · nomor bot terdaftar {d['botPhones']}",
    ])


def tg_send_doc(chat: str, name: str, data: bytes, caption: str = "") -> None:
    token, boundary = _env("TELEGRAM_BOT_TOKEN"), uuid.uuid4().hex
    parts = [f"--{boundary}\r\nContent-Disposition: form-data; name=\"{k}\"\r\n\r\n{v}\r\n".encode()
             for k, v in (("chat_id", chat), ("caption", caption))]
    parts.append(f"--{boundary}\r\nContent-Disposition: form-data; name=\"document\"; filename=\"{name}\"\r\n"
                 "Content-Type: text/csv\r\n\r\n".encode() + data + b"\r\n")
    req = urllib.request.Request(f"https://api.telegram.org/bot{token}/sendDocument",
                                 data=b"".join(parts) + f"--{boundary}--\r\n".encode(),
                                 headers={"Content-Type": f"multipart/form-data; boundary={boundary}"})
    with urllib.request.urlopen(req, timeout=30):
        pass


def send_week(chat: str) -> str:
    text = report_text("week")
    try:
        raw = _p()._noc_raw("GET", "/api/bot/report?range=week&format=csv")
        tg_send_doc(chat, "pembayaran-7-hari.csv", raw, "Pembayaran RunsNet 7 hari")
    except Exception as exc:  # noqa: BLE001 - teks laporan tetap terkirim
        text += f"\n\n⚠️ CSV gagal: {exc}"
    return text


# ---------- Cari & kelola admin ----------

def find_text(q: str) -> str:
    d, err = _noc("GET", f"/api/bot/search?q={urllib.parse.quote(q)}")
    if d is None:
        return err
    lines = [f"\U0001f50d Hasil \"{q}\":"]
    for c in d["customers"]:
        u, net = c["unpaid"], ("\U0001f7e2 online" if c["online"] else "\U0001f534 offline")
        lines.append(f"• {c['name']} ({c['code']}) — {net} · "
                     f"{c['billing']} · nomor bot {c['botPhones']}/3"
                     + (f" · tunggakan {u['n']} ({_rp(u['total'])})" if u["n"] else ""))
    for r in d["receipts"]:
        lines.append(f"\U0001f9fe {r['code']} {r['custName']} {_rp(r['amount'])} ({r['paidAt'][:10]})")
    return _cut("\n".join(lines) if len(lines) > 1 else f"\U0001f50d Tidak ada yang cocok dengan \"{q}\".")


def adm_view(note: str = "") -> tuple[str, list[list[str]]]:
    a = admins()
    owners = sorted(_p()._tg_owners())
    lines = ["\U0001f465 Admin Telegram", *(f"• {o} — pemilik (NOC_TG_USERS)" for o in owners),
             *(f"• {u} — {r}" for u, r in sorted(a.items())),
             "\nCalon admin kirim /id ke bot ini untuk tahu ID Telegram-nya."]
    return ((note + "\n\n") if note else "") + "\n".join(lines), \
        [*([PFX_ADM_DEL + u] for u in sorted(a)), [L_ADM_ADD], [_p().LBL_SET, _p().LBL_HOME]]


def _save_admins(a: dict[str, str]) -> None:
    _save_env("NOC_TG_ADMINS", ",".join(f"{u}:{r}" for u, r in sorted(a.items())))


# ---------- Langkah menu ----------

def _ask(chat: str, kind: str, prompt: str) -> tuple[str, list[list[str]]]:
    _await[chat] = (kind, time.time())
    return prompt, [[_p().LBL_CANCEL]]


def _ask_confirm(chat: str, key: str, label: str, warning: str = "") -> tuple[str, list[list[str]]]:
    _confirm[chat] = (key, label, time.time())
    return f"⚠️ Yakin {label}?" + (f"\n{warning}" if warning else ""), [[PFX_YES + label], [_p().LBL_CANCEL]]


def _confirmed(chat: str, uid: str, role: str, label: str) -> tuple[str, list[list[str]]]:
    key, want, at = _confirm.pop(chat, ("", "", 0.0))
    if want != label or time.time() - at > CONFIRM_TTL_S:
        return hub(role, "⌛ Konfirmasi kedaluwarsa atau tidak cocok; ulangi dari menu.")
    if key.startswith("act:"):
        aid = key[4:]
        if not can_act(role, aid):
            return hub(role, "⛔ Peran Anda tidak boleh menjalankan aksi ini.")
        return srv_view(role, run_action(uid, role, aid, "manual"))
    if key.startswith("env:") and role == "pemilik":
        _, name, value = key.split(":")
        _save_env(name, value)
        _audit(uid, role, "toggle", name, value=value)
        return cfg_view(f"✅ {TOGGLES[name][0]}: {'NYALA' if value == 'on' else 'MATI'}.")
    if key.startswith("pm:") and role == "pemilik":
        _, err = _noc("DELETE", f"/api/payment-methods/{key[3:]}")
        _audit(uid, role, "payment_method_removed", key[3:])
        return pm_view(err or "✅ Metode bayar dihapus.")
    if key.startswith("adm:") and role == "pemilik":
        a = admins()
        a.pop(key[4:], None)
        _save_admins(a)
        _audit(uid, role, "admin_removed", key[4:])
        return adm_view(f"✅ Admin {key[4:]} dihapus.")
    return hub(role, "⛔ Tidak diizinkan.")


def _on_input(chat: str, uid: str, role: str, kind: str, text: str) -> tuple[str, list[list[str]]]:
    if kind == "find":
        return find_text(text), [[L_FIND], [_p().LBL_SET, _p().LBL_HOME]]
    if role != "pemilik":
        return hub(role, "⛔ Tidak diizinkan.")
    if kind in ("brand", "send_hours"):
        value = "" if text.strip() == "-" else text.strip()
        data, err = _noc("PUT", "/api/bot/settings", {"key": kind, "value": value})
        if data is not None:
            _audit(uid, role, "setting", kind, value=value)
        return cfg_view(err or "✅ Tersimpan.")
    if kind == "pm_add":
        f = [x.strip() for x in text.split("|")]
        body = {"kind": f[0].lower(), "name": f[1] if len(f) > 1 else ""}
        if body["kind"] == "bank":
            body |= {"accountNumber": f[2] if len(f) > 2 else "", "accountName": f[3] if len(f) > 3 else ""}
        _, err = _noc("POST", "/api/payment-methods", body)
        if not err:
            _audit(uid, role, "payment_method_added", body["name"])
        return pm_view(err or "✅ Metode bayar ditambahkan.")
    if kind == "th_edit":
        w = text.split()
        if len(w) != 3 or not re.fullmatch(r"-|\d+(\.\d+)?", w[1]) or not w[2].isdigit():
            return th_view("❌ Format: <jenis> <ambang|-> <detik>, mis. cpu 85 120")
        val = {w[0]: {"threshold": None if w[1] == "-" else float(w[1]), "forSeconds": int(w[2])}}
        _, err = _noc("PUT", "/api/thresholds", val)
        if not err:
            _audit(uid, role, "threshold", w[0], value=text)
        return th_view(err or "✅ Ambang disimpan.")
    if kind == "adm_add":
        w = text.split()
        if len(w) != 2 or not w[0].isdigit() or w[1] not in ("teknisi", "kasir"):
            return adm_view("❌ Format: <ID Telegram> teknisi|kasir")
        if w[0] in _p()._tg_owners():
            return adm_view("ID itu sudah pemilik.")
        a = admins()
        a[w[0]] = w[1]
        _save_admins(a)
        _audit(uid, role, "admin_added", w[0], role_new=w[1])
        return adm_view(f"✅ {w[0]} ditambahkan sebagai {w[1]}.")
    return hub(role)


def step(chat: str, uid: str, role: str, text: str) -> Optional[tuple[str, list[list[str]]]]:
    """Langkah menu admin -> (teks, tombol). None = bukan untuk modul ini."""
    P = _p()
    if text.split()[:1] == ["/id"]:
        return f"ID Telegram Anda: {uid}\nPeran: {role or 'belum terdaftar'}", ([] if not role else hub(role)[1])
    pending = _await.get(chat)
    if pending and time.time() - pending[1] > P.TG_AWAIT_TTL_S:
        _await.pop(chat, None)
        pending = None
    if text == P.LBL_CANCEL and (pending or chat in _confirm):
        _await.pop(chat, None)
        _confirm.pop(chat, None)
        return hub(role, "Dibatalkan.")
    if role != "pemilik" and text in (P.LBL_SET, P.LBL_HOME, "/start", "/menu"):
        return hub(role)
    feature_ok = {"pemilik": True, "teknisi": text in (L_SRV, L_DIAG, L_FIND), "kasir": text in (L_FIND, L_RPT, L_RPT_DAY, L_RPT_WEEK)}
    if text in ADMIN_LABELS:
        _await.pop(chat, None)
        if not feature_ok[role]:
            return hub(role, "⛔ Menu ini bukan untuk peran Anda.")
        if text == L_SRV:
            return srv_view(role)
        if text == L_DIAG:
            P._tg_send_text(chat, "⏳ Mendiagnosa (status server, log, antrean WA, lalu model)…")
            msg, aids = diagnose()
            return msg, diag_rows(chat, role, aids)
        if text == L_FIND:
            return _ask(chat, "find", "Ketik nama pelanggan, ID PPPoE, atau no. invoice struk:")
        if text == L_RPT:
            return "\U0001f4ca Laporan", [[L_RPT_DAY, L_RPT_WEEK], [P.LBL_SET, P.LBL_HOME]]
        if text == L_RPT_DAY:
            return report_text("day"), [[L_RPT_DAY, L_RPT_WEEK], [P.LBL_SET, P.LBL_HOME]]
        if text == L_RPT_WEEK:
            return send_week(chat), [[L_RPT_DAY, L_RPT_WEEK], [P.LBL_SET, P.LBL_HOME]]
        if text == L_CFG:
            return cfg_view()
        if text == L_BRAND:
            return _ask(chat, "brand", "Ketik nama brand untuk invoice & struk (kosongkan dengan tanda -):")
        if text == L_HOURS:
            return _ask(chat, "send_hours", "Ketik jam kirim invoice WIB, format mulai-selesai (mis. 8-20):")
        if text == L_PM:
            return pm_view()
        if text == L_PM_ADD:
            return _ask(chat, "pm_add", "Ketik metode bayar:\n• bank | BCA | 1234567890 | Nama pemilik rekening\n• tunai | Bayar di kantor NET.SI")
        if text == L_TH:
            return th_view()
        if text == L_TH_EDIT:
            return _ask(chat, "th_edit", "Ketik: <jenis> <ambang atau -> <detik tahan>\nmis. cpu 85 120")
        if text == L_ADM:
            return adm_view()
        if text == L_ADM_ADD:
            return _ask(chat, "adm_add", "Ketik: <ID Telegram> teknisi|kasir")
    if text.startswith(PFX_LOG):
        svc = text[len(PFX_LOG):].strip()
        if role not in ("pemilik", "teknisi") or svc not in LOG_SVCS:
            return hub(role, "⛔ Tidak diizinkan.")
        return log_view(svc), srv_view(role)[1]
    if text.startswith(PFX_YES):
        return _confirmed(chat, uid, role, text[len(PFX_YES):])
    if text.startswith(PFX_OK):
        aid = _BY_LABEL.get(text[len(PFX_OK):])
        allowed, at = _proposals.get(chat, (set(), 0.0))
        if not aid or aid not in allowed or time.time() - at > PROPOSAL_TTL_S or not can_act(role, aid):
            return hub(role, "⌛ Usulan diagnosa kedaluwarsa atau tidak berlaku; jalankan Diagnosa lagi.")
        allowed.discard(aid)
        return srv_view(role, run_action(uid, role, aid, "diagnosa"))
    if text.startswith(PFX_DO):
        aid = _BY_LABEL.get(text[len(PFX_DO):])
        if not aid or not can_act(role, aid):
            return hub(role, "⛔ Peran Anda tidak boleh menjalankan aksi ini.")
        return _ask_confirm(chat, f"act:{aid}", ACTIONS[aid][0])
    if text.startswith(PFX_TOGGLE) and role == "pemilik":
        for name, (label, _, warn) in TOGGLES.items():
            if text.startswith(PFX_TOGGLE + label + ":"):
                on = not _toggle_on(name)
                return _ask_confirm(chat, f"env:{name}:{'on' if on else 'off'}",
                                    f"{'nyalakan' if on else 'matikan'} {label}", warn if on else "")
    if text.startswith(PFX_PM_DEL) and role == "pemilik":
        idx = text[len(PFX_PM_DEL):].split(".")[0]
        pm, err = _noc("GET", "/api/payment-methods")
        if not pm or not idx.isdigit() or not 1 <= int(idx) <= len(pm):
            return pm_view(err or "❌ Metode tidak ditemukan.")
        m = pm[int(idx) - 1]
        return _ask_confirm(chat, f"pm:{m['id']}", f"hapus metode {m['name']}")
    if text.startswith(PFX_ADM_DEL) and role == "pemilik":
        target = text[len(PFX_ADM_DEL):].strip()
        return _ask_confirm(chat, f"adm:{target}", f"hapus admin {target}")
    if pending and not text.startswith("/"):
        _await.pop(chat, None)
        return _on_input(chat, uid, role, pending[0], text)
    return None


# ---------- Loop latar: diagnosa otomatis & laporan pagi ----------

def _recipients(roles: tuple[str, ...]) -> list[tuple[str, str]]:
    out = [(o, "pemilik") for o in sorted(_p()._tg_owners())] if "pemilik" in roles else []
    return out + [(u, r) for u, r in sorted(admins().items()) if r in roles]


def problems_from(h: dict[str, Any], noc_ok: bool, prev_noc_fail: bool, ob: Optional[dict[str, Any]]) -> list[str]:
    out = [] if noc_ok or not prev_noc_fail else ["noc_down"]  # 2 siklus berturut-turut: bukan restart deploy sesaat
    if h.get("ok"):
        out += [f"{c['svc']}_{c['state']}" for c in h["containers"]
                if c["svc"] in ("app", "backend", "postgres", "genieacs") and c["state"] != "running"]
        out += ["disk_full"] if h["disk_pct"] >= 90 else []
        out += ["mem_low"] if h["mem_avail_mb"] < 300 else []
    if ob and ob["last24h"]["failed"] >= 3:
        out.append("wa_failed")
    return out


def watch_cycle() -> None:
    if not _toggle_on("NOC_TG_AUTODIAG"):
        return
    h, (ok, _) = host("status"), noc_health()
    ob, _ = _noc("GET", "/api/bot/outbox/stats") if ok else (None, "")
    with _state_lock:
        st = _load_state()
        probs = problems_from(h, ok, bool(st.get("noc_fail")), ob)
        st["noc_fail"] = not ok
        now = time.time()
        fresh = [p for p in probs if now - st.get("seen", {}).get(p, 0) > 3 * 3600]  # masalah sama: maks 1x / 3 jam
        st.setdefault("seen", {}).update({p: now for p in fresh})
        _save_state(st)
    if not fresh:
        return
    msg, aids = diagnose(probs)
    for uid, role in _recipients(("pemilik", "teknisi")):
        try:
            _p()._tg_send_kb(uid, "\U0001f6a8 Diagnosa otomatis: " + ", ".join(fresh) + "\n\n" + msg, diag_rows(uid, role, aids))
        except Exception:  # noqa: BLE001
            logger.warning("bot-pelanggan/admin: kirim diagnosa ke %s gagal", uid, exc_info=True)


def report_cycle(now: Optional[datetime] = None) -> None:
    now = now or datetime.now(WIB)
    if not _toggle_on("NOC_TG_REPORT") or now.hour != 7:
        return
    today = now.strftime("%Y-%m-%d")
    with _state_lock:
        st = _load_state()
        if st.get("report_day") == today:
            return
        st["report_day"] = today
        _save_state(st)
    for uid, role in _recipients(("pemilik", "kasir")):
        try:
            text = send_week(uid) if now.weekday() == 0 else report_text("day")  # Senin: rekap 7 hari + CSV
            _p()._tg_send_kb(uid, text, hub(role)[1])
        except Exception:  # noqa: BLE001
            logger.warning("bot-pelanggan/admin: kirim laporan ke %s gagal", uid, exc_info=True)
