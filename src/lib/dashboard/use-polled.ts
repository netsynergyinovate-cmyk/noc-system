"use client";

import { useCallback, useEffect, useRef, useState } from "react";

export interface Polled<T> {
  data: T;
  // Detik epoch saat data ini selesai dimuat; dipakai untuk menghitung
  // "sudah berapa lama" dan cap waktu update terakhir yang berhasil.
  now: number;
}

// Batas atas jeda coba-lagi sesudah gagal beruntun.
const MAX_BACKOFF_MS = 30_000;

// Memuat data lewat `load` lalu menyegarkannya tiap `intervalMs`.
//
// Pulih sendiri, tidak beku:
// - Jadwal berikutnya dipasang SESUDAH permintaan selesai (setTimeout,
//   bukan setInterval), jadi permintaan lambat/gantung tidak menumpuk
//   permintaan baru sampai koneksi browser habis dan polling mati.
//   Permintaan gantung sendiri dibatasi timeout di lapisan fetch
//   (backendGet), sehingga jadwal selalu lanjut.
// - Gagal tidak menghapus data terakhir yang berhasil; `failed` hanya
//   memberi tahu (banner), dan jeda coba-lagi naik berlipat
//   (intervalMs, 2x, 4x, ... maks 30 detik).
// - Sukses berikutnya mengosongkan `failed` (banner hilang), mengisi
//   data baru, memperbarui cap waktu `state.now`, dan mengembalikan
//   jeda ke intervalMs.
// - Hasil permintaan lama yang selesai belakangan diabaikan (generasi),
//   jadi data basi tidak menimpa data baru dan kegagalan lama tidak
//   menyalakan banner sesudah pulih.
// `load` harus tetap (fungsi modul), bukan fungsi yang dibuat ulang tiap
// render.
export function usePolled<T>(
  load: (nowSec: number) => Promise<T>,
  intervalMs: number,
) {
  const [state, setState] = useState<Polled<T> | null>(null);
  const [failed, setFailed] = useState(false);
  const [failures, setFailures] = useState(0);
  const [attempt, setAttempt] = useState(0);
  const generation = useRef(0);

  useEffect(() => {
    const gen = ++generation.current;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let consecutiveFailures = 0;

    const schedule = (delayMs: number) => {
      if (cancelled) return;
      timer = setTimeout(refresh, delayMs);
    };

    const refresh = () => {
      const requestedAt = Math.floor(Date.now() / 1000);
      let result: Promise<T>;
      try {
        result = load(requestedAt);
      } catch (err) {
        result = Promise.reject(err);
      }
      result.then(
        (data) => {
          if (cancelled || gen !== generation.current) return;
          consecutiveFailures = 0;
          setFailures(0);
          setFailed(false);
          // Cap waktu = saat sukses diterima, bukan saat diminta, supaya
          // "akhir cek" benar-benar bergerak tiap pulih.
          setState({ data, now: Math.floor(Date.now() / 1000) });
          schedule(intervalMs);
        },
        () => {
          if (cancelled || gen !== generation.current) return;
          consecutiveFailures += 1;
          setFailures(consecutiveFailures);
          setFailed(true);
          schedule(
            Math.min(
              intervalMs * 2 ** (consecutiveFailures - 1),
              MAX_BACKOFF_MS,
            ),
          );
        },
      );
    };

    refresh();
    return () => {
      cancelled = true;
      if (timer !== undefined) clearTimeout(timer);
    };
  }, [load, intervalMs, attempt]);

  // Coba lagi sekarang juga, memotong jeda backoff yang sedang berjalan.
  const retry = useCallback(() => setAttempt((value) => value + 1), []);

  return { state, failed, failures, retry };
}
