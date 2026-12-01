"""Patch adapter WhatsApp Hermes: tunggu server HTTP bridge sampai 60 dtk (bawaan 15 dtk).
Server 2 vCPU yang sibuk butuh >15 dtk menyalakan bridge Node; dengan 15 dtk bridge dibunuh lalu baru dicoba
lagi 60-120 dtk kemudian (pulih 3-5 menit). Hilang bila image Hermes diganti: jalankan ulang (root):
  docker exec -i -u 0 <hermes> /opt/hermes/.venv/bin/python - < patch_whatsapp_bridge_wait.py
"""
import shutil

p = "/opt/hermes/plugins/platforms/whatsapp/adapter.py"
s = open(p, encoding="utf-8").read()
if "range(60):" in s and "Patch NOC" in s:
    print("sudah terpasang")
    raise SystemExit
old = ("            for attempt in range(15):\n"
       "                await asyncio.sleep(1)\n"
       "                if self._bridge_process.poll() is not None:\n"
       "                    print(f\"[{self.name}] Bridge process died (exit code")
new = ("            # Patch NOC: server 2 vCPU yang sibuk butuh >15 dtk untuk menyalakan bridge Node; 15 dtk membuat\n"
       "            # bridge dibunuh lalu baru dicoba lagi 60-120 dtk kemudian. Tunggu sampai 60 dtk.\n"
       "            for attempt in range(60):\n"
       "                await asyncio.sleep(1)\n"
       "                if self._bridge_process.poll() is not None:\n"
       "                    print(f\"[{self.name}] Bridge process died (exit code")
assert s.count(old) == 1, s.count(old)
s = s.replace(old, new).replace("Bridge HTTP server did not start in 15s", "Bridge HTTP server did not start in 60s")
compile(s, p, "exec")
shutil.copy2(p, p + ".bak-noc-15s")
open(p, "w", encoding="utf-8").write(s)
print("adapter dipatch: tunggu bridge 60 dtk")
