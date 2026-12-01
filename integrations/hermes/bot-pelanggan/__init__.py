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
import json
import logging
import os
import re
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, Optional

logger = logging.getLogger(__name__)

OWNER_PREFIX = "[owner reply] "
NOC_TIMEOUT_S = 120  # ganti WiFi menunggu modem membaca ulang nilai (2 band)
LLM_TIMEOUT_S = 60
HISTORY_TURNS = 6
HISTORY_TTL_S = 30 * 60
SOUL = (Path(__file__).with_name("soul.md")).read_text(encoding="utf-8")
FAIL_TEXT = "Maaf Kak, sistem kami sedang ada kendala. Coba lagi sebentar, atau ketik *ADMIN* untuk dibantu petugas. 🙏"

_locks: dict[str, asyncio.Lock] = {}
_history: dict[str, tuple[float, list[dict[str, str]]]] = {}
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


def _post_noc(payload: dict[str, Any]) -> dict[str, Any]:
    base = _env("NOC_BOT_URL") or _env("NOC_API_URL")
    req = urllib.request.Request(
        f"{base.rstrip('/')}/api/bot/inbound",
        data=json.dumps(payload).encode("utf-8"),
        method="POST",
        headers={
            "Content-Type": "application/json",
            # Bawaan: key plugin `noc` (harus read-write, pemilik ber-izin cpe:manage).
            "Authorization": f"Bearer {_env('NOC_BOT_API_KEY') or _env('NOC_API_KEY')}",
        },
    )
    with urllib.request.urlopen(req, timeout=NOC_TIMEOUT_S) as res:
        return json.loads(res.read().decode("utf-8"))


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


def _ask_model(chat: str, prompt: str) -> str:
    now = time.time()
    seen, past = _history.get(chat, (now, []))
    if now - seen > HISTORY_TTL_S:
        past = []
    answer = _call_model([{"role": "system", "content": SOUL}, *past, {"role": "user", "content": prompt}])
    # Riwayat menyimpan tulisan pelanggan saja; konteks NOC selalu dikirim baru tiap giliran.
    asked = prompt.split("[PESAN PELANGGAN]\n", 1)[-1]
    past = [*past, {"role": "user", "content": asked}, {"role": "assistant", "content": answer}][-2 * HISTORY_TURNS:]
    if len(_history) > 2000:
        _history.clear()
    _history[chat] = (now, past)
    return answer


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
            try:
                answer = await asyncio.to_thread(_ask_model, chat, res["text"])
            except Exception as exc:  # noqa: BLE001 - model gagal: pelanggan tetap dapat jawaban jujur
                logger.error("bot-pelanggan: model gagal: %s", exc)
                answer = FAIL_TEXT
            await _send(adapter, chat, answer or FAIL_TEXT)


def on_inbound(event: Any = None, gateway: Any = None, **_: Any) -> Optional[dict[str, Any]]:
    src = getattr(event, "source", None)
    if getattr(getattr(src, "platform", None), "value", "") != "whatsapp" or src.chat_type != "dm":
        return None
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

    task = asyncio.get_running_loop().create_task(_handle(adapter, src.chat_id, payload))
    _tasks.add(task)
    task.add_done_callback(_tasks.discard)
    return {"action": "skip", "reason": "bot-pelanggan"}


def register(ctx: Any) -> None:
    ctx.register_hook("pre_gateway_dispatch", on_inbound)
