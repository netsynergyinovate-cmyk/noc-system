"""Patch plugin noc: menu Telegram memakai keyboard di area ketik (reply keyboard), bukan tombol inline.
Argumen: path berkas, lalu 'write' untuk menulis (tanpa itu = uji kering)."""
import shutil
import sys

p = sys.argv[1]
write = len(sys.argv) > 2 and sys.argv[2] == "write"
s = open(p, encoding="utf-8").read()

reps = [
# 1. _kb -> reply keyboard + peta label; _ikb = tombol inline lama (dipakai notifikasi gangguan).
(r'''def _kb(*rows):
    return {"inline_keyboard": [[{"text": t, "callback_data": "noc:" + d} for t, d in r] for r in rows]}
''',
r'''def _ikb(*rows):
    """Tombol inline di dalam pesan (notifikasi gangguan: tombol per pelanggan, labelnya bisa sama)."""
    return {"inline_keyboard": [[{"text": t, "callback_data": "noc:" + d} for t, d in r] for r in rows]}


_KB_MAP = {}  # label tombol keyboard -> aksi; tombol di area ketik mengirim labelnya sebagai pesan biasa


def _kb(*rows):
    """Tombol menu di area keyboard Telegram: muncul saat dibutuhkan, tertutup sesudah dipakai."""
    if len(_KB_MAP) > 500:
        _KB_MAP.clear()
    for r in rows:
        for t, d in r:
            _KB_MAP[t] = d
    return {"keyboard": [[{"text": t} for t, _ in r] for r in rows], "resize_keyboard": True,
            "one_time_keyboard": True, "is_persistent": False, "input_field_placeholder": "Pilih menu atau ketik…"}
'''),
# 2. Notifikasi gangguan tetap inline.
('    return any(_tg_send(u, text, _kb(*rows)) for u in users)\n',
 '    return any(_tg_send(u, text, _ikb(*rows)) for u in users)\n'),
# 3. Reply keyboard tidak bisa dipasang saat mengedit pesan (panel langsung): edit teksnya saja.
('            if kb and last:\n                body["reply_markup"] = kb\n',
 '            if kb and last and not (mid and i == 0 and "keyboard" in kb):\n                body["reply_markup"] = kb\n'),
# 4. Menu utama: tombol Pengaturan (ditangani plugin bot-pelanggan).
(r'''        [("\U0001f465 Kelola grup", "grup"), ("\U0001f916 Tanya Hermes", "hermes")])
''',
r'''        [("\U0001f465 Kelola grup", "grup"), ("\U0001f916 Tanya Hermes", "hermes")],
        [("⚙️ Pengaturan", "ext:set")])
'''),
# 5. Panel langsung: kirim pertama dari tombol keyboard -> simpan id pesannya agar sesudahnya diedit.
(r'''    _tg_send(chat, "%s\n\n\U0001f550 %s WIB''', r'''    return _tg_send(chat, "%s\n\n\U0001f550 %s WIB'''),
('''        _tg_live[chat] = {"mid": mid, "until": time.time() + 900, "t": time.time()}
        _tg_live_render(chat, mid)
''',
'''        _tg_live[chat] = {"mid": mid, "until": time.time() + 900, "t": time.time()}
        r = _tg_live_render(chat, mid)
        if mid is None and r:  # dari tombol keyboard: pesan baru sekali, sesudahnya pesan itu yang diubah
            _tg_live[chat]["mid"] = (r.get("result") or {}).get("message_id")
'''),
# 6. Tombol keyboard ditekan = pesan berisi label: jalankan aksi yang sama dengan tombol inline (di thread).
('''    if t.lower() in ("/menu", "menu", "/start"):
        st.pop("await", None)
        _tg_send(chat, *_tg_menu())
        return skip
''',
'''    if t.lower() in ("/menu", "menu", "/start"):
        st.pop("await", None)
        _tg_send(chat, *_tg_menu())
        return skip
    d = _KB_MAP.get(t)
    if d is not None:
        if d.startswith("ext:"):  # tombol milik plugin bot-pelanggan (Pengaturan)
            st.pop("await", None)
            return None
        act, _, arg = d.partition(":")
        threading.Thread(target=_tg_press, args=(chat, st, act, arg), daemon=True).start()
        return skip
'''),
# 7. Penjalan tombol keyboard (pola sama dengan _tg_callback) + isi peta label menu utama sejak awal.
('''async def _tg_on_cb(update, context):''',
'''_TG_PRESS_LOCK = threading.Lock()


def _tg_press(chat, st, act, arg):
    """Tombol keyboard ditekan (jalan di thread; berurutan agar tekan beruntun tidak saling mendahului)."""
    with _TG_PRESS_LOCK:
        try:
            _tg_do(chat, None, st, act, arg)
        except NocError as e:
            _tg_send(chat, _TPL[e.kind] % {"code": e.code}, _kb(_HOME))
        except Exception as e:
            _nlog.warning("tombol keyboard Telegram gagal: %s", e, exc_info=True)
            _tg_send(chat, "\\u26a0\\ufe0f Gagal: %s" % e, _kb(_HOME))


_tg_menu()  # isi peta label tombol menu utama sejak plugin dimuat


async def _tg_on_cb(update, context):'''),
]

for old, new in reps:
    n = s.count(old)
    assert n == 1, (n, old[:70])
    s = s.replace(old, new)
if "\nimport threading" not in s and "import threading" not in s.split("\ndef ", 1)[0]:
    s = "import threading\n" + s
compile(s, p, "exec")
if write:
    shutil.copy2(p, p + ".bak-keyboard")
    open(p, "w", encoding="utf-8").write(s)
print(("DITULIS" if write else "UJI KERING OK") + f": {len(reps)} penggantian, sintaks OK")
