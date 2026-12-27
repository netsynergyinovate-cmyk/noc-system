"use client";

import {
  memo,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import {
  divIcon,
  type DivIcon,
  type LatLngBoundsExpression,
  type Map as LeafletMap,
} from "leaflet";
import {
  Circle,
  CircleMarker,
  MapContainer,
  Marker,
  Popup,
  TileLayer,
  Tooltip,
} from "react-leaflet";
import "leaflet/dist/leaflet.css";
import { Info, Layers, Navigation } from "lucide-react";
import {
  CONNECTION_STYLE,
  DEVICE_TYPE_STYLE,
  MARKER_ALERT,
  markerIconHtml,
} from "@/components/peta/map-style";
import type { MapDevice } from "@/services/map/types";
import { cn } from "cn";
import { Button } from "@/components/ui/button";
import { BillingStatusBadge } from "./billing-status-badge";
import { getCustomerHealth } from "@/lib/dashboard/health";
import { getOdpList, type OdpPoint } from "@/lib/dashboard/odp";
import { useSession } from "@/components/session-provider";
import { selectPreviewEnabled } from "@/lib/session-store";
import { useDashboardStore } from "@/lib/dashboard/store";
import {
  getResolvedTheme,
  subscribeTheme,
  type ResolvedTheme,
} from "@/lib/theme";
import type { DashboardCustomer } from "@/lib/dashboard/types";

// Zoom jalan kaki: cukup dekat untuk membedakan rumah, cukup jauh untuk melihat
// sekitarnya.
const FOCUS_ZOOM = 16;
const FLY_SECONDS = 0.8;
const FOCUS_RING_RADIUS = 16;
// Padding kecil: card dashboard pendek, padding besar menurunkan zoom awal
// satu tingkat dan ikon pelanggan bertumpuk.
const BOUNDS_PADDING: [number, number] = [10, 10];

// Status layanan sama dengan halaman Peta Jaringan (CONNECTION_STYLE di
// map-style.ts): hijau terhubung, kuning isolir, merah loss, abu offline.
// Sinyal lemah tidak ada di Peta; di dashboard tetap dibedakan jingga agar
// tidak tertukar kuning isolir.
type PetaStatus = "terhubung" | "isolir" | "loss" | "offline" | "warning";

const STATUS_STYLE: Record<PetaStatus, { color: string; label: string }> = {
  terhubung: { ...CONNECTION_STYLE.terhubung },
  isolir: { ...CONNECTION_STYLE.isolir },
  loss: { ...CONNECTION_STYLE.loss },
  offline: { color: CONNECTION_STYLE.unknown.color, label: "Offline" },
  warning: { color: "#f59e0b", label: "Sinyal lemah" },
};

const STATUS_ALERT: Partial<
  Record<PetaStatus, { text: string; color: string }>
> = {
  loss: MARKER_ALERT.loss,
  isolir: MARKER_ALERT.isolir,
  offline: MARKER_ALERT.offline,
  warning: { text: "!", color: "#f59e0b" },
};

function customerStatus(customer: DashboardCustomer): PetaStatus {
  if (customer.billingStatus === "isolir") return "isolir";
  if (customer.isLos) return "loss";
  if (!customer.isOnline) return "offline";
  if (getCustomerHealth(customer) === "warning") return "warning";
  return "terhubung";
}

// Ikon penanda sama persis halaman Peta (markerIconHtml): pelanggan rumah
// bulat, perangkat kotak membulat. Ukuran diskalakan zoom karena card
// dashboard kecil; zoom dekat mencapai ukuran Peta (pelanggan 24, ODP 28,
// server/OLT 32). Lencana peringatan hanya zoom >= 14 agar tidak menutupi ikon.
const iconCache = new Map<string, DivIcon>();
function petaIcon(
  kind: MapDevice["type"] | "customer",
  color: string,
  size: number,
  alert?: { text: string; color: string },
): DivIcon {
  const key = `${kind}|${color}|${size}|${alert?.text ?? ""}`;
  let icon = iconCache.get(key);
  if (!icon) {
    icon = divIcon({
      className:
        kind === "customer" ? "custom-customer-icon" : "custom-device-icon",
      html: markerIconHtml(kind, color, size, alert),
      iconSize: [size, size],
      iconAnchor: [size / 2, size / 2],
    });
    iconCache.set(key, icon);
  }
  return icon;
}

function customerIconSize(zoom: number | null): number {
  if (zoom === null || zoom < 14) return 16;
  if (zoom < 16) return 20;
  return 24;
}

function deviceIconSize(type: MapDevice["type"], zoom: number | null): number {
  const base = type === "server" ? 32 : 28;
  if (zoom === null || zoom < 14) return base - 8;
  if (zoom < 16) return base - 4;
  return base;
}

interface MapStyles {
  // Warna cincin sorotan: kontras dengan warna status.
  focus: string;
}

// Isi tooltip titik: nama dan status, lalu ODP/lokasi bila diketahui, lalu
// penanda tagihan (Lunas atau Isolir). Kotak tooltip Leaflet selalu putih (tidak
// ikut tema), jadi warna teks tetap dan penandanya memakai warna untuk
// permukaan terang.
function CustomerLabel({ customer }: { customer: DashboardCustomer }) {
  return (
    <span className="block">
      {customer.name} · {STATUS_STYLE[customerStatus(customer)].label}
      {customer.odpName && (
        <span
          className="block text-xs text-neutral-600"
          data-testid="customer-odp"
        >
          {customer.odpName}
        </span>
      )}
      <span className="mt-1 block">
        <BillingStatusBadge status={customer.billingStatus} surface="light" />
      </span>
    </span>
  );
}

// Perangkat jaringan (server/OLT, ODC, ODP, tiang) berikon sama dengan
// halaman Peta: warna + glyph per tipe dari DEVICE_TYPE_STYLE.
export interface PetaDevicePoint extends OdpPoint {
  type: MapDevice["type"];
}

const DeviceMarker = memo(function DeviceMarker({
  device,
  zoom,
}: {
  device: PetaDevicePoint;
  zoom: number | null;
}) {
  const style = DEVICE_TYPE_STYLE[device.type];
  const size = deviceIconSize(device.type, zoom);
  const icon = petaIcon(device.type, style.color, size);
  const position = useMemo<[number, number]>(
    () => [device.latitude, device.longitude],
    [device.latitude, device.longitude],
  );
  return (
    <Marker
      position={position}
      icon={icon}
      title={`${style.name}: ${device.name}`}
    >
      <Tooltip>
        <span className="block font-medium" data-testid="device-tooltip">
          {style.name}: {device.name}
          {(device.type === "odp" || device.type === "odc") &&
            ` · ${device.customerCount} pelanggan`}
        </span>
      </Tooltip>
      <Popup>
        <span className="block" data-testid="device-popup">
          <b>
            {style.name}: {device.name}
          </b>
          <span className="block text-xs">
            Koordinat {device.latitude.toFixed(6)},{" "}
            {device.longitude.toFixed(6)}
          </span>
          {(device.type === "odp" || device.type === "odc") && (
            <span className="block text-xs">
              {device.customerCount} pelanggan terhubung
            </span>
          )}
        </span>
      </Popup>
    </Marker>
  );
});

// Pelanggan berikon rumah warna status, sama dengan halaman Peta.
const CustomerMarker = memo(function CustomerMarker({
  customer,
  zoom,
}: {
  customer: DashboardCustomer;
  zoom: number | null;
}) {
  const status = customerStatus(customer);
  const size = customerIconSize(zoom);
  const icon = petaIcon(
    "customer",
    STATUS_STYLE[status].color,
    size,
    zoom !== null && zoom >= 14 ? STATUS_ALERT[status] : undefined,
  );
  const position = useMemo<[number, number]>(
    () => [customer.latitude, customer.longitude],
    [customer.latitude, customer.longitude],
  );
  const eventHandlers = useMemo(
    () => ({
      click: () => {
        useDashboardStore.getState().focusMap(customer.id);
      },
    }),
    [customer.id],
  );
  return (
    <Marker
      position={position}
      icon={icon}
      title={`${customer.name} · ${STATUS_STYLE[status].label}`}
      eventHandlers={eventHandlers}
    >
      <Tooltip>
        <CustomerLabel customer={customer} />
      </Tooltip>
      <Popup>
        <span className="block" data-testid="customer-popup">
          <CustomerLabel customer={customer} />
          <span className="block text-xs">
            Redaman{" "}
            {customer.opticalPowerDbm !== null
              ? `${customer.opticalPowerDbm.toFixed(1).replace(".", ",")} dBm`
              : "—"}
            {" · "}
            {customer.isOnline ? "Online" : "Offline"}
            {customer.isLos ? " · LOS" : ""}
          </span>
          <span className="block text-xs">
            Koordinat {customer.latitude.toFixed(6)},{" "}
            {customer.longitude.toFixed(6)}
          </span>
        </span>
      </Popup>
    </Marker>
  );
});

// Cincin dan nama di sekitar pelanggan yang disorot. Digambar di atas marker
// lain karena ditambahkan setelahnya.
function FocusRing({
  customer,
  color,
}: {
  customer: DashboardCustomer;
  color: string;
}) {
  const center = useMemo<[number, number]>(
    () => [customer.latitude, customer.longitude],
    [customer.latitude, customer.longitude],
  );
  const pathOptions = useMemo(
    () => ({ color, weight: 3, fill: false }),
    [color],
  );
  return (
    <CircleMarker
      center={center}
      radius={FOCUS_RING_RADIUS}
      pathOptions={pathOptions}
      interactive={false}
    >
      <Tooltip permanent direction="top" offset={[0, -FOCUS_RING_RADIUS]}>
        <CustomerLabel customer={customer} />
      </Tooltip>
    </CircleMarker>
  );
}

function readStyles(): MapStyles {
  const style = getComputedStyle(document.documentElement);
  return { focus: style.getPropertyValue("--foreground").trim() };
}

// Pelanggan hasil impor dari router belum punya koordinat (backend mengirim
// null). Tanpa titik yang sah, Leaflet melempar "Invalid LatLng" dan halaman
// jatuh, jadi hanya pelanggan bertitik yang digambar; sisanya tetap ada di tabel.
const hasPoint = (customer: DashboardCustomer) =>
  Number.isFinite(customer.latitude) && Number.isFinite(customer.longitude);

// Tampilan awal bila belum ada satu pun titik: seluruh Indonesia.
const DEFAULT_BOUNDS: LatLngBoundsExpression = [
  [-11, 95],
  [6, 141],
];

function getBounds(customers: DashboardCustomer[]): LatLngBoundsExpression {
  if (customers.length === 0) return DEFAULT_BOUNDS;
  const lats = customers.map((customer) => customer.latitude);
  const lngs = customers.map((customer) => customer.longitude);
  return [
    [Math.min(...lats), Math.min(...lngs)],
    [Math.max(...lats), Math.max(...lngs)],
  ];
}

// Warna dibaca dari token CSS sekali per tema; objek yang sama dipakai ulang
// supaya marker yang tidak berubah tidak digambar ulang.
const stylesByTheme = new Map<ResolvedTheme, MapStyles>();

function getStyles(theme: ResolvedTheme) {
  let styles = stylesByTheme.get(theme);
  if (!styles) {
    styles = readStyles();
    stylesByTheme.set(theme, styles);
  }
  return styles;
}

const prefersReducedMotion = () =>
  window.matchMedia("(prefers-reduced-motion: reduce)").matches;

// Menggeser peta ke pelanggan yang diminta, sekali per permintaan. Permintaan
// yang pelanggannya belum ada (mis. snapshot belum datang) ditunda sampai ada.
function useFlyToFocus(
  map: LeafletMap | null,
  seq: number | undefined,
  customer: DashboardCustomer | null,
) {
  const handledSeq = useRef(0);
  useEffect(() => {
    if (!map || seq === undefined || !customer || handledSeq.current === seq) {
      return;
    }
    handledSeq.current = seq;
    const center: [number, number] = [customer.latitude, customer.longitude];
    if (prefersReducedMotion()) {
      map.setView(center, FOCUS_ZOOM, { animate: false });
    } else {
      map.flyTo(center, FOCUS_ZOOM, { duration: FLY_SECONDS });
    }
  }, [map, seq, customer]);
}

// Data sama dengan halaman Peta: perangkat (server/ODC/ODP/tiang) dan
// tautan pelanggan -> ODP dari /api/peta/data, dibaca sekali (bukan polling).
// Koreksi pengguna 26 Des 2026: jalur/rute fiber TIDAK ditampilkan di peta
// dashboard, yang penting tempat/lokasi pelanggan + ikon ODP akurat.
// Mode demo memakai ODP contoh karena pelanggan contohnya juga tiruan.
interface PetaData {
  devices: PetaDevicePoint[];
  odpOfCustomer: Map<string, string>;
}

function usePetaData(located: DashboardCustomer[]) {
  const isDemo = useSession(selectPreviewEnabled);
  const [peta, setPeta] = useState<PetaData>({
    devices: [],
    odpOfCustomer: new Map(),
  });

  useEffect(() => {
    if (isDemo) return;
    let cancelled = false;
    const load = () =>
      fetch("/api/peta/data", {
        credentials: "same-origin",
        signal: AbortSignal.timeout(10_000),
      })
        .then((res) => (res.ok ? res.json() : null))
        .then(
          (
            body: {
              data?: {
                devices?: {
                  id: string;
                  name: string;
                  type: string;
                  latitude: number;
                  longitude: number;
                  connectedCustomersCount?: number;
                }[];
                customers?: { id: string; odpId?: string | null }[];
              };
            } | null,
          ) => {
            const data = body?.data;
            if (cancelled || !data?.devices || !data.customers) return;
            const counts = new Map<string, number>();
            for (const c of data.customers) {
              if (c.odpId) counts.set(c.odpId, (counts.get(c.odpId) ?? 0) + 1);
            }
            setPeta({
              devices: data.devices
                .filter(
                  (d) =>
                    d.type in DEVICE_TYPE_STYLE &&
                    Number.isFinite(d.latitude) &&
                    Number.isFinite(d.longitude),
                )
                .map((d) => ({
                  id: d.id,
                  name: d.name,
                  type: d.type as MapDevice["type"],
                  latitude: d.latitude,
                  longitude: d.longitude,
                  customerCount:
                    d.connectedCustomersCount ?? counts.get(d.id) ?? 0,
                })),
              odpOfCustomer: new Map(
                data.customers.flatMap((c) =>
                  c.odpId ? [[c.id, c.odpId] as const] : [],
                ),
              ),
            });
          },
        )
        .catch(() => {});
    load();
    // Peta ODP disegarkan berkala; gagal sekali tidak kosong selamanya.
    const timer = setInterval(load, 60_000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [isDemo]);

  const devices = useMemo<PetaDevicePoint[]>(
    () =>
      isDemo
        ? getOdpList(located).map((o) => ({ ...o, type: "odp" as const }))
        : peta.devices,
    [isDemo, located, peta.devices],
  );
  const odpList = useMemo(
    () => devices.filter((d) => d.type === "odp"),
    [devices],
  );

  // ODP yang melayani satu pelanggan (label); undefined bila belum tercatat.
  const odpOf = (customer: DashboardCustomer) =>
    isDemo
      ? odpList.find((o) => o.name === customer.odpName)
      : devices.find((o) => o.id === peta.odpOfCustomer.get(customer.id));

  // Pelanggan dengan nama ODP dari Peta (odp_name di tabel pelanggan kosong), untuk label.
  const labeled = useMemo(
    () =>
      isDemo
        ? located
        : located.map((c) => {
            const name = devices.find(
              (o) => o.id === peta.odpOfCustomer.get(c.id),
            )?.name;
            return name ? { ...c, odpName: name } : c;
          }),
    [isDemo, located, devices, peta],
  );

  return { devices, odpList, labeled };
}

// Dimuat hanya di browser (dynamic ssr:false), karena Leaflet butuh `window`.
export function CustomerMap({ fill = false }: { fill?: boolean } = {}) {
  const customers = useDashboardStore((state) => state.customers);
  const mapFocus = useDashboardStore((state) => state.mapFocus);
  const clearMapFocus = useDashboardStore((state) => state.clearMapFocus);
  const theme = useSyncExternalStore(
    subscribeTheme,
    getResolvedTheme,
    (): ResolvedTheme => "light",
  );
  const styles = getStyles(theme);
  // Hanya pelanggan bertitik yang masuk peta; `customers` utuh tetap dipakai tabel.
  const located = useMemo(() => customers.filter(hasPoint), [customers]);
  const unlocatedCount = customers.length - located.length;
  const bounds = useMemo(() => getBounds(located), [located]);
  const [map, setMap] = useState<LeafletMap | null>(null);
  const [zoom, setZoom] = useState<number | null>(null);

  // Layer mode: "satellite" (default) atau "streets" (OSM)
  const [layerMode, setLayerMode] = useState<"satellite" | "streets">(
    "satellite",
  );

  // GPS Lokasi Pengguna
  const [userLocation, setUserLocation] = useState<{
    lat: number;
    lng: number;
    accuracy: number;
  } | null>(null);
  const [geoStatus, setGeoStatus] = useState<string | null>(null);
  const [isLocating, setIsLocating] = useState(false);

  // Perangkat berikon (sama halaman Peta), tanpa jalur fiber.
  const { devices, odpList, labeled } = usePetaData(located);
  const [legendOpen, setLegendOpen] = useState(false);

  const focused = useMemo(
    () =>
      mapFocus
        ? (located.find((customer) => customer.id === mapFocus.customerId) ??
          null)
        : null,
    [mapFocus, located],
  );

  // Snapshot sering datang setelah peta terpasang: begitu titik pertama ada,
  // arahkan peta ke sana (sekali), bukan tetap di tampilan awal.
  const fitted = useRef(located.length > 0);
  useEffect(() => {
    if (!map || fitted.current || located.length === 0) return;
    fitted.current = true;
    map.fitBounds(getBounds(located), {
      padding: BOUNDS_PADDING,
      animate: false,
    });
  }, [map, located]);
  useFlyToFocus(map, mapFocus?.seq, focused);

  useEffect(() => {
    if (!map) return;
    const container = map.getContainer() as HTMLElement & {
      _leaflet_map?: LeafletMap;
    };
    container._leaflet_map = map;
    const update = () => setZoom(map.getZoom());
    map.on("zoomend", update);
    // Dibaca sesudah pemasangan supaya tidak mengubah state saat render.
    const frame = requestAnimationFrame(update);
    return () => {
      map.off("zoomend", update);
      cancelAnimationFrame(frame);
    };
  }, [map]);

  const handleLocateMe = () => {
    if (typeof window === "undefined" || !navigator.geolocation) {
      setGeoStatus("Geolocation tidak didukung oleh peramban ini.");
      return;
    }
    setIsLocating(true);
    setGeoStatus(null);
    navigator.geolocation.getCurrentPosition(
      (position) => {
        setIsLocating(false);
        const { latitude, longitude, accuracy } = position.coords;
        setUserLocation({ lat: latitude, lng: longitude, accuracy });
        setGeoStatus(null);
        if (map) {
          if (prefersReducedMotion()) {
            map.setView([latitude, longitude], 17, { animate: false });
          } else {
            map.flyTo([latitude, longitude], 17, { duration: FLY_SECONDS });
          }
        }
      },
      (error) => {
        setIsLocating(false);
        if (error.code === error.PERMISSION_DENIED) {
          setGeoStatus("Izin akses lokasi ditolak.");
        } else if (error.code === error.POSITION_UNAVAILABLE) {
          setGeoStatus("Lokasi tidak dapat ditentukan.");
        } else if (error.code === error.TIMEOUT) {
          setGeoStatus("Waktu pencarian lokasi habis.");
        } else {
          setGeoStatus("Gagal mengambil lokasi perangkat.");
        }
      },
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 0 },
    );
  };

  const toggleLayerMode = () => {
    setLayerMode((prev) => (prev === "satellite" ? "streets" : "satellite"));
  };

  // Menutup sorotan. Tombolnya ikut hilang, jadi fokus papan ketik dikembalikan
  // ke peta supaya pengguna tidak terlempar ke awal halaman.
  function closeFocus(showEveryone: boolean) {
    clearMapFocus();
    if (showEveryone) {
      map?.fitBounds(bounds, {
        padding: BOUNDS_PADDING,
        animate: !prefersReducedMotion(),
      });
    }
    map?.getContainer().focus();
  }

  return (
    <div
      className={fill ? "relative h-full" : "relative"}
      data-testid="customer-map"
      data-layer={layerMode}
      data-zoom={zoom ?? undefined}
      data-odp-count={odpList.length}
      data-device-count={devices.length}
      data-jalur-count={0}
    >
      <MapContainer
        ref={setMap}
        bounds={bounds}
        boundsOptions={{ padding: BOUNDS_PADDING }}
        maxZoom={20}
        scrollWheelZoom={false}
        className={cn(
          fill ? "h-full w-full rounded-lg" : "h-72 w-full rounded-lg",
          layerMode === "satellite"
            ? "leaflet-layer-satellite"
            : "leaflet-layer-streets",
        )}
      >
        {layerMode === "satellite" ? (
          <TileLayer
            key="satellite-google"
            attribution='&copy; <a href="https://www.google.com/maps" target="_blank" rel="noopener noreferrer">Google Maps</a>'
            url="https://{s}.google.com/vt/lyrs=y&x={x}&y={y}&z={z}&hl=id"
            subdomains={["mt0", "mt1", "mt2", "mt3"]}
            maxNativeZoom={19}
            maxZoom={20}
          />
        ) : (
          <TileLayer
            key="streets"
            attribution='&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>'
            url="https://tile.openstreetmap.org/{z}/{x}/{y}.png"
            subdomains={["a", "b", "c"]}
            maxNativeZoom={19}
            maxZoom={20}
          />
        )}

        {/* Perangkat jaringan berikon (server/OLT, ODC, ODP, tiang) */}
        {devices.map((device) => (
          <DeviceMarker key={device.id} device={device} zoom={zoom} />
        ))}

        {/* Pelanggan berikon rumah warna status */}
        {labeled.map((customer) => (
          <CustomerMarker key={customer.id} customer={customer} zoom={zoom} />
        ))}

        {/* Titik GPS Teknisi */}
        {userLocation && (
          <>
            <Circle
              center={[userLocation.lat, userLocation.lng]}
              radius={userLocation.accuracy}
              pathOptions={{
                color: "#3b82f6",
                fillColor: "#3b82f6",
                fillOpacity: 0.15,
                weight: 1,
              }}
            />
            <CircleMarker
              center={[userLocation.lat, userLocation.lng]}
              radius={7}
              pathOptions={{
                color: "#ffffff",
                fillColor: "#2563eb",
                fillOpacity: 1,
                weight: 2,
              }}
            >
              <Tooltip>
                <span>
                  Lokasi Saya (±{Math.round(userLocation.accuracy)} m)
                </span>
              </Tooltip>
            </CircleMarker>
          </>
        )}

        {/* Cincin penyorot pelanggan aktif */}
        {focused && mapFocus && (
          <FocusRing
            key={mapFocus.seq}
            customer={focused}
            color={styles.focus}
          />
        )}
      </MapContainer>

      {unlocatedCount > 0 && (
        <p
          className="mt-2 text-xs text-muted-foreground"
          data-testid="map-unlocated-notice"
        >
          {located.length === 0
            ? `${unlocatedCount} pelanggan belum punya koordinat, jadi belum tampil di peta.`
            : `${unlocatedCount} dari ${customers.length} pelanggan belum punya koordinat dan tidak tampil di peta.`}{" "}
          Lengkapi latitude dan longitude pelanggan agar muncul.
        </p>
      )}

      {mapFocus && (
        <div className="absolute top-2 right-2 z-[1000] flex max-w-[calc(100%-4rem)] items-center gap-2 rounded-md border bg-card/95 py-1 pr-1 pl-2.5 text-xs shadow-sm">
          <span
            className="line-clamp-2 min-w-0 leading-tight"
            data-testid="map-focus-banner"
          >
            {focused ? (
              <>
                <strong className="font-semibold">{focused.name}</strong>
                {focused.odpName && (
                  <span className="text-muted-foreground">
                    {" "}
                    · {focused.odpName}
                  </span>
                )}
              </>
            ) : (
              "Pelanggan tidak (atau belum) ada di peta"
            )}
          </span>
          {focused && (
            <a
              href={`/app/peta?customer=${encodeURIComponent(focused.id)}`}
              className="shrink-0 font-medium text-primary underline-offset-2 hover:underline"
              data-testid="map-open-peta"
            >
              Detail Peta
            </a>
          )}
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-7 shrink-0 px-2 text-xs"
            onClick={() => closeFocus(Boolean(focused))}
          >
            {focused ? "Tampilkan semua" : "Tutup"}
          </Button>
        </div>
      )}

      {/* Kontrol Layer Switcher & GPS Teknisi (Minimalis) */}
      <div className="absolute bottom-2 left-2 z-[1000] flex items-center gap-1.5">
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-7 px-2.5 text-xs gap-1.5 bg-card/95 shadow-sm font-medium"
          data-testid="layer-switcher"
          data-layer={layerMode}
          title={
            layerMode === "satellite"
              ? "Beralih ke Peta Jalan"
              : "Beralih ke Satelit"
          }
          onClick={toggleLayerMode}
        >
          <Layers className="h-3.5 w-3.5" />
          <span>{layerMode === "satellite" ? "Satelit" : "Peta Jalan"}</span>
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-7 px-2.5 text-xs gap-1.5 bg-card/95 shadow-sm font-medium"
          data-testid="gps-button"
          data-located={userLocation ? "true" : undefined}
          aria-label="Lokasi Saya"
          title="Lokasi Saya"
          onClick={handleLocateMe}
          disabled={isLocating}
        >
          <Navigation className="h-3.5 w-3.5" />
          <span>Lokasi Saya</span>
        </Button>
        {geoStatus && (
          <span
            className="rounded bg-card/95 px-2 py-1 text-[11px] text-muted-foreground shadow-sm border"
            data-testid="geo-status"
          >
            {geoStatus}
          </span>
        )}
      </div>

      {/* Legenda ringkas: warna status + ikon perangkat (gaya Peta Jaringan) */}
      {legendOpen && (
        <div
          className="absolute top-2 right-2 z-[1000] w-44 rounded-xl border border-border bg-card/95 p-2 text-[10px] text-card-foreground shadow-lg backdrop-blur-md"
          data-testid="map-legend"
        >
          <p className="mb-1 font-semibold">Status Layanan Pelanggan</p>
          <div className="grid grid-cols-2 gap-x-2">
            {(Object.keys(STATUS_STYLE) as PetaStatus[]).map((key) => (
              <div key={key} className="flex items-center gap-1.5 py-0.5">
                <span
                  className="h-2.5 w-2.5 shrink-0 rounded-full shadow-sm"
                  style={{ backgroundColor: STATUS_STYLE[key].color }}
                />
                <span className="truncate">{STATUS_STYLE[key].label}</span>
              </div>
            ))}
          </div>
          <p className="mt-1 border-t border-border pt-1 text-[9px] leading-snug text-muted-foreground">
            Rumah = pelanggan, kotak magenta = ODP. Warna ikon = status layanan.
          </p>
        </div>
      )}
      <div className="absolute right-2 bottom-7 z-[1000]">
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-7 gap-1.5 bg-card/95 px-2.5 text-xs font-medium shadow-sm"
          data-testid="map-legend-button"
          aria-expanded={legendOpen}
          onClick={() => setLegendOpen((open) => !open)}
        >
          <Info className="h-3.5 w-3.5" />
          <span>Legenda</span>
        </Button>
      </div>

      <p role="status" className="sr-only">
        {geoStatus
          ? geoStatus
          : focused
            ? `Peta digeser ke ${focused.name}`
            : mapFocus
              ? "Pelanggan tidak ditemukan di peta"
              : ""}
      </p>

      {/* Daftar titik distribusi ODP untuk aksesibilitas & pengujian */}
      <div className="sr-only" data-testid="odp-markers-container">
        {odpList.map((odp) => (
          <span
            key={odp.id}
            data-testid="odp-marker"
            data-odp-name={odp.name}
            data-customer-count={odp.customerCount}
          >
            {odp.name} · {odp.customerCount} pelanggan
          </span>
        ))}
      </div>
    </div>
  );
}
