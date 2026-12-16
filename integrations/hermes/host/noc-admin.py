#!/usr/bin/env python3
"""Agen host NOC untuk menu Telegram (Hermes): HANYA aksi daftar putih, keluaran JSON.

Dipasang sebagai forced command SSH di ~/.ssh/authorized_keys user server (anggota grup docker):

  restrict,from="10.0.*.*",command="python3 /home/netsi/.local/bin/noc-admin.py" ssh-ed25519 AAAA... hermes-noc-admin

Hermes tidak punya docker.sock; plugin memanggil `ssh ... netsi@<gateway docker> <aksi>`. Perintah yang dikirim klien
ada di SSH_ORIGINAL_COMMAND dan tidak pernah dijalankan sebagai shell: hanya dicocokkan dengan ACTIONS di bawah.

  status                 host (load, RAM, disk) + container NOC
  logs <svc> [baris]     ekor log container (maks 200 baris), rahasia disensor
  restart <svc>          app | backend | genieacs (postgres sengaja tidak)
  deploy                 minta Coolify redeploy app NOC (token ~/.config/noc-autodeploy/token)
  prune                  hapus image docker yang menggantung (dangling) saja
"""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import urllib.request

UUID = os.environ.get("COOLIFY_APP_UUID", "fvw1dgrtejbrtjvgo16c53vj")
COOLIFY_API = os.environ.get("COOLIFY_API", "http://127.0.0.1:8000/api/v1")
TOKEN_FILE = os.path.expanduser("~/.config/noc-autodeploy/token")
# Nama layanan -> pola nama container utama persis (Coolify menambah akhiran
# waktu deploy -YYYYMMDDTHHMMSS). Jangkar akhir wajib: tanpa itu container
# backup lama (mis. ...-bak-gomarkers-...) dan genieacs-mongo ikut cocok dan
# bisa terpilih sebagai "app"/"genieacs", memicu alert palsu exited.
_DEPLOY_SUFFIX = r"(-\d{8}T\d{6})?$"
SERVICES = {
    "app": rf"^app-{UUID}{_DEPLOY_SUFFIX}",
    "backend": rf"^backend-{UUID}{_DEPLOY_SUFFIX}",
    "postgres": rf"^postgres-{UUID}{_DEPLOY_SUFFIX}",
    "genieacs": rf"^genieacs-{UUID}{_DEPLOY_SUFFIX}",
    "hermes": r"^hermes-agent-",
    "proxy": r"^coolify-proxy$",
    "tailscale": r"^tailscale$",
}
RESTARTABLE = ("app", "backend", "genieacs")
LOG_MAX = 200
SECRET_PATTERNS = [
    (re.compile(r"(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}"), r"\1***"),
    (re.compile(r"(?i)((?:pass(?:word)?|secret|token|api[_-]?key|authorization)[\"']?\s*[:=]\s*[\"']?)[^\s\"',}]+"), r"\1***"),
    (re.compile(r"\bnoc_[A-Za-z0-9_-]{8,}"), "noc_***"),
    (re.compile(r"\bsk-[A-Za-z0-9_-]{8,}"), "sk-***"),
    (re.compile(r"\b\d{6,12}:[A-Za-z0-9_-]{30,}"), "***:***"),  # token bot Telegram
    (re.compile(r"postgres(?:ql)?://[^\s:@/]+:[^\s@/]+@"), "postgres://***:***@"),
]


def redact(text: str) -> str:
    for pat, rep in SECRET_PATTERNS:
        text = pat.sub(rep, text)
    return text


def parse(command: str) -> tuple[str, list[str]]:
    """Validasi perintah klien. ValueError = ditolak."""
    parts = command.split()
    if not parts:
        raise ValueError("perintah kosong")
    action, args = parts[0], parts[1:]
    if action in ("status", "deploy", "prune") and not args:
        return action, []
    if action == "logs" and 1 <= len(args) <= 2 and args[0] in SERVICES and (len(args) == 1 or args[1].isdigit()):
        return action, [args[0], str(min(int(args[1]) if len(args) == 2 else 60, LOG_MAX))]
    if action == "restart" and len(args) == 1 and args[0] in RESTARTABLE:
        return action, args
    raise ValueError(f"aksi tidak diizinkan: {command[:60]}")


def _run(argv: list[str], timeout: int = 60) -> str:
    out = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, check=False)
    return (out.stdout + out.stderr).strip()


def _container(svc: str) -> str:
    names = _run(["docker", "ps", "-a", "--format", "{{.Names}}"]).splitlines()
    found = sorted(n for n in names if re.search(SERVICES[svc], n))
    if not found:
        raise ValueError(f"container {svc} tidak ditemukan")
    return found[-1]  # akhiran waktu deploy terbaru


def status() -> dict:
    load = os.getloadavg()
    mem = dict(re.findall(r"^(\w+):\s+(\d+)", open("/proc/meminfo").read(), re.M))
    disk = shutil.disk_usage("/")
    rows = [json.loads(line) for line in _run(["docker", "ps", "-a", "--format", "{{json .}}"]).splitlines() if line.strip()]
    containers = []
    for svc, pat in SERVICES.items():
        match = sorted((r for r in rows if re.search(pat, r.get("Names", ""))), key=lambda r: r["Names"])
        if match:
            r = match[-1]
            containers.append({"svc": svc, "state": r.get("State", ""), "status": r.get("Status", "")})
        else:
            containers.append({"svc": svc, "state": "missing", "status": "tidak ada"})
    return {
        "uptime_s": int(float(open("/proc/uptime").read().split()[0])),
        "load": [round(x, 2) for x in load],
        "cpus": os.cpu_count(),
        "mem_total_mb": int(mem.get("MemTotal", 0)) // 1024,
        "mem_avail_mb": int(mem.get("MemAvailable", 0)) // 1024,
        "disk_pct": round(disk.used * 100 / disk.total, 1),
        "disk_free_gb": round(disk.free / 1e9, 1),
        "containers": containers,
    }


def deploy() -> dict:
    token = open(TOKEN_FILE).read().strip()
    req = urllib.request.Request(f"{COOLIFY_API}/deploy?uuid={UUID}", method="POST",
                                 headers={"Authorization": f"Bearer {token}"})
    with urllib.request.urlopen(req, timeout=30) as res:
        body = json.loads(res.read().decode("utf-8") or "{}")
    return {"queued": True, "message": redact(json.dumps(body)[:300])}


def main() -> int:
    try:
        action, args = parse(os.environ.get("SSH_ORIGINAL_COMMAND") or " ".join(sys.argv[1:]))
        if action == "status":
            data = status()
        elif action == "logs":
            data = {"svc": args[0], "log": redact(_run(["docker", "logs", "--tail", args[1], _container(args[0])]))[-12000:]}
        elif action == "restart":
            name = _container(args[0])
            _run(["docker", "restart", "-t", "20", name], timeout=120)
            data = {"svc": args[0], "restarted": name}
        elif action == "deploy":
            data = deploy()
        else:
            data = {"output": _run(["docker", "image", "prune", "-f"], timeout=300)[-500:]}
        print(json.dumps({"ok": True, **data}))
    except Exception as exc:  # noqa: BLE001 - klien harus selalu dapat JSON, termasuk alasan gagal
        print(json.dumps({"ok": False, "error": redact(str(exc))[:300]}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
