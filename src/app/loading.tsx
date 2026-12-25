export default function Loading() {
  return (
    <div role="status" aria-label="Memuat aplikasi" className="mx-auto w-full max-w-6xl px-4 py-6 sm:px-6">
      <div className="noc-skeleton h-7 w-56 rounded-lg" />
      <div className="noc-skeleton mt-3 h-4 w-80 max-w-full rounded-md" style={{ animationDelay: "-0.25s" }} />
      <div className="mt-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
        {[0, 1, 2, 3].map((i) => (
          <div key={i} className="rounded-xl border border-border bg-card p-4">
            <div className="noc-skeleton h-3 w-24 rounded-md" style={{ animationDelay: `${-0.25 * i}s` }} />
            <div className="noc-skeleton mt-4 h-7 w-20 rounded-lg" style={{ animationDelay: `${-0.25 * (i + 1)}s` }} />
            <div className="noc-skeleton mt-3 h-3 w-32 max-w-full rounded-md" style={{ animationDelay: `${-0.25 * (i + 2)}s` }} />
          </div>
        ))}
      </div>
      <div className="mt-3 grid gap-3 lg:grid-cols-[1.6fr_1fr]">
        <div className="rounded-xl border border-border bg-card p-4">
          <div className="noc-skeleton h-3 w-28 rounded-md" />
          <div className="noc-skeleton mt-4 h-48 rounded-xl" style={{ animationDelay: "-0.5s" }} />
        </div>
        <div className="rounded-xl border border-border bg-card p-4">
          <div className="noc-skeleton h-3 w-24 rounded-md" />
          {[0, 1, 2, 3, 4].map((i) => (
            <div key={i} className="flex items-center gap-3 border-b border-border py-3 last:border-0">
              <div className="noc-skeleton size-9 shrink-0 rounded-full" style={{ animationDelay: `${-0.25 * i}s` }} />
              <div className="min-w-0 flex-1">
                <div className="noc-skeleton h-3.5 w-3/4 rounded-md" style={{ animationDelay: `${-0.25 * (i + 1)}s` }} />
                <div className="noc-skeleton mt-2 h-3 w-1/2 rounded-md" style={{ animationDelay: `${-0.25 * (i + 2)}s` }} />
              </div>
            </div>
          ))}
        </div>
      </div>
      <span className="sr-only">Memuat aplikasi…</span>
    </div>
  );
}
