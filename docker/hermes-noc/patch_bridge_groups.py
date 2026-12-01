"""Tambah GET /groups ke bridge WhatsApp Hermes: daftar grup & komunitas tempat bot berada (dibaca plugin NOC untuk /grup).
Hanya MEMBACA; tidak mengirim apa pun. Aman dijalankan ulang (dilewati bila sudah terpasang). Jalankan di dalam kontainer Hermes:
  /opt/hermes/.venv/bin/python3 patch_bridge_groups.py
Lalu restart gateway agar bridge dimuat ulang."""
import shutil

p = "/opt/data/scripts/whatsapp-bridge/bridge.js"
s = open(p, encoding="utf-8").read()
if "app.get('/groups'" in s:
    print("sudah terpasang")
    raise SystemExit(0)
anchor = "// Health check\napp.get('/health'"
assert anchor in s, "titik sisip tidak ditemukan (bridge.js berubah?)"
new = r'''// Daftar grup/komunitas bot (plugin NOC): id, nama, jumlah anggota, jenis, dan apakah bot boleh mengirim.
app.get('/groups', async (req, res) => {
  if (!sock || connectionState !== 'connected') {
    return res.status(503).json({ error: 'Not connected to WhatsApp' });
  }
  try {
    const all = await sock.groupFetchAllParticipating();
    const norm = (j) => String(j || '').replace(/:\d+@/, '@');
    const me = new Set([sock.user?.id, sock.user?.lid].filter(Boolean).map(norm));
    res.json(Object.values(all).map((g) => {
      const mine = (g.participants || []).find((p) => [p.id, p.lid, p.phoneNumber].filter(Boolean).some((j) => me.has(norm(j))));
      const admin = !!(mine && mine.admin);
      const parent = g.linkedParent && all[g.linkedParent];
      const announce = !!g.isCommunityAnnounce;
      const community = !!g.isCommunity;
      return {
        id: g.id,
        name: announce && parent ? `${parent.subject} (Pengumuman)` : g.subject,
        size: (g.participants || []).length,
        community,
        announce,
        admin,
        canSend: !community && (!g.announce || admin),
      };
    }));
  } catch (err) {
    res.status(500).json({ error: err.message });
  }
});

'''
shutil.copy(p, p + ".bak-groups")
open(p, "w", encoding="utf-8").write(s.replace(anchor, new + anchor, 1))
print("patched")
