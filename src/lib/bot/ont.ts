// Rincian GenieACS -> data modem untuk bot pelanggan. Relatif (tanpa alias) agar bisa diuji node --test.
import type { CpeDetail } from "../genieacs/device-detail.ts";
import type { OntInfo } from "./engine.ts";

export function ontInfo(d: CpeDetail, fresh: boolean): OntInfo {
  const wan = d.wans.find((w) => w.ip && w.kind === "PPPoE") ?? d.wans.find((w) => w.ip) ?? d.wans[0];
  return {
    model: [d.manufacturer, d.productClass].filter(Boolean).join(" "),
    firmware: d.softwareVersion,
    serial: d.serialNumber,
    uptimeSeconds: d.uptimeSeconds,
    lastInform: d.lastInform || null,
    fresh,
    wanStatus: wan ? (/^connected$/i.test(wan.status) ? "Terhubung" : wan.status) : "",
    wanIp: wan?.ip || d.wanIp,
    rxDbm: d.optical.rxDbm,
    txDbm: d.optical.txDbm,
    temperatureC: d.optical.temperatureC ?? d.health.temperatures[0]?.celsius ?? null,
    cpuPercent: d.health.cpuPercent,
    wlans: d.wlans.map((w) => ({ ssid: w.ssid, clients: w.clients, enabled: w.enabled })),
    lan: { up: d.ethernet.filter((e) => e.linkUp).length, total: d.ethernet.length },
    hosts: d.hosts
      .filter((h) => h.active)
      .map((h) => ({ name: h.hostname, ip: h.ip, wifi: /802\.11|wi-?fi|wlan/i.test(`${h.interfaceType} ${h.band}`) })),
  };
}
