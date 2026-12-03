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
        return {"data": {"customers": [{"code": "1706002", "name": "Budi", "online": False, "billing": "isolir",
                                        "botPhones": 0, "unpaid": {"n": 1, "total": 150000}}],
                         "receipts": [{"code": "K1", "custName": "Budi", "amount": 250000, "paidAt": "2026-12-02T03:00:00Z"}]}}
    if path.startswith("/api/bot/receipts"):
        return {"data": []}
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
bp._tg_send_kb = lambda chat, text, rows: sent.append((chat, text, rows))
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
assert "Menu teknisi" in t and flat(rows) == [ad.L_SRV, ad.L_DIAG, ad.L_FIND]
t, _ = step("300", ad.L_SRV)
assert "⛔" in t, "kasir tidak boleh server"
t, _ = step("300", bp.PFX_OP_DEL + "628")
assert "Menu kasir" in t, "kasir tidak boleh operator: kembali ke menunya"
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
print("admin ok")
