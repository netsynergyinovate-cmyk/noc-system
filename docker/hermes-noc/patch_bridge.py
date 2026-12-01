import shutil, sys

p = "/opt/data/scripts/whatsapp-bridge/bridge.js"
s = open(p, encoding="utf-8").read()
old = "const getWAVersion = createVersionResolver(fetchLatestBaileysVersion);"
assert old in s and "fetchLiveWAVersion" not in s
new = r'''// WhatsApp menolak revisi klien yang usang (kode 405). Daftar versi di repo Baileys sering tertinggal,
// jadi revisi yang berlaku dibaca langsung dari web.whatsapp.com; gagal baca = pakai cara bawaan.
async function fetchLiveWAVersion() {
  try {
    const res = await fetch('https://web.whatsapp.com/sw.js', { headers: { 'User-Agent': 'Mozilla/5.0' }, signal: AbortSignal.timeout(8000) });
    const rev = (await res.text()).match(/client_revision\\?"?:\s*(\d+)/);
    if (rev) return { version: [2, 3000, Number(rev[1])], isLatest: true };
  } catch {}
  return fetchLatestBaileysVersion();
}
const getWAVersion = createVersionResolver(fetchLiveWAVersion);'''
shutil.copy(p, p + ".bak-405")
open(p, "w", encoding="utf-8").write(s.replace(old, new, 1))
print("patched")
