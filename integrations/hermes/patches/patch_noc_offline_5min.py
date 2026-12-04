r"""Patch plugin noc: notifikasi pelanggan offline hanya bila putus >= 5 menit; durasi naik ke jam mulai 60 menit.

- Putus-sambung singkat (pulih < 5 menit) tidak diumumkan dan tidak diverifikasi ke router/OLT/GenieACS
  (data produksi 2026-12-04: 46 pesan/jam, separuh alert offline pulih < 5 menit). Umur dihitung dari startedAt alert
  = saat pelanggan benar-benar putus; sambung lagi = alert baru, jadi hitungannya mulai dari nol.
- Kabar pulih tetap hanya untuk yang sudah diumumkan, jadi kedipan singkat juga tidak menghasilkan pesan pulih.
- _dur: "45 dtk", "59 mnt", "1 jam 15 mnt", "1 jam", "1 hari 3 jam" (dulu "75 mnt" sampai 90 menit).
Idempoten. Jalankan:
  docker exec -i <hermes> /opt/hermes/.venv/bin/python - < patch_noc_offline_5min.py
"""
import shutil
import sys

D = (sys.argv[1].rstrip("/") + "/") if len(sys.argv) > 1 else "/opt/data/plugins/noc/"
P, T = D + "__init__.py", D + "selftest.py"
s, t = open(P, encoding="utf-8").read(), open(T, encoding="utf-8").read()
if "_OFF_MIN_S" in s:
    print("sudah terpasang")
    raise SystemExit


def sub(text, old, new):
    assert text.count(old) == 1, (text.count(old), old[:70])
    return text.replace(old, new)


s = sub(s, '''def _dur(s):
    s = int(s or 0)
    if s >= 172800:
        return "%d hari %d jam" % (s // 86400, s % 86400 // 3600)
    return "%d dtk" % s if s < 90 else "%d mnt" % (s // 60) if s < 5400 else "%d jam %d mnt" % (s // 3600, s % 3600 // 60)
''', '''def _dur(s):
    s = int(s or 0)
    if s >= 86400:
        return "%d hari" % (s // 86400) + (" %d jam" % (s % 86400 // 3600) if s % 86400 >= 3600 else "")
    if s >= 3600:  # mulai 60 menit pakai jam, bukan "75 mnt"
        return "%d jam" % (s // 3600) + (" %d mnt" % (s % 3600 // 60) if s % 3600 >= 60 else "")
    return "%d dtk" % s if s < 60 else "%d mnt" % (s // 60)
''')
s = sub(s, "# offline baru diumumkan setelah bertahan >= 2 menit dan terlihat >= 2 pemeriksaan;",
        "# offline baru diumumkan setelah putus >= 5 menit (_OFF_MIN_S, putus-sambung singkat diabaikan) dan terkonfirmasi;")
s = sub(s, "_OLT_FRESH_S = 180  # data OLT lebih tua dari ini tidak dipakai sebagai bukti\n",
        "_OLT_FRESH_S = 180  # data OLT lebih tua dari ini tidak dipakai sebagai bukti\n"
        "_OFF_MIN_S = 300  # pelanggan offline baru diumumkan (dan diverifikasi) setelah putus selama ini\n")
s = sub(s, '''        if k.get("notified") or k["kind"] != "off" or budget <= 0:
            continue''', '''        if k.get("notified") or k["kind"] != "off" or budget <= 0 or (k.get("age") or 0) < _OFF_MIN_S:
            continue''')
s = sub(s, '''((k["kind"] == "off" and k.get("confirmed")) or''',
        '''((k["kind"] == "off" and k.get("confirmed") and (k.get("age") or 0) >= _OFF_MIN_S) or''')
s = sub(s, "offline diumumkan segera setelah *dikonfirmasi langsung*",
        "offline diumumkan bila putus *≥ 5 menit* dan *dikonfirmasi langsung*")

t = sub(t, '''    return "off:%s" % i, ("off", "\\U0001f534 *%s* offline · 30 dtk" % name, 30, name, {"cid": cid or "c%s" % i, "rid": "r1"})''',
        '''    return "off:%s" % i, ("off", "\\U0001f534 *%s* offline · 5 mnt" % name, age, name, {"cid": cid or "c%s" % i, "rid": "r1"})''')
t = sub(t, "def off(i, name, cid=None):", "def off(i, name, cid=None, age=300):")
t = sub(t, '''check("durasi hari", m._dur(13 * 86400 + 6 * 3600) == "13 hari 6 jam" and m._dur(3 * 3600) == "3 jam 0 mnt")''',
        '''check("durasi hari", m._dur(13 * 86400 + 6 * 3600) == "13 hari 6 jam" and m._dur(3 * 3600) == "3 jam")
check("durasi: menit < 60, lalu jam", [m._dur(x) for x in (45, 59 * 60 + 59, 3600, 75 * 60, 26 * 3600)] ==
      ["45 dtk", "59 mnt", "1 jam", "1 jam 15 mnt", "1 hari 2 jam"])
_nv = []
_v0, m._verify = m._verify, lambda key, k: (_nv.append(key) or True, ["x"])
n0 = len(sent)
_mass = [off(1, "A")] + [off(10 + i, "P%d" % i) for i in range(6)]  # kondisi sebelumnya tetap, supaya tidak ada kabar pulih
put(_mass + [off(40, "Kedip", age=299)], confirmed=["off:1", "off:40"])
m._notify_cycle()
check("notifikasi: putus < 5 menit tidak diumumkan dan tidak diverifikasi", len(sent) == n0 and "off:40" not in _nv, str(_nv))
put(_mass + [off(40, "Kedip", age=300)], confirmed=["off:1", "off:40"])
m._notify_cycle()
check("notifikasi: putus >= 5 menit diumumkan", len(sent) == n0 + 1 and "*Kedip*" in sent[-1], str(len(sent) - n0))
m._verify = _v0''')

compile(s, P, "exec")
compile(t, T, "exec")
shutil.copy2(P, P + ".bak-5menit")
shutil.copy2(T, T + ".bak-5menit")
open(P, "w", encoding="utf-8").write(s)
open(T, "w", encoding="utf-8").write(t)
print("plugin noc dipatch: offline >= 5 menit, durasi jam")
