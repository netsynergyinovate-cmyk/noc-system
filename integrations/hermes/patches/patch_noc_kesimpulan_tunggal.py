r"""Patch plugin noc: notifikasi pelanggan putus memberi SATU kesimpulan (tanpa "atau") dan judul per jenis.

Jenis (judul "Notifikasi Pelanggan Offline / Loss / Gangguan"):
- Loss (kabel putus): OLT membaca LOS, atau redaman terakhir sebelum putus sudah lemah (< -27 dBm).
- Offline (modem dicabut): ONU mati di OLT dengan redaman terakhir normal (kabel sehat).
- Gangguan: ONU masih tersambung ke OLT tetapi PPPoE putus (akun isolir, modem hang, PPPoE gagal login),
  jalur bersama satu PON putus bersamaan, atau data belum lengkap.
Redaman terakhir: OLT HSGQ mengosongkan Rx saat ONU offline, jadi notifier mencatat Rx tiap ONU yang online
setiap pemeriksaan (noc_notify.json, kunci "rx") dan memakai catatan <= 6 jam sebelum putus.
Butuh patch_noc_offline_5min.py lebih dulu. Idempoten. Jalankan:
  docker exec -i <hermes> /opt/hermes/.venv/bin/python - < patch_noc_kesimpulan_tunggal.py
"""
import shutil
import sys

D = (sys.argv[1].rstrip("/") + "/") if len(sys.argv) > 1 else "/opt/data/plugins/noc/"
P, T = D + "__init__.py", D + "selftest.py"
s, t = open(P, encoding="utf-8").read(), open(T, encoding="utf-8").read()
if "def _rx_before" in s:
    print("sudah terpasang")
    raise SystemExit
assert "_OFF_MIN_S" in s, "pasang patch_noc_offline_5min.py dulu"


def sub(text, old, new):
    assert text.count(old) == 1, (text.count(old), old[:70])
    return text.replace(old, new)


def between(text, start, end, new):
    """Ganti seluruh blok dari `start` sampai sebelum `end` (keduanya harus unik)."""
    assert text.count(start) == 1 and text.count(end) == 1, (start[:50], end[:50])
    i = text.index(start)
    j = text.index(end, i)
    return text[:i] + new + text[j:]


# --- kesimpulan tunggal + jenis ---
s = between(s, "def _cause_from(k, same_pon=0):", "def _pon_off(k):", '''_CAT = {"offline": ("\\U0001f50c", "Pelanggan Offline"), "loss": ("\\u2702\\ufe0f", "Pelanggan Loss"),
        "gangguan": ("\\u26a0\\ufe0f", "Pelanggan Gangguan")}
_RX_WEAK = -27  # dBm: redaman terakhir di bawah ini = kabel sudah rusak sebelum putus


def _rx_before(k):
    """Redaman terakhir saat ONU masih online sebelum putus (dicatat notifier tiap pemeriksaan), atau None."""
    ref = k.get("ref") or {}
    v = (_nload().get("rx") or {}).get(ref.get("cid") or "")
    t0 = ref.get("t0")
    return v[0] if v and (not t0 or v[1] >= t0 - 6 * 3600) else None


def _cause_from(k, same_pon=0):
    """SATU kesimpulan dari verifikasi MikroTik, OLT, GenieACS + redaman terakhir. Aturan tetap, bukan model.
    k["cat"] = loss | offline | gangguan. None = data belum lengkap untuk menyimpulkan."""
    st = k.get("_st") or {}
    mt, olt, cpe = st.get("mt"), st.get("olt"), st.get("cpe")
    k["cat"] = "gangguan"
    if mt is False:
        return "\\U0001f7e2 Sesi PPPoE sudah aktif lagi di MikroTik (pelanggan sudah online)"
    if mt is None or olt is None:
        return None
    if olt:
        pon = (k.get("_pon") or (None, "?"))[1]
        if k.get("_los"):
            k["cat"] = "loss"
            return "\\u2702\\ufe0f Kabel putus: OLT membaca LOS (tidak ada cahaya) dari ONU di PON %s" % pon
        if same_pon is not None and same_pon >= 2:
            return ("\\U0001f4cd Jalur bersama PON %s putus: ONU ini dan %d ONU lain putus bersamaan (selisih \\u2264 10 mnt), "
                    "masalah di kabel feeder ke ODP" % (pon, same_pon))
        rx = _rx_before(k)
        if rx is not None and rx < _RX_WEAK:
            k["cat"] = "loss"
            return "\\u2702\\ufe0f Kabel putus: redaman terakhir sebelum putus *%s dBm* sudah lemah (batas %d dBm)" % (rx, _RX_WEAK)
        k["cat"] = "offline"
        if rx is not None:
            return "\\U0001f50c Modem dicabut: redaman terakhir sebelum putus *%s dBm* normal, kabel sehat" % rx
        return "\\U0001f50c Modem dicabut: ONU mati di OLT, redaman sebelum putus belum tercatat"
    if k.get("_isolir"):
        return "\\u26d4 Akun isolir: internet diputus billing, modem gagal login PPPoE"
    if cpe:
        return "\\U0001f4e1 Modem hang: ONU tersambung ke OLT tetapi modem tidak lapor ke GenieACS dan tidak login PPPoE"
    return "\\U0001f510 PPPoE gagal login: ONU tersambung ke OLT tetapi modem tidak membentuk sesi PPPoE"


''')

# --- bukti tambahan dari verifikasi: LOS dari OLT, status isolir ---
s = sub(s, '''    c = next((x for x in _dataset("customers") if _f(x, "id") == cid), None)
''', '''    c = next((x for x in _dataset("customers") if _f(x, "id") == cid), None)
    k["_isolir"] = bool(c and (_f(c, "billingStatus", "billing_status") == "isolir" or _f(c, "isolirRouter", "isolir_router")))
''')
s = sub(s, '''        off = _f(o, "status") != "online"
''', '''        off = _f(o, "status") != "online"
        k["_los"] = _f(o, "status") == "los"
''')

# --- catat redaman tiap ONU online (OLT mengosongkan Rx begitu ONU offline) ---
s = sub(s, '''        conds = _collect()
        st["noc_fail"] = 0
''', '''        conds = _collect()
        st["noc_fail"] = 0
        try:
            rxs = st.setdefault("rx", {})
            for o in _onus():
                if _f(o, "status") == "online" and _f(o, "customerId") and _f(o, "rxPower") is not None:
                    rxs[_f(o, "customerId")] = [_f(o, "rxPower"), now]
        except (NocError, OSError):
            _nlog.warning("catatan redaman ONU dilewati (data OLT tidak terbaca)")
''')

# --- penyebab dari data alert (dipakai bila verifikasi belum lengkap): tanpa "atau" ---
s = sub(s, '''        return "\\U0001f526 LOS: sinyal optik hilang (kemungkinan kabel/fiber putus)"''',
        '''        return "\\u2702\\ufe0f Kabel putus: OLT membaca LOS"''')
s = sub(s, '''        return "\\U0001f50c mati listrik / ONT dimatikan"''', '''        return "\\U0001f50c Modem dicabut"''')
s = sub(s, '''        return "\\U0001f50c ONU putus dari OLT (OLT tidak melaporkan alasan: kabel atau listrik)"''',
        '''        return "\\U0001f50c ONU putus dari OLT"''')

# --- judul per jenis, ringkasan massal per jenis ---
s = sub(s, '''    title = ("Notifikasi Pelanggan Mati dan Pulih" if offs and back else "Notifikasi Pelanggan Mati" if offs''',
        '''    cats = " \\u00b7 ".join(_CAT[c][1] for c in _CAT if any((k.get("cat") or "gangguan") == c for k in offs))
    title = ("Notifikasi %s dan Pulih" % cats if offs and back else "Notifikasi " + cats if offs''')
s = sub(s, '''        los = sum(1 for k in offs if "LOS" in k["line"])
        pwr = sum(1 for k in offs if "mati listrik" in k["line"])
        out += ["", "\\u26a0\\ufe0f *%d pelanggan offline bersamaan*" % len(offs),
                "Kemungkinan gangguan bersama (OLT/PON/uplink/listrik)"]
        if los:
            out.append("\\U0001f526 %d di antaranya LOS (sinyal optik hilang)" % los)
        if pwr:
            out.append("\\U0001f50c %d di antaranya mati listrik / ONT dimatikan" % pwr)
''', '''        out += ["", "\\u26a0\\ufe0f *%d pelanggan putus bersamaan*" % len(offs)]
        out += ["%s %d %s" % (_CAT[c][0], n, _CAT[c][1]) for c in _CAT for n in [sum(1 for k in offs if (k.get("cat") or "gangguan") == c)] if n]
''')
s = sub(s, '''    out = [title] + (["\\u23f1\\ufe0f " + dur] if dur else []) + [why]''',
        '''    ico, lab = _CAT[k.get("cat") or "gangguan"]
    title = "%s %s \\u00b7 %s" % (ico, title.split(" ", 1)[-1].rsplit(" offline", 1)[0], lab)
    out = [title] + (["\\u23f1\\ufe0f " + dur] if dur else []) + [why]''')

# --- selftest ---
t = sub(t, '''"6 pelanggan offline bersamaan" in sent[3]''', '''"6 pelanggan putus bersamaan" in sent[3]''')
t = sub(t, '''check("notifikasi: judul Notifikasi Pelanggan Mati + penyebab", "Notifikasi Pelanggan Mati" in sent[0]''',
        '''check("notifikasi: judul Notifikasi Pelanggan <jenis> + penyebab", "Notifikasi Pelanggan " in sent[0]''')
t = sub(t, '''check("judul: mati dan pulih bersamaan", "Notifikasi Pelanggan Mati dan Pulih" in''',
        '''check("judul: mati dan pulih bersamaan", "Notifikasi Pelanggan Gangguan dan Pulih" in''')
t = sub(t, '''and "Notifikasi Pelanggan Mati" in tgc[-1][1]["text"]''', '''and "Notifikasi Pelanggan " in tgc[-1][1]["text"]''')
t = between(t, '''check("penyebab: ONU putus, PON lain normal''', "_onus0 = m._onus", '''_nl0 = m._nload
m._nload = lambda: {"rx": {"c1": [-28.4, time.time()], "c2": [-20.3, time.time()], "c3": [-20.3, time.time() - 9 * 3600]}}
KR = lambda cid, **x: dict(K(True, True, None), ref={"cid": cid, "t0": time.time()}, **x)
_k = KR("c1")
check("kesimpulan: redaman terakhir lemah -> Loss kabel putus", "Kabel putus" in m._cause_from(_k) and _k["cat"] == "loss")
_k = KR("c9", _los=True)
check("kesimpulan: OLT LOS -> Loss kabel putus", "LOS" in m._cause_from(_k) and _k["cat"] == "loss")
_k = KR("c2")
check("kesimpulan: redaman terakhir normal -> Offline modem dicabut", "Modem dicabut" in m._cause_from(_k) and "-20.3" in m._cause_from(_k) and _k["cat"] == "offline")
_k = KR("c3")
check("kesimpulan: catatan redaman > 6 jam sebelum putus tidak dipakai", "belum tercatat" in m._cause_from(_k) and _k["cat"] == "offline")
_k = KR("c2")
check("kesimpulan: >= 2 ONU lain di PON putus bersamaan -> Gangguan jalur bersama", "Jalur bersama" in m._cause_from(_k, 2) and _k["cat"] == "gangguan")
_k = dict(K(True, False, None), _isolir=True)
check("kesimpulan: ONU online, akun isolir -> Gangguan isolir", "Akun isolir" in m._cause_from(_k) and _k["cat"] == "gangguan")
_all = [m._cause_from(KR(c_, **x_), n_) for c_, x_, n_ in (("c1", {}, 0), ("c9", {"_los": True}, 0), ("c2", {}, 0), ("c3", {}, 0), ("c2", {}, 3))]
_all += [m._cause_from(K(True, False, x_)) for x_ in (None, True, False)]
check("kesimpulan: selalu satu penyebab, tanpa kata 'atau'", all(x and " atau " not in x for x in _all), str([x for x in _all if not x or " atau " in x]))
m._nload = _nl0
''')
t = between(t, '''check("penyebab: ONU offline di PON ramai -> gangguan jalur bersama"''', '''check("penyebab: sesi PPPoE aktif''',
            '''check("penyebab: ONU hidup, modem tak terdaftar -> PPPoE gagal login", "PPPoE gagal login" in m._cause_from(K(True, False, None, -18.4)))
check("penyebab: ONU hidup, modem offline -> modem hang", "Modem hang" in m._cause_from(K(True, False, True)))
''')
t = sub(t, '''"*Kesimpulan:*" in po and "tidak terdaftar di GenieACS" in po''', '''"*Kesimpulan:*" in po and "PPPoE gagal login" in po''')
t = sub(t, '''check("pesan: catatan data langsung dan kesimpulan dari data"''',
        '''_cm2 = m._compose([dict(kind="off", line="\\U0001f534 *L* offline \\u00b7 6 mnt", name="L", cat="loss", why="\\u2702\\ufe0f Kabel putus: x"),
                    dict(kind="off", line="\\U0001f534 *O* offline \\u00b7 6 mnt", name="O", cat="offline", why="\\U0001f50c Modem dicabut: x")], [])
check("judul & blok per jenis: Pelanggan Offline \\u00b7 Pelanggan Loss", _cm2.split("\\n")[0].endswith("*Notifikasi Pelanggan Offline \\u00b7 Pelanggan Loss*")
      and "*L* \\u00b7 Pelanggan Loss" in _cm2 and "*O* \\u00b7 Pelanggan Offline" in _cm2, _cm2[:200])
_cm3 = m._compose([dict(kind="off", line="x", name="P%d" % i, cat=("loss", "offline", "gangguan")[i % 3]) for i in range(6)], [])
check("ringkasan massal dihitung per jenis", all(x in _cm3 for x in ("6 pelanggan putus bersamaan", "2 Pelanggan Loss", "2 Pelanggan Offline", "2 Pelanggan Gangguan")), _cm3[:200])
check("pesan: catatan data langsung dan kesimpulan dari data"''')

compile(s, P, "exec")
compile(t, T, "exec")
shutil.copy2(P, P + ".bak-tunggal")
shutil.copy2(T, T + ".bak-tunggal")
open(P, "w", encoding="utf-8").write(s)
open(T, "w", encoding="utf-8").write(t)
print("plugin noc dipatch: kesimpulan tunggal + judul Offline/Loss/Gangguan")
