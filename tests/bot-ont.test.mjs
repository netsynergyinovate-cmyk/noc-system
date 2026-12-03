import test from "node:test";
import assert from "node:assert/strict";
import { ontInfo } from "../src/lib/bot/ont.ts";

const detail = {
  deviceId: "x", serialNumber: "SN1", manufacturer: "CDTC", oui: "", productClass: "FD511GW", hardwareVersion: "",
  softwareVersion: "V1", ponType: "EPON", pppoeUsername: "budi", wanIp: "", tr069Ip: "", macAddress: "",
  uptimeSeconds: 60, lastInform: "", registered: "",
  acs: { url: "http://acs", username: "acs", informEnabled: true, informInterval: 300, connectionRequestUrl: "" },
  optical: { rxDbm: -21, txDbm: 2, lossDb: 23, temperatureC: null, biasMa: null, voltageV: null },
  health: { cpuPercent: null, memoryFreeKb: null, memoryTotalKb: null, temperatures: [{ name: "cpu", celsius: 50 }] },
  wans: [
    { name: "TR069", username: "", status: "Connected", ip: "10.30.0.5", mac: "", uptimeSeconds: 1, kind: "IPoE" },
    { name: "INTERNET", username: "budi", status: "Connected", ip: "100.64.0.9", mac: "", uptimeSeconds: 1, kind: "PPPoE" },
  ],
  wlans: [{ index: 1, ssid: "Rumah", enabled: true, channel: 6, standard: "n", clients: 1, hasPassphrase: true }],
  hosts: [
    { hostname: "HP", ip: "192.168.1.2", mac: "aa", interfaceType: "802.11", band: "", active: true },
    { hostname: "Laptop", ip: "192.168.1.3", mac: "bb", interfaceType: "Ethernet", band: "", active: true },
    { hostname: "Lama", ip: "192.168.1.9", mac: "cc", interfaceType: "802.11", band: "", active: false },
  ],
  ethernet: [{ index: 1, name: "LAN1", status: "Up", linkUp: true, speedMbps: 100, enabled: true }, { index: 2, name: "LAN2", status: "NoLink", linkUp: false, speedMbps: null, enabled: true }],
  activeClients: 1,
};

test("ontInfo: WAN PPPoE dipilih (bukan TR-069), hanya perangkat aktif, tanpa data ACS", () => {
  const o = ontInfo(detail, true);
  assert.equal(o.wanIp, "100.64.0.9");
  assert.equal(o.wanStatus, "Terhubung");
  assert.equal(o.model, "CDTC FD511GW");
  assert.equal(o.temperatureC, 50, "suhu optik kosong -> sensor modem");
  assert.equal(o.lastInform, null);
  assert.deepEqual(o.lan, { up: 1, total: 2 });
  assert.deepEqual(o.hosts, [{ name: "HP", ip: "192.168.1.2", wifi: true }, { name: "Laptop", ip: "192.168.1.3", wifi: false }]);
  assert.doesNotMatch(JSON.stringify(o), /acs/i);
});
