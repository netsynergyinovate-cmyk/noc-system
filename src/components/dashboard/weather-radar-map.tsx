"use client";

// Peta radar hujan zoom daerah Tunggal Jaya (Leaflet existing):
// peta dasar OpenStreetMap, overlay sel hujan RainViewer dari
// frame real backend Go, cincin jarak 2,5/5/10 km dari desa,
// pin desa berdenyut, zoom +/−/layar penuh, skala jarak.
// Resolusi sel radar terbatas (tile asli maks zoom 7, diperbesar
// Leaflet) — zoom dekat tidak mengarang detail per rumah.

import { useRef } from "react";
import { divIcon } from "leaflet";
import {
  Circle,
  MapContainer,
  Marker,
  ScaleControl,
  TileLayer,
  ZoomControl,
} from "react-leaflet";
import "leaflet/dist/leaflet.css";
import { Maximize } from "lucide-react";
import { getTileProviders } from "@/config/map";

const pinIcon = divIcon({
  className: "",
  html: `<div style="text-align:center;transform:translate(-50%,-50%)">
    <i class="wx-pin-ring" style="display:block;width:15px;height:15px;margin:0 auto;border-radius:50%;background:#f5c04e;border:3px solid #111"></i>
    <span style="display:inline-block;margin-top:6px;background:rgba(5,6,5,.88);color:#fff;border:1px solid #394139;border-radius:999px;padding:3px 11px;font-size:13px;font-weight:700;white-space:nowrap">Tunggal Jaya</span>
  </div>`,
  iconSize: [0, 0],
});

export function WeatherRadarMap({
  lat,
  lon,
  radarHost,
  framePath,
  frameLabel,
}: {
  lat: number;
  lon: number;
  radarHost: string;
  framePath: string | null;
  frameLabel: string;
}) {
  const wrapRef = useRef<HTMLDivElement>(null);
  return (
    <div
      ref={wrapRef}
      className="relative h-[420px] overflow-hidden rounded-xl border border-border bg-[#dfe5da] sm:h-[500px]"
    >
      <MapContainer
        center={[lat, lon]}
        zoom={12}
        minZoom={7}
        maxZoom={16}
        zoomControl={false}
        scrollWheelZoom
        className="h-full w-full"
        attributionControl
      >
        <TileLayer
          url={getTileProviders().streets.url}
          attribution={getTileProviders().streets.attribution}
          subdomains={getTileProviders().streets.subdomains}
          maxNativeZoom={getTileProviders().streets.maxNativeZoom}
          maxZoom={19}
        />
        {framePath && (
          <TileLayer
            key={framePath}
            url={`${radarHost}${framePath}/256/{z}/{x}/{y}/2/1_1.png`}
            attribution='Radar <a href="https://www.rainviewer.com">RainViewer</a>'
            opacity={0.68}
            maxNativeZoom={7}
            maxZoom={16}
          />
        )}
        {[2500, 5000, 10000].map((r) => (
          <Circle
            key={r}
            center={[lat, lon]}
            radius={r}
            pathOptions={{
              color: "#143c1e",
              weight: 1.5,
              dashArray: "6 6",
              fill: false,
              opacity: 0.55,
            }}
          />
        ))}
        {[2500, 5000, 10000].map((r) => (
          <Marker
            key={`label-${r}`}
            position={[lat + r / 111320, lon]}
            interactive={false}
            icon={divIcon({
              className: "",
              html: `<span style="transform:translate(-50%,-50%);display:inline-block;background:rgba(255,255,255,.9);color:#17301c;font-size:11px;font-weight:700;border-radius:999px;padding:1px 7px;white-space:nowrap">${r === 2500 ? "2,5 km" : `${r / 1000} km`}</span>`,
              iconSize: [0, 0],
            })}
          />
        ))}
        <Marker position={[lat, lon]} icon={pinIcon} interactive={false} />
        <ZoomControl position="topright" />
        <ScaleControl position="bottomleft" imperial={false} />
      </MapContainer>
      <div className="absolute top-3 left-3 z-[500] rounded-full border border-border bg-black/85 px-3 py-1.5 text-[13px] text-white">
        Radar · frame <b>{frameLabel}</b> WIB · zoom daerah
      </div>
      <button
        type="button"
        aria-label="Radar layar penuh"
        title="Layar penuh"
        onClick={() => {
          if (document.fullscreenElement) void document.exitFullscreen();
          else void wrapRef.current?.requestFullscreen?.();
        }}
        className="absolute top-[104px] right-3 z-[500] grid size-[38px] place-items-center rounded-[10px] border border-border bg-black/90 text-white"
      >
        <Maximize className="size-4" aria-hidden="true" />
      </button>
    </div>
  );
}

export function WeatherRadarInset({
  lat,
  lon,
  radarHost,
  framePath,
  frameLabel,
}: {
  lat: number;
  lon: number;
  radarHost: string;
  framePath: string | null;
  frameLabel: string;
}) {
  return (
    <div className="relative h-[150px] overflow-hidden rounded-xl border border-border">
      <MapContainer
        center={[lat, lon]}
        zoom={7}
        zoomControl={false}
        dragging={false}
        scrollWheelZoom={false}
        doubleClickZoom={false}
        touchZoom={false}
        keyboard={false}
        attributionControl={false}
        className="h-full w-full"
      >
        <TileLayer url={getTileProviders().streets.url} subdomains={getTileProviders().streets.subdomains} maxNativeZoom={getTileProviders().streets.maxNativeZoom} maxZoom={19} />
        {framePath && (
          <TileLayer
            key={framePath}
            url={`${radarHost}${framePath}/256/{z}/{x}/{y}/2/1_1.png`}
            opacity={0.68}
            maxNativeZoom={7}
          />
        )}
        <Marker position={[lat, lon]} icon={pinIcon} interactive={false} />
      </MapContainer>
      <span className="absolute top-2 left-2 z-[500] rounded-full bg-black/85 px-2.5 py-1 text-xs text-white">
        Konteks luas · frame {frameLabel}
      </span>
    </div>
  );
}
