"""Patch bridge WhatsApp Hermes: balasan petugas yang diketik langsung dari HP nomor bot diteruskan ke Hermes
(fromOwner) untuk SEMUA chat pelanggan, supaya bot pelanggan diam 5 menit sejak balasan petugas terakhir.

Bawaan bridge hanya meneruskan balasan pemilik ke chat yang ada di WHATSAPP_ALLOWED_USERS (= nomor operator),
padahal pelanggan masuk lewat WHATSAPP_DM_POLICY=pairing dan tidak ada di daftar itu. Patch ini melewati
cek daftar itu hanya bila DM_POLICY=pairing. Butuh juga WHATSAPP_FORWARD_OWNER_MESSAGES=true di /opt/data/.env.
Jalankan ulang setelah bridge/Hermes diperbarui (idempoten):
  docker exec -i <hermes> /opt/hermes/.venv/bin/python - < patch_whatsapp_owner_forward.py
"""
import shutil

p = "/opt/data/scripts/whatsapp-bridge/bridge.js"
s = open(p, encoding="utf-8").read()
if "Patch NOC owner" in s:
    print("sudah terpasang")
    raise SystemExit
old = "allowlistMatches: (id) => matchesAllowedUser(id, ALLOWED_USERS, SESSION_DIR),"
new = ("// Patch NOC owner: pelanggan masuk lewat DM_POLICY=pairing, jadi balasan petugas ke chat mana pun diteruskan.\n"
       "            allowlistMatches: (id) => process.env.WHATSAPP_DM_POLICY === 'pairing' || "
       "matchesAllowedUser(id, ALLOWED_USERS, SESSION_DIR),")
assert s.count(old) == 1, s.count(old)
shutil.copy2(p, p + ".bak-noc-owner")
open(p, "w", encoding="utf-8").write(s.replace(old, new))
print("bridge dipatch: balasan petugas dari HP diteruskan (fromOwner)")
