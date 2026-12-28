"use client";

// Set ikon cuaca vektor beranimasi untuk semua kode BMKG
// (0/1 Cerah, 2 Cerah Berawan, 3 Berawan, 4 Berawan Tebal,
// 10 Udara Kabur, 17 Petir, 45 Kabut/Asap, 60/61 Hujan Ringan,
// 63 Hujan Sedang, 65 Hujan Lebat, 95/99 Hujan Petir) + varian
// malam cerah/cerah berawan mengikuti jam lokal titik prakiraan.
// Animasi CSS murni, mati saat prefers-reduced-motion.

const CSS = `
.wx-icon{overflow:visible;flex:none}
.wx-rays{transform-origin:32px 32px;animation:wx-spin 14s linear infinite}
.wx-rays-fast{animation-duration:9s}
@keyframes wx-spin{to{transform:rotate(360deg)}}
.wx-sun{transform-origin:32px 32px;animation:wx-pulse 2.6s ease-in-out infinite}
@keyframes wx-pulse{0%,100%{transform:scale(1)}50%{transform:scale(1.1)}}
.wx-cloud{animation:wx-drift 3.4s ease-in-out infinite}
.wx-cloud-rev{animation:wx-drift-r 4.2s ease-in-out infinite}
.wx-cloud-slow{animation-duration:5.2s}
@keyframes wx-drift{0%,100%{transform:translateX(-2.5px)}50%{transform:translateX(2.5px)}}
@keyframes wx-drift-r{0%,100%{transform:translateX(2.5px)}50%{transform:translateX(-2.5px)}}
.wx-bob{animation:wx-bob 3s ease-in-out infinite}
@keyframes wx-bob{0%,100%{transform:translateY(0)}50%{transform:translateY(2px)}}
.wx-drop{animation:wx-fall 1.5s linear infinite;opacity:.25}
.wx-drop-2{animation-delay:.35s}.wx-drop-3{animation-delay:.7s}
.wx-drop-4{animation-delay:.18s}.wx-drop-5{animation-delay:.55s}
.wx-drop-6{animation-delay:.9s}.wx-drop-7{animation-delay:1.15s}
.wx-rain-med .wx-drop{animation-duration:1.05s}
.wx-rain-heavy .wx-drop{animation-duration:.72s}
@keyframes wx-fall{0%{transform:translateY(-3px);opacity:.25}30%{opacity:1}85%{opacity:1}100%{transform:translateY(9px);opacity:.2}}
.wx-bolt{transform-origin:32px 46px;animation:wx-flash 1.8s steps(1) infinite}
@keyframes wx-flash{0%,55%,100%{opacity:1;transform:scale(1)}62%,78%{opacity:.15;transform:scale(.94)}70%,86%{opacity:1;transform:scale(1.06)}}
.wx-haze{animation:wx-haze 3.2s ease-in-out infinite}
.wx-haze-2{animation-delay:.5s}.wx-haze-3{animation-delay:1s}
@keyframes wx-haze{0%,100%{transform:translateX(-4px);opacity:.45}50%{transform:translateX(4px);opacity:1}}
.wx-star{animation:wx-twinkle 2.2s ease-in-out infinite}
.wx-star-2{animation-delay:.7s}.wx-star-3{animation-delay:1.3s}
@keyframes wx-twinkle{0%,100%{opacity:.25}50%{opacity:1}}
.wx-moon{transform-origin:32px 32px;animation:wx-moon 3.4s ease-in-out infinite}
@keyframes wx-moon{0%,100%{transform:rotate(-3deg)}50%{transform:rotate(3deg)}}
.wx-sweep{transform-origin:32px 32px;animation:wx-spin 4.5s linear infinite}
.wx-pin-ring{animation:wx-ping 1.8s ease-out infinite}
@keyframes wx-ping{0%{box-shadow:0 0 0 0 rgba(245,192,78,.6)}100%{box-shadow:0 0 0 26px rgba(245,192,78,0)}}
@media (prefers-reduced-motion:reduce){.wx-icon *,.wx-pin-ring{animation:none!important}}
`;

let cssInjected = false;
function ensureCss() {
  if (cssInjected || typeof document === "undefined") return;
  cssInjected = true;
  const el = document.createElement("style");
  el.dataset.weatherIcon = "1";
  el.textContent = CSS;
  document.head.appendChild(el);
}

function Sun({ cx = 32, cy = 32, r = 11, fast = false }) {
  return (
    <>
      <g
        className={`wx-rays${fast ? " wx-rays-fast" : ""}`}
        style={{ transformOrigin: `${cx}px ${cy}px` }}
        stroke="#f5c04e"
        strokeWidth="4"
        strokeLinecap="round"
      >
        <path
          d={`M${cx} ${cy - r - 13}v7M${cx} ${cy + r + 6}v7M${cx - r - 13} ${cy}h7M${cx + r + 6} ${cy}h7M${cx - r - 8} ${cy - r - 8}l5 5M${cx + r + 3} ${cy + r + 3}l5 5M${cx + r + 8} ${cy - r - 8}l-5 5M${cx - r - 3} ${cy + r + 3}l-5 5`}
        />
      </g>
      <circle
        className="wx-sun"
        style={{ transformOrigin: `${cx}px ${cy}px` }}
        cx={cx}
        cy={cy}
        r={r}
        fill="#f5c04e"
      />
    </>
  );
}

function Cloud({
  fill,
  cls = "wx-cloud",
  ty = 0,
}: {
  fill: string;
  cls?: string;
  ty?: number;
}) {
  return (
    <g className={cls} transform={`translate(0 ${ty})`}>
      <path
        d="M18 42a10.5 10.5 0 1 1 2.2-20.8A13.5 13.5 0 0 1 46 25a9.5 9.5 0 0 1-1.2 17Z"
        fill={fill}
      />
    </g>
  );
}

function Drops({ xs, cls = "" }: { xs: number[]; cls?: string }) {
  return (
    <g className={cls} stroke="#2dd4bf" strokeWidth="4.5" strokeLinecap="round">
      {xs.map((x, i) => (
        <path key={x} className={`wx-drop wx-drop-${i + 1}`} d={`M${x} 48l-2.5 6.5`} />
      ))}
    </g>
  );
}

const Bolt = (
  <path className="wx-bolt" d="M35 42 26 56h7l-3.5 9L42 50h-7.5Z" fill="#f5c04e" />
);
const Moon = (
  <path
    className="wx-moon"
    d="M43 10a22 22 0 1 0 11 33A17.5 17.5 0 0 1 43 10Z"
    fill="#f2d98c"
  />
);
const Stars = (
  <g fill="#f2d98c">
    <circle className="wx-star" cx="50" cy="14" r="2.4" />
    <circle className="wx-star wx-star-2" cx="56" cy="26" r="1.8" />
    <circle className="wx-star wx-star-3" cx="46" cy="34" r="1.6" />
  </g>
);

export function WeatherIcon({
  code,
  hour,
  size = 24,
  label,
}: {
  code: number;
  /** Jam lokal titik prakiraan (0-23) untuk varian malam. */
  hour?: number;
  size?: number;
  label?: string;
}) {
  ensureCss();
  const night = hour !== undefined && (hour < 6 || hour >= 18);
  let body: React.ReactNode;
  switch (code) {
    case 0:
    case 1:
      body = night ? (
        <>
          {Moon}
          {Stars}
        </>
      ) : (
        <Sun />
      );
      break;
    case 2:
      body = night ? (
        <>
          <g transform="translate(-8 -8) scale(.85)">{Moon}</g>
          {Stars}
          <Cloud fill="#c3cbc3" ty={10} />
        </>
      ) : (
        <>
          <Sun cx={24} cy={24} r={8} fast />
          <Cloud fill="#d7ddd7" ty={8} />
        </>
      );
      break;
    case 3:
      body = (
        <>
          <g transform="translate(6 -8) scale(.82)">
            <Cloud fill="#aeb8ae" cls="wx-cloud wx-cloud-rev" />
          </g>
          <Cloud fill="#e3e8e3" ty={6} />
        </>
      );
      break;
    case 4:
      body = (
        <>
          <g transform="translate(4 -10) scale(.88)">
            <Cloud fill="#6b766b" cls="wx-cloud wx-cloud-slow" />
          </g>
          <g className="wx-bob">
            <Cloud fill="#454f45" cls="wx-cloud wx-cloud-slow" ty={8} />
          </g>
        </>
      );
      break;
    case 10:
      body = (
        <>
          <circle cx="32" cy="26" r="10" fill="#c9a94e" opacity=".55" />
          <g stroke="#aeb8ae" strokeWidth="4" strokeLinecap="round">
            <path className="wx-haze" d="M14 42h36" />
            <path className="wx-haze wx-haze-2" d="M18 50h28" />
            <path className="wx-haze wx-haze-3" d="M14 58h36" />
          </g>
        </>
      );
      break;
    case 17:
      body = (
        <>
          <Cloud fill="#5c665c" cls="wx-cloud wx-cloud-slow" ty={-4} />
          {Bolt}
        </>
      );
      break;
    case 45:
      body = (
        <>
          <Cloud fill="#c3cbc3" cls="wx-cloud wx-cloud-slow" ty={-10} />
          <g stroke="#9aa79c" strokeWidth="4" strokeLinecap="round">
            <path className="wx-haze" d="M13 46h38" />
            <path className="wx-haze wx-haze-2" d="M18 54h28" />
            <path className="wx-haze wx-haze-3" d="M13 62h38" />
          </g>
        </>
      );
      break;
    case 60:
    case 61:
      body = (
        <>
          <Cloud fill="#d7ddd7" ty={-4} />
          <Drops xs={[24, 33, 42]} />
        </>
      );
      break;
    case 63:
      body = (
        <>
          <Cloud fill="#c3cbc3" ty={-4} />
          <Drops xs={[17, 24, 32, 40, 47]} cls="wx-rain-med" />
        </>
      );
      break;
    case 65:
      body = (
        <>
          <Cloud fill="#5c665c" cls="wx-cloud wx-cloud-slow" ty={-4} />
          <Drops xs={[14, 20, 26, 32, 38, 44, 50]} cls="wx-rain-heavy" />
        </>
      );
      break;
    case 95:
    case 99:
      body = (
        <>
          <Cloud fill="#454f45" cls="wx-cloud wx-cloud-slow" ty={-6} />
          <g stroke="#2dd4bf" strokeWidth="4.5" strokeLinecap="round">
            <path className="wx-drop" d="M18 46l-2.5 6.5" />
            <path className="wx-drop wx-drop-3" d="M47 46l-2.5 6.5" />
          </g>
          {Bolt}
        </>
      );
      break;
    default:
      // Kode tak dikenal: ikon berawan, teks asli BMKG tetap tampil
      // di sampingnya (tidak dikarang kondisinya).
      body = <Cloud fill="#c3cbc3" ty={-2} />;
  }
  return (
    <svg
      className="wx-icon"
      width={size}
      height={size}
      viewBox="0 0 64 64"
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      {body}
    </svg>
  );
}

export function RadarSweepIcon({ size = 20 }: { size?: number }) {
  ensureCss();
  return (
    <svg className="wx-icon" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true">
      <circle cx="32" cy="32" r="24" fill="none" stroke="#394139" strokeWidth="3" />
      <circle cx="32" cy="32" r="14" fill="none" stroke="#394139" strokeWidth="3" />
      <g className="wx-sweep">
        <path d="M32 32 32 8A24 24 0 0 1 49 15Z" fill="#35d05a" opacity=".55" />
        <path d="M32 32 32 8" stroke="#35d05a" strokeWidth="3.5" strokeLinecap="round" />
      </g>
      <circle cx="32" cy="32" r="3.5" fill="#35d05a" />
    </svg>
  );
}
