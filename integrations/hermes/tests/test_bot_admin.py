"""Uji menu Telegram admin plugin bot-pelanggan tanpa Hermes/NOC/server: `python integrations/hermes/tests/test_bot_admin.py`.

Plugin dimuat seperti loader Hermes (package + submodule), NOC/agen host/model/Telegram diganti tiruan.
"""
import importlib.util
import json
import os
import sys
import tempfile
import time
import types
from datetime import datetime
from pathlib import Path

PLUGIN = Path(__file__).resolve().parents[1] / "bot-pelanggan"
saved_env: dict[str, str] = {}
cfg = types.ModuleType("hermes_cli.config")
cfg.save_env_value = lambda k, v: saved_env.__setitem__(k, v)
sys.modules["hermes_cli"] = types.ModuleType("hermes_cli")
sys.modules["hermes_cli.config"] = cfg
os.environ.update({"NOC_TG_USERS": "100", "NOC_TG_ADMINS": "200:teknisi,300:kasir,400:bos", "NOC_API_URL": "http://noc.test"})
for k in ("NOC_BOT_INVOICE", "NOC_KASIR", "NOC_TG_AUTODIAG", "NOC_TG_REPORT"):
    os.environ.pop(k, None)

spec = importlib.util.spec_from_file_location("hermes_plugins.bot_pelanggan", PLUGIN / "__init__.py",
                                              submodule_search_locations=[str(PLUGIN)])
bp = importlib.util.module_from_spec(spec)
sys.modules["hermes_plugins"] = types.ModuleType("hermes_plugins")
sys.modules["hermes_plugins"].__path__ = []
sys.modules[spec.name] = bp
spec.loader.exec_module(bp)
ad = bp.admin
ad.STATE_FILE = os.path.join(tempfile.mkdtemp(), "state.json")

calls: list = []
sent: list = []
docs: list = []
host_calls: list = []
model_reply = {"text": ""}


def fake_noc(method, path, body=None):
    calls.append((method, path, body))
    if path == "/api/bot/audit":
        return {"ok": True}
    if path == "/api/bot/outbox/stats":
        return {"data": {"last24h": {"sent": 5, "failed": 4, "pending": 0}, "pendingTotal": 0,
                         "failed": [{"phone": "6281", "ref": "K1", "error": "bridge 500"}]}}
    if path == "/api/bot/outbox/retry":
        return {"data": {"count": 4}}
    if path == "/api/bot/settings":
        return {"data": {"brand": (body or {}).get("value", "NET.SI"), "sendHours": [8, 20]}}
    if path == "/api/payment-methods" and method == "GET":
        return {"data": [{"id": "pm-1", "kind": "bank", "name": "BCA", "accountNumber": "123", "accountName": "PT"}]}
    if path.startswith("/api/payment-methods"):
        return {"data": {}}
    if path == "/api/thresholds":
        return {"data": {"cpu": {"threshold": 90, "forSeconds": 60}, "offline": {"threshold": None, "forSeconds": 300}}}
    if path.startswith("/api/bot/report"):
        return {"data": {"fromDay": "2026-11-26", "lastDay": "2026-12-02", "customers": {"total": 73, "offline": 4},
                         "alerts": {"active": 11, "started": 2}, "runsnetPayments": {"count": 2, "total": 350000},
                         "kasir": {"count": 1, "total": 250000}, "unpaid": {"count": 53, "total": 11950000},
                         "botPhones": 1, "whatsapp": {"sent": 7, "failed": 0}}}
    if path.startswith("/api/bot/search"):
        return {"data": {"customers": [{"id": "c-1", "code": "1706002", "name": "Budi", "online": False, "billing": "isolir",
                                        "botPhones": 0, "unpaid": {"n": 1, "total": 150000}}],
                         "receipts": [{"code": "K1", "custName": "Budi", "amount": 250000, "paidAt": "2026-12-02T03:00:00Z"}]}}
    if path.startswith("/api/bot/receipts"):
        return {"data": []}
    if path.startswith("/api/alerts?"):
        return {"data": ALERTS[int(path.split("offset=")[1]) if "offset=" in path else 0:][:5] if "limit=5" in path else ALERTS[:1],
                "meta": {"total": len(ALERTS)}}
    if path.startswith("/api/alerts/") and path.endswith("/handle"):
        return {"data": {"ok": True}}
    if path == "/api/anomalies/diagnostics":
        return {"data": {"id": "run-1", "status": "done", "customerName": "Budi", "verdictLayer": "optik",
                         "verdictScope": "own", "verdictDetail": "Redaman -29 dBm"}}
    if path == "/api/bot/chats":
        return {"data": [{"phone": "62811", "name": "Budi", "waiting": True, "paused": False,
                          "last": {"r": "u", "t": "internet mati kak", "at": "2026-12-03T10:00:00Z"}}]}
    if path.startswith("/api/bot/recipients"):
        return {"data": [{"phone": "62811", "name": "Budi"}, {"phone": "62822", "name": "Sari"}]}
    if path.startswith("/api/bot/customers/"):
        return {"data": {"invoiceCode": "INV1", "phone": "62811", "caption": "🧾 Pengingat Tagihan"}}
    if path in ("/api/bot/sessions", "/api/bot/history"):
        return {"data": [] if method == "GET" else {}}
    if path == "/api/bot/phones/candidates":
        return {"data": [{"code": "1706002", "name": "Budi", "phone": "62811", "status": "Active"}]}
    if path.startswith("/api/bot/phones?code="):
        return {"data": {"name": "Budi", "phones": [{"phone": "62811", "role": "primary"}]}}
    raise AssertionError(f"tak terduga: {method} {path}")


def fake_host(cmd):
    host_calls.append(cmd)
    if cmd == "status":
        return {"ok": True, "uptime_s": 90000, "load": [0.5, 0.4, 0.3], "cpus": 2, "mem_total_mb": 9000, "mem_avail_mb": 6000,
                "disk_pct": 8.4, "disk_free_gb": 420, "containers": [
                    {"svc": "app", "state": "exited", "status": "Exited (1)"},
                    {"svc": "backend", "state": "running", "status": "Up"}]}
    if cmd.startswith("logs"):
        return {"ok": True, "log": "Error: ECONNREFUSED token=***"}
    return {"ok": True, "restarted": cmd.split()[-1]}


bp._noc_request = fake_noc
bp._noc_raw = lambda m, p, b=None: b"tanggal,kode\n2026-12-02,P1\n"
pn = bp.panel
pn.send = lambda chat, text, rows: sent.append((chat, text, rows))
tg_calls: list = []


_mid = [900]


def fake_tg(method, **p):
    tg_calls.append((method, p))
    if method != "sendMessage":
        return True
    _mid[0] += 1
    return {"message_id": _mid[0]}


pn.tg = fake_tg
ALERTS = [{"id": f"a{i}", "type": "offline", "severity": "critical", "title": f"Pelanggan {i} offline", "message": "PPPoE putus",
           "startedAt": 1764729600, "customerId": "c-1" if i == 1 else None, "routerId": "r-1" if i == 2 else None}
          for i in range(1, 8)]
wa_sent: list = []
bp._bridge = lambda path, body: wa_sent.append((path, body))
bp._call_model = lambda messages: model_reply["text"]
ad.host = fake_host
ad.noc_health = lambda: (True, 42)
ad.gateway_state = lambda: {"whatsapp": "connected", "telegram": "connected"}
ad.tg_send_doc = lambda chat, name, data, caption="": docs.append((chat, name, data))
ad.ACTIONS = {k: (v[0], v[1], (lambda c=k: fake_host(c.replace("_", " ", 1)))) for k, v in ad.ACTIONS.items()}


def step(uid, text):
    return bp._tg_step(uid, uid, ad.role_of(uid), text)


def flat(rows):
    return [b for r in rows for b in r]


# --- peran ---
assert ad.admins() == {"200": "teknisi", "300": "kasir"}, "peran tak dikenal diabaikan"
assert [ad.role_of(u) for u in ("100", "200", "300", "999")] == ["pemilik", "teknisi", "kasir", None]
t, rows = step("999", "/id")
assert "ID Telegram Anda: 999" in t and rows == []
assert step("999", ad.L_SRV) is None, "orang asing tidak dapat menu"
t, rows = step("200", "halo")
assert "peran teknisi" in t and flat(rows) == [pn.S_INC, pn.S_CUS, ad.L_SRV, ad.L_DIAG, pn.L_REFRESH, pn.L_CLEAN], (t, rows)
t, _ = step("300", ad.L_SRV)
assert "⛔" in t, "kasir tidak boleh server"
t, _ = step("300", bp.PFX_OP_DEL + "628")
assert "peran kasir" in t, "kasir tidak boleh operator: kembali ke menunya"
assert ad.permitted("kasir", "300", bp.LBL_RCPT) and not ad.permitted("teknisi", "200", bp.LBL_RCPT)
t, _ = step("300", bp.LBL_RCPT)
assert "Tidak ada struk" in t, "kasir boleh struk"

# --- server & aksi manual dengan konfirmasi ---
t, rows = step("200", ad.L_SRV)
assert "❌ app: Exited (1)" in t and "gagal 4" in t, t
b = flat(rows)
assert ad.PFX_DO + "Restart app NOC" in b and ad.PFX_DO + "Kirim ulang WA gagal" in b
assert ad.PFX_DO + "Deploy ulang app" not in b, "teknisi tidak boleh deploy"
assert "⛔" in step("200", ad.PFX_DO + "Deploy ulang app")[0]
t, rows = step("200", ad.PFX_DO + "Restart app NOC")
assert t.startswith("⚠️ Yakin Restart app NOC") and rows[0] == [ad.PFX_YES + "Restart app NOC"]
host_calls.clear()
t, _ = step("200", ad.PFX_YES + "Restart app NOC")
assert t.startswith("✅ Restart app NOC") and "restart app" in host_calls, (t, host_calls)
assert any(c[1] == "/api/bot/audit" and c[2]["action"] == "tg_restart_app" and c[2]["detail"]["telegram"] == "200" for c in calls)
assert "kedaluwarsa" in step("200", ad.PFX_YES + "Restart app NOC")[0], "konfirmasi sekali pakai"
step("200", ad.PFX_DO + "Restart backend")
ad._confirm["200"] = (ad._confirm["200"][0], ad._confirm["200"][1], time.time() - 999)
assert "kedaluwarsa" in step("200", ad.PFX_YES + "Restart backend")[0]
step("100", ad.PFX_DO + "Deploy ulang app")
assert ad.is_admin_text("100", bp.LBL_CANCEL), "Batal di konfirmasi pemilik tertangkap menu ini, bukan agent"
assert step("100", bp.LBL_CANCEL)[0].startswith("Dibatalkan.") and "100" not in ad._confirm
assert "ECONNREFUSED" in step("200", ad.PFX_LOG + "app")[0]
assert "⛔" in step("200", ad.PFX_LOG + "../etc")[0]

# --- diagnosa model: hanya aksi daftar putih, jalan setelah Setujui ---
bp._tg_send_text = lambda chat, text: None
model_reply["text"] = 'Hasil: {"kondisi":"bermasalah","ringkasan":"app mati","penyebab":"crash","aksi":["restart_app","rm_rf","deploy_app"]}'
t, rows = step("200", ad.L_DIAG)
b = flat(rows)
assert "app mati" in t and ad.PFX_OK + "Restart app NOC" in b
assert not any("rm_rf" in x for x in b) and ad.PFX_OK + "Deploy ulang app" not in b, "teknisi: deploy tak diusulkan"
t, _ = step("200", ad.PFX_OK + "Restart app NOC")
assert t.startswith("✅ Restart app NOC"), t
assert "kedaluwarsa" in step("200", ad.PFX_OK + "Restart app NOC")[0], "setujui sekali saja"
assert "kedaluwarsa" in step("300", ad.PFX_OK + "Restart app NOC")[0] or "⛔" in step("300", ad.PFX_OK + "x")[0]
assert ad.parse_diagnosis("bukan json")["aksi"] == []
model_reply["text"] = "{rusak"
t, rows = step("100", ad.L_DIAG)
assert "rusak" in t and not any(x.startswith(ad.PFX_OK) for x in flat(rows))

# --- pengaturan (pemilik) ---
t, rows = step("100", ad.L_CFG)
assert "Invoice otomatis: MATI" in t and ad.PFX_TOGGLE + "Invoice otomatis: nyalakan" in flat(rows)
assert "⛔" in step("200", ad.L_CFG)[0]
t, rows = step("100", ad.PFX_TOGGLE + "Invoice otomatis: nyalakan")
assert "PELANGGAN SUNGGUHAN" in t
t, _ = step("100", ad.PFX_YES + "nyalakan Invoice otomatis")
assert saved_env["NOC_BOT_INVOICE"] == "on" and os.environ["NOC_BOT_INVOICE"] == "on" and "Invoice otomatis: NYALA" in t
step("100", ad.L_BRAND)
t, _ = step("100", "-")
assert ("PUT", "/api/bot/settings", {"key": "brand", "value": ""}) in calls
step("100", ad.L_PM_ADD)
step("100", "bank | BRI | 999 | Net Synergy")
assert ("POST", "/api/payment-methods", {"kind": "bank", "name": "BRI", "accountNumber": "999", "accountName": "Net Synergy"}) in calls
step("100", ad.PFX_PM_DEL + "1. BCA")
step("100", ad.PFX_YES + "hapus metode BCA")
assert ("DELETE", "/api/payment-methods/pm-1", None) in calls
step("100", ad.L_TH_EDIT)
assert "Format" in step("100", "cpu sembilan 60")[0]
step("100", ad.L_TH_EDIT)
step("100", "offline - 600")
assert ("PUT", "/api/thresholds", {"offline": {"threshold": None, "forSeconds": 600}}) in calls

# --- kelola admin ---
step("100", ad.L_ADM_ADD)
step("100", "555 kasir")
assert saved_env["NOC_TG_ADMINS"] == "200:teknisi,300:kasir,555:kasir"
step("100", ad.PFX_ADM_DEL + "555")
step("100", ad.PFX_YES + "hapus admin 555")
assert saved_env["NOC_TG_ADMINS"] == "200:teknisi,300:kasir"
assert "⛔" in step("200", ad.L_ADM)[0]

# --- cari & laporan ---
step("300", ad.L_FIND)
t, _ = step("300", "budi")
assert "Budi (1706002)" in t and "isolir" in t and "tunggakan 1 (Rp 150.000)" in t and "K1" in t
t, _ = step("300", ad.L_RPT_WEEK)
assert "Rekap 7 hari 26/11/2026–02/12/2026" in t and "Rp 11.950.000" in t and docs[-1][0] == "300"
assert "⛔" in step("200", ad.L_RPT)[0], "teknisi: laporan keuangan bukan untuknya"

# --- loop latar ---
sent.clear()
model_reply["text"] = '{"kondisi":"bermasalah","ringkasan":"app exited","aksi":["restart_app"]}'
ad.watch_cycle()
assert sorted(s[0] for s in sent) == ["100", "200"], sent
assert all("app_exited" in s[1] and [ad.PFX_OK + "Restart app NOC"] in s[2] for s in sent)
sent.clear()
ad.watch_cycle()
assert sent == [], "masalah sama tidak diulang dalam 3 jam"
assert ad.problems_from({"ok": False}, False, False, None) == [] and ad.problems_from({"ok": False}, False, True, None) == ["noc_down"]
sent.clear(); docs.clear()
ad.report_cycle(datetime(2026, 12, 7, 6, 59, tzinfo=ad.WIB))
assert sent == []
ad.report_cycle(datetime(2026, 12, 7, 7, 1, tzinfo=ad.WIB))  # Senin: rekap + CSV
ad.report_cycle(datetime(2026, 12, 7, 7, 30, tzinfo=ad.WIB))
assert sorted(s[0] for s in sent) == ["100", "300"] and len(docs) == 2, (sent, docs)

# --- saklar dibaca tiap siklus ---
calls.clear()
os.environ["NOC_BOT_INVOICE"] = "off"; os.environ["NOC_KASIR"] = ""
assert bp._invoice_cycle() == 0 and bp._outbox_cycle() == 0 and calls == []

# --- panel: plugin noc tiruan (COMMANDS & alur bertahap) ---
noc_runs: list = []
noc = types.ModuleType("hermes_plugins.noc")
noc.COMMANDS = {n: (lambda a, n=n: f"*{n}* {a}".strip(),) for n in
                ("ringkas", "offline", "lemah", "router", "olt", "koneksi", "tunggakan", "isolir", "cek", "penyebab", "optik", "ping", "riwayat")}
noc._safe = lambda fn: fn
noc._tg_csv = lambda chat: noc_runs.append(("csv", chat))
noc._tg_state = lambda chat: {}
noc._tg_press = lambda chat, st, act, arg: noc_runs.append((act, chat))
sys.modules["hermes_plugins.noc"] = noc

# Setiap tombol di setiap layar yang bisa dicapai punya penangan (tidak jatuh ke agent / None), per peran.
SKIP = (ad.PFX_YES, ad.PFX_OK)  # menjalankan aksi; diuji terpisah
for uid in ("100", "200", "300"):
    role = ad.role_of(uid)
    seen, queue = set(), [bp.LBL_HOME]
    while queue:
        label = queue.pop(0)
        if label in seen or label.startswith(SKIP) or label == pn.L_CLEAN:
            continue
        seen.add(label)
        res = step(uid, label)
        assert res is not None, (role, label)
        ad._await.pop(uid, None); bp._tg_await.pop(uid, None); ad._confirm.pop(uid, None)
        if "⛔" not in res[0]:
            queue += [b for r in res[1] for b in r]
    assert len(seen) > {"pemilik": 40, "teknisi": 20, "kasir": 8}[role], (role, len(seen))
    assert all(len(pn.cb_data(x).encode()) <= 64 for x in seen), "callback_data maks 64 byte"
    assert {"pemilik": True, "teknisi": False, "kasir": False}[role] == (pn.S_WA in seen), (role, "WhatsApp hanya pemilik")
    assert (pn.S_INC in seen) == (role != "kasir") and (pn.S_BILL in seen) == (role != "teknisi")
long = "9. \U0001f464 " + "Nama Pelanggan Yang Sangat Panjang Sekali" * 2
assert pn.label_of(pn.cb_data(long)) == long and pn.cb_data(long).startswith("adm:#")

# Insiden: daftar 5 per halaman, detail, tandai ditangani (konfirmasi), diagnosa, pengumuman
t, rows = step("200", pn.S_INC)
assert "7 alert aktif" in t and flat(rows)[:5] == [f"{i}. \U0001f6a8 Pelanggan {i} offline" for i in range(1, 6)] and pn.L_NEXT in flat(rows)
t, rows = step("200", pn.L_NEXT)
assert "6. [critical] Pelanggan 6" in t and pn.L_PREV in flat(rows) and pn.L_NEXT not in flat(rows)
t, rows = step("200", "6. \U0001f6a8 Pelanggan 6 offline")
assert "PPPoE putus" in t and "Sejak: 03/12 09.40 WIB" in t and flat(rows)[0] == pn.L_HANDLE and pn.L_ANN not in flat(rows)
t, rows = step("200", pn.L_HANDLE)
assert t.startswith("⚠️ Yakin tandai alert ditangani")
calls.clear()
t, _ = step("200", ad.PFX_YES + "tandai alert ditangani")
assert ("POST", "/api/alerts/a6/handle", None) in calls and "ditandai ditangani" in t
step("200", pn.S_INC)
t, rows = step("200", "1. \U0001f6a8 Pelanggan 1 offline")
assert pn.L_DIAG_C in flat(rows)
t, _ = step("200", pn.L_DIAG_C)
assert ("POST", "/api/anomalies/diagnostics", {"customerId": "c-1"}) in calls and "Lapisan: optik" in t, t
t, rows = step("100", "2. \U0001f6a8 Pelanggan 2 offline")
assert pn.L_ANN in flat(rows)
assert "⛔" in step("200", pn.L_ANN)[0], "teknisi tidak boleh mengumumkan"
t, rows = step("100", pn.L_ANN)
assert "Penerima: 2 pelanggan" in t and "Info Gangguan" in t and pn.L_ANN_SEND in flat(rows)
step("100", pn.L_ANN_EDIT)
t, _ = step("100", "Ada perbaikan kabel di Jl. Merdeka")
assert "Jl. Merdeka" in t
pn.ANNOUNCE_GAP_S = 0
t, _ = step("100", pn.L_ANN_SEND)
assert "Yakin kirim pengumuman ke 2 pelanggan" in t
wa_sent.clear(); sent.clear()
t, _ = step("100", ad.PFX_YES + "kirim pengumuman ke 2 pelanggan")
assert "Mengirim ke 2 pelanggan" in t
for _ in range(50):
    if sent:
        break
    time.sleep(0.05)
assert [b["chatId"] for _, b in wa_sent] == ["62811@s.whatsapp.net", "62822@s.whatsapp.net"] and "2 terkirim" in sent[0][1], (wa_sent, sent)
step("100", "2. \U0001f6a8 Pelanggan 2 offline"); step("100", pn.L_ANN); step("100", pn.L_ANN_SEND)
assert "menit lagi" in step("100", ad.PFX_YES + "kirim pengumuman ke 2 pelanggan")[0], "pengumuman dibatasi 1x / 30 menit"

# Pelanggan: cari -> kartu (satu hasil langsung kartu) -> perintah noc di panel, pengingat (kasir boleh)
t, _ = step("200", pn.S_CUS)
assert "Ketik nama" in t and ad._await["200"][0] == "cust"
t, rows = step("200", "budi")
assert "Budi (1706002)" in t and "\U0001f534 offline" in t and pn.L_REMIND not in flat(rows), "teknisi: tanpa pengingat"
t, _ = step("200", "\U0001f9ed Penyebab")
assert "penyebab 1706002" in t and "*" not in t
step("300", pn.S_CUS); t, rows = step("300", "budi")
assert flat(rows)[0] == pn.L_REMIND and "⛔" in step("300", "\U0001f3d3 Ping")[0]
t, _ = step("300", pn.L_REMIND)
assert t.startswith("⚠️ Yakin kirim pengingat INV1 ke 62811")
bp._noc_raw = lambda m, p, b=None: b"PNG"
wa_sent.clear()
t, _ = step("300", ad.PFX_YES + "kirim pengingat INV1 ke 62811")
assert "✅ Pengingat INV1 terkirim ke 62811" in t and wa_sent[0][0] == "/send-media" and wa_sent[0][1]["caption"].startswith("🧾")

# WhatsApp: kotak masuk -> chat -> balas (bot dijeda dulu, dicatat), alur noc dibuka sebagai pesan noc
t, rows = step("100", pn.L_INBOX)
assert "⏳ Budi" in t and "internet mati kak" in t
step("100", "1. \U0001f4ac Budi")
step("100", pn.L_REPLY)
calls.clear(); wa_sent.clear()
t, rows = step("100", "Siap kak, teknisi meluncur")
assert ("POST", "/api/bot/sessions", {"phone": "62811", "action": "pause"}) in calls and wa_sent[0][1]["message"] == "Siap kak, teknisi meluncur"
assert "✅ Terkirim" in t and flat(rows)[1] == bp.PFX_SES_CLOSE + "62811"
step("100", pn.L_GROUPS)
time.sleep(0.05)
assert ("grup", "100") in noc_runs

# Batas simpan chat
step("100", pn.L_KEEP)
assert "1–47" in step("100", "99")[0]
step("100", pn.L_KEEP); step("100", "6")
assert saved_env["NOC_TG_KEEP_HOURS"] == "6" and pn.keep_hours() == 6

# Tampil: tombol inline lama = ubah pesan itu; tombol keyboard / ketikan = layar baru bertombol keyboard, layar lama &
# pesan pengguna dihapus (chat hanya berisi layar terbaru)
tg_calls.clear()
pn.on_callback({"id": "q1", "from": {"id": 100}, "data": "adm:" + pn.L_REFRESH, "message": {"chat": {"id": 100}, "message_id": 50}})
assert [m for m, _ in tg_calls] == ["answerCallbackQuery", "editMessageText"] and tg_calls[1][1]["message_id"] == 50
tg_calls.clear()
pn.on_text("100", "100", "pemilik", "/menu", 77)
assert [m for m, _ in tg_calls] == ["sendMessage", "deleteMessage", "deleteMessage"], tg_calls
kb = tg_calls[0][1]["reply_markup"]
assert kb["keyboard"][0] == [{"text": pn.S_INC}, {"text": pn.S_CUS}] and kb["is_persistent"] and "inline_keyboard" not in kb
assert tg_calls[1][1]["message_id"] == 50 and tg_calls[2][1]["message_id"] == 77
new = pn._panel["100"]
tg_calls.clear()
pn.on_text("100", "100", "pemilik", pn.S_INC, 78)
assert [m for m, _ in tg_calls] == ["sendMessage", "deleteMessage", "deleteMessage"] and tg_calls[1][1]["message_id"] == new
assert "alert aktif" in tg_calls[0][1]["text"] and pn._panel["100"] != new
tg_calls.clear()
pn.on_callback({"id": "q2", "from": {"id": 999}, "data": "adm:x", "message": {"chat": {"id": 999}, "message_id": 5}})
assert tg_calls[0][1]["show_alert"] and len(tg_calls) == 1, "orang asing ditolak"
for x in (pn.S_INC, "3. \U0001f464 Budi", "/menu", "menu", bp.LBL_CANCEL):
    assert bp._is_menu_text("100", x), x

# Petugas kebersihan: hapus rentang nomor lama, panel & CSV dilindungi, pesan > 48 jam tidak disentuh
os.environ["NOC_TG_KEEP_HOURS"] = "12"
st = ad._load_state(); st["jan"] = {}; ad._save_state(st)
now = time.time()
for mid, age_h in ((10, 50), (20, 30), (30, 13), (40, 1)):
    pn.mark("7", mid)
st = ad._load_state()
st["jan"]["7"]["marks"] = [[10, now - 50 * 3600], [20, now - 30 * 3600], [30, now - 13 * 3600], [40, now - 3600]]
st["jan"]["7"]["keep"] = [25]; st["jan"]["7"]["panel"] = 22
ad._save_state(st)
tg_calls.clear()
pn.janitor_cycle(now)
ids = [i for m, p in tg_calls if m == "deleteMessages" for i in p["message_ids"]]
assert ids == [i for i in range(20, 31) if i not in (22, 25)], ids
tg_calls.clear()
pn.janitor_cycle(now)
assert not tg_calls, "rentang yang sudah dibersihkan tidak diulang"
pn.janitor_cycle(now, only="7")
ids = [i for m, p in tg_calls if m == "deleteMessages" for i in p["message_ids"]]
assert ids == list(range(31, 41)), ids
print("admin ok")

# Bukti transfer: isi struk dari Gemini dirapikan ke bentuk validator NOC; gambar lain lewat alur pesan biasa
import asyncio, io as _io, urllib.request as _ur
os.environ["GOOGLE_API_KEY"] = "k-test"
gem = {"text": ""}
def fake_urlopen(req, timeout=0):
    assert req.full_url.endswith("gemini-flash-lite-latest:generateContent") and req.get_header("X-goog-api-key") == "k-test"
    return _io.BytesIO(json.dumps({"candidates": [{"content": {"parts": [{"text": gem["text"]}]}}]}).encode())
_ur.urlopen = fake_urlopen
gem["text"] = json.dumps({"isReceipt": True, "success": True, "amount": "Rp250.000", "recipientName": "JEFRI AFRIANSYAH MAU",
                          "recipientAccount": "***********2568", "senderName": "Ningsih", "bank": "SeaBank",
                          "reference": "20261118435009860125085O7", "paidAt": "2026-11-18T15:02:33"})
r = bp._read_receipt(b"img", "image/jpeg")
assert r == {"success": True, "amount": 250000, "recipientName": "JEFRI AFRIANSYAH MAU", "recipientAccount": "***********2568",
             "senderName": "Ningsih", "bank": "SeaBank", "reference": "20261118435009860125085O7", "paidAt": "2026-11-18T15:02"}, r
gem["text"] = json.dumps({"isReceipt": True, "success": False, "amount": "250,000.00", "paidAt": "18/11/26"})
r = bp._read_receipt(b"img", "image/jpeg")
assert r["amount"] == 250000 and r["paidAt"] is None and r["reference"] == "" and r["success"] is False, r
gem["text"] = '{"isReceipt": false}'
assert bp._read_receipt(b"img", "image/jpeg") is None

img = Path(tempfile.mkdtemp()) / "a.jpg"; img.write_bytes(b"jpegdata")
class Ad:
    def __init__(self): self.out = []
    async def send(self, to, text): self.out.append((to, text))
os.environ["NOC_BOT_ADMIN_CHAT"] = "62899"
handled = []
async def fake_handle(adapter, chat, payload): handled.append(payload)
bp._handle = fake_handle
calls.clear()
_noc = bp._noc_request
def proof_noc(m, path, body=None):
    calls.append((m, path, body))
    if path == "/api/bot/payment-proof":
        return {"text": "✅ cocok", "adminNotice": "BUKTI TRANSFER terverifikasi", "done": True}
    return {}
bp._noc_request = proof_noc
gem["text"] = json.dumps({"isReceipt": True, "success": True, "amount": 250000, "reference": "R123456", "paidAt": "2026-11-18T15:02"})
ad1 = Ad()
asyncio.run(bp._handle_image(ad1, "62811@s.whatsapp.net", {"phone": "62811", "text": "", "name": "Ningsih"}, str(img), "image/jpeg"))
post = [b for m, p_, b in calls if p_ == "/api/bot/payment-proof"][0]
assert post["phone"] == "62811" and post["name"] == "Ningsih" and len(post["imageHash"]) == 64 and post["read"]["amount"] == 250000, post
assert ad1.out == [("62899@s.whatsapp.net", "🔔 BUKTI TRANSFER terverifikasi"), ("62811@s.whatsapp.net", "✅ cocok")], ad1.out
assert ("POST", "/api/bot/history", {"phone": "62811", "text": "✅ cocok"}) in calls, "balasan dicatat di riwayat"
gem["text"] = '{"isReceipt": false}'
asyncio.run(bp._handle_image(Ad(), "62811@s.whatsapp.net", {"phone": "62811", "text": "modem saya"}, str(img), "image/jpeg"))
assert handled == [{"phone": "62811", "text": "modem saya"}], "bukan struk -> alur biasa"
os.environ.pop("GOOGLE_API_KEY")
ad2 = Ad()
asyncio.run(bp._handle_image(ad2, "62811@s.whatsapp.net", {"phone": "62811", "text": ""}, str(img), "image/jpeg"))
assert "gagal dibaca otomatis" in ad2.out[0][1] and len(handled) == 2, "model gagal: petugas diberi tahu, pesan tetap diproses"
# Gemini sibuk (503) sesaat: dicoba ulang sekali, lalu tetap diproses sebagai bukti
os.environ["GOOGLE_API_KEY"] = "k-test"
busy = {"n": 0}
def busy_urlopen(req, timeout=0):
    busy["n"] += 1
    if busy["n"] == 1:
        raise _ur.HTTPError(req.full_url, 503, "high demand", {}, None)
    return fake_urlopen(req, timeout)
_ur.urlopen = busy_urlopen
gem["text"] = json.dumps({"isReceipt": True, "success": True, "amount": 250000, "reference": "R123456", "paidAt": "2026-11-18T15:02"})
_sleep = bp.asyncio.sleep
async def no_sleep(_s): return None
bp.asyncio.sleep = no_sleep
calls.clear()
ad3 = Ad()
asyncio.run(bp._handle_image(ad3, "62811@s.whatsapp.net", {"phone": "62811", "text": ""}, str(img), "image/jpeg"))
bp.asyncio.sleep = _sleep
assert busy["n"] == 2 and any(p_ == "/api/bot/payment-proof" for _, p_, _b in calls), (busy, calls)
assert not any("gagal dibaca" in t for _, t in ad3.out), "503 sekali tidak dilaporkan ke petugas"
bp._noc_request = _noc
print("bukti transfer ok")
