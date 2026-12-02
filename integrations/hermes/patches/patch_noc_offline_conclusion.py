r"""Patch plugin noc: notifikasi "Pelanggan Mati" memberi KESIMPULAN dari data, bukan dugaan.

- "PON yang sama" hanya menghitung ONU yang putus BERSAMAAN (offlineSince selisih <= 10 mnt dari ONU pelanggan).
  ONU yang sudah berhari-hari mati/tidak terpakai bukan bukti gangguan jalur bersama.
- Kesimpulan menyebut cakupan yang dibuktikan data: jalur bersama (>= 2 ONU lain putus bersamaan) atau hanya
  pelanggan ini (ONU lain di PON normal). OLT HSGQ hanya melapor online/offline, jadi kabel vs listrik ditulis
  apa adanya: belum bisa dibedakan, dipastikan dari lampu modem.
- GenieACS "online" dari laporan SEBELUM pelanggan putus = data lama, tidak dipakai.
- Label "Dugaan penyebab" -> "Kesimpulan"; sebab 'onu' (backend baru) punya teks sendiri.
Butuh field offlineSince di /api/onus (NOC app). Idempoten. Jalankan:
  docker exec -i <hermes> /opt/hermes/.venv/bin/python - < patch_noc_offline_conclusion.py
"""
import shutil
import sys

D = (sys.argv[1].rstrip("/") + "/") if len(sys.argv) > 1 else "/opt/data/plugins/noc/"
P, T = D + "__init__.py", D + "selftest.py"
s, t = open(P, encoding="utf-8").read(), open(T, encoding="utf-8").read()
if "Patch NOC kesimpulan" in s:
    print("sudah terpasang")
    raise SystemExit


def sub(text, old, new):
    assert text.count(old) == 1, (text.count(old), old[:70])
    return text.replace(old, new)


s = sub(s, r'''    if cause == "power":
        return "\U0001f50c mati listrik / ONT dimatikan"
''', r'''    if cause == "power":
        return "\U0001f50c mati listrik / ONT dimatikan"
    if cause == "onu":
        return "\U0001f50c ONU putus dari OLT (OLT tidak melaporkan alasan: kabel atau listrik)"
''')

s = sub(s, r'''        inf = _f(d, "lastInformAt")
''', r'''        inf = _f(d, "lastInformAt")
        t0 = ref.get("t0")
        if not off and inf and t0 and inf < t0:  # "online" dari laporan sebelum putus = data lama, bukan bukti modem hidup
            return None, "\U0001f4e1 GenieACS: belum ada laporan sejak putus (terakhir %s WIB), *tidak dipakai*" % _hms(inf)[:5]
''')

s = sub(s, '''    lab = "Dugaan penyebab" if k.get("why") else "Penyebab"''', '''    lab = "Kesimpulan" if k.get("why") else "Penyebab"''')
s = sub(s, "Dugaan penyebab dibuat dari data, bukan hasil cek di lokasi.",
        "Kesimpulan dari data OLT, MikroTik, dan GenieACS saat itu; yang belum bisa dipastikan data ditulis apa adanya.")
s = sub(s, r'''"\U0001f3af *Dugaan penyebab:* "''', r'''"\U0001f3af *Kesimpulan:* "''')

s = sub(s, r'''    if olt:
        base = ("\U0001f526 ONU tidak mengirim sinyal ke OLT: kabel/fiber putus atau modem/ONU mati listrik" if rx is None else
                "\U0001f526 ONU offline di OLT (Rx terakhir %s dBm): kabel/fiber putus atau modem/ONU mati listrik" % rx)
        return base + (" · %d ONU lain di PON yang sama juga offline: kemungkinan gangguan jalur bersama" % same_pon if same_pon >= 2 else "")
''', r'''    if olt:  # Patch NOC kesimpulan: cakupan dibuktikan dari ONU yang putus BERSAMAAN, bukan ONU lama mati
        pon = (k.get("_pon") or (None, "?"))[1]
        if same_pon is not None and same_pon >= 2:
            return ("\U0001f4cd Gangguan jalur bersama: ONU ini dan %d ONU lain di PON %s putus bersamaan (selisih ≤ 10 mnt) "
                    "→ masalah di kabel feeder/ODP/splitter, bukan di rumah pelanggan" % (same_pon, pon))
        side = "→ masalah di sisi pelanggan: kabel drop, modem/ONU, atau listrik rumah"
        if same_pon is None:
            scope = "data ONU lain di PON %s belum terbaca, jadi cakupannya belum bisa dipastikan" % pon
        elif same_pon == 1:
            scope = "bersamaan dengan 1 ONU lain di PON %s (belum cukup untuk menyebut jalur bersama)" % pon
        elif k.get("_pon_ok"):
            scope = "hanya pelanggan ini (%d ONU lain di PON %s normal) %s" % (k["_pon_ok"], pon, side)
        else:
            scope = "hanya pelanggan ini %s" % side
        weak = " · Rx terakhir %s dBm sudah lemah sebelum putus: mengarah ke kabel/konektor" % rx if rx is not None and rx < -27 else ""
        return ("\U0001f4cd ONU putus dari OLT, %s. OLT tidak melaporkan alasannya; pastikan dari lampu modem: "
                "LOS merah = kabel putus, semua lampu mati = listrik%s" % (scope, weak))
''')

s = sub(s, '''def _pon_off(k):
    """ONU lain yang offline di PON yang sama dengan pelanggan ini."""
    p = k.get("_pon")
    if not p:
        return 0
    try:
        n = sum(1 for x in _onus() if [_f(x, "oltId"), _f(x, "ponIndex")] == list(p) and _f(x, "status") != "online")
    except NocError:
        return 0
    return max(0, n - (1 if (k.get("_st") or {}).get("olt") else 0))
''', '''def _pon_off(k):
    """ONU lain di PON yang sama yang putus BERSAMAAN dengan ONU pelanggan ini (offlineSince selisih <= 10 mnt).
    ONU yang sudah lama mati/tidak terpakai tidak dihitung. None = tidak terbaca. k["_pon_ok"] = ONU lain yang online."""
    p, cid = k.get("_pon"), (k.get("ref") or {}).get("cid")
    if not p:
        return None
    try:
        rows = [x for x in _onus() if [_f(x, "oltId"), _f(x, "ponIndex")] == list(p)]
    except NocError:
        return None
    if rows and "offlineSince" not in rows[0]:  # app lama tanpa offlineSince: waktu putus ONU lain tidak diketahui
        return None
    own = next((x for x in rows if _f(x, "customerId") == cid), None)
    t0 = _ts(_f(own, "offlineSince")) if own else None
    t0 = t0 or (k.get("ref") or {}).get("t0") or time.time()
    others = [x for x in rows if x is not own]
    k["_pon_ok"] = sum(1 for x in others if _f(x, "status") == "online")
    return sum(1 for x in others if _f(x, "status") != "online" and abs((_ts(_f(x, "offlineSince")) or 0) - t0) <= 600)
''')

t = sub(t, '''"Notifikasi Pelanggan Mati" in sent[0] and "Penyebab" in sent[0]''',
        '''"Notifikasi Pelanggan Mati" in sent[0] and ("Penyebab" in sent[0] or "Kesimpulan" in sent[0])''')
t = sub(t, '''"*Dugaan penyebab:*" in po''', '''"*Kesimpulan:*" in po''')
t = sub(t, '''check("pesan: catatan data langsung dan penyebab adalah dugaan", "Data diambil langsung pukul" in cm_ and "dugaan" in cm_.lower())''',
        '''check("pesan: catatan data langsung dan kesimpulan dari data", "Data diambil langsung pukul" in cm_ and "Kesimpulan dari data" in cm_)''')
t = sub(t, '''check("penyebab: ONU tanpa sinyal -> kabel/fiber atau mati listrik", "tidak mengirim sinyal" in m._cause_from(K(True, True, None)))''',
        '''check("penyebab: ONU putus, PON lain normal -> hanya pelanggan ini, kabel/listrik dipastikan dari lampu",
      all(x in m._cause_from(K(True, True, None)) for x in ("ONU putus dari OLT", "hanya pelanggan ini", "LOS merah")))
check("penyebab: data PON tidak terbaca -> cakupan belum dipastikan (bukan 'hanya pelanggan ini')",
      "belum bisa dipastikan" in m._cause_from(K(True, True, None), None) and "hanya pelanggan" not in m._cause_from(K(True, True, None), None))
_onus0 = m._onus
m._onus = lambda: [{"oltId": "o", "ponIndex": 1, "customerId": "c", "status": "offline", "offlineSince": "2026-12-02T07:57:40Z"},
                   {"oltId": "o", "ponIndex": 1, "customerId": None, "status": "offline", "offlineSince": "2026-11-28T23:43:38Z"},
                   {"oltId": "o", "ponIndex": 1, "customerId": None, "status": "offline", "offlineSince": "2026-11-28T23:43:38Z"},
                   {"oltId": "o", "ponIndex": 1, "customerId": "d", "status": "online"},
                   {"oltId": "o", "ponIndex": 1, "customerId": "e", "status": "offline", "offlineSince": "2026-12-02T07:58:10Z"}]
_kp = {"_pon": ("o", 1), "ref": {"cid": "c"}}
check("PON: ONU yang mati sejak berhari-hari tidak dihitung; yang putus bersamaan dihitung", m._pon_off(_kp) == 1 and _kp["_pon_ok"] == 1, str(_kp))
m._onus = _onus0''')

compile(s, P, "exec")
compile(t, T, "exec")
shutil.copy2(P, P + ".bak-kesimpulan")
shutil.copy2(T, T + ".bak-kesimpulan")
open(P, "w", encoding="utf-8").write(s)
open(T, "w", encoding="utf-8").write(t)
print("plugin noc dipatch: kesimpulan dari data")
