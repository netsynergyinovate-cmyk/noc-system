// Dibaca ulang paling sering sekali sehari: modem selalu melaporkan sandi kosong, jadi refresh per sesi
// (Date.now()) membuat GenieACS menulis ulang ke SETIAP modem tiap sesi (5 menit). Tulisan ke modem
// pelanggan harus seminimal mungkin (aturan pemilik: konfigurasi tidak boleh membuat pelanggan putus).
const daily = Date.now(86400000);
const deviceId = declare("DeviceID.ID", { value: 1 }).value[0];
const connUser = "noc_acs";
const connPass = "CPE_" + deviceId.slice(-6) + "_NOC_SECRET_2026";
declare(
  "InternetGatewayDevice.ManagementServer.ConnectionRequestUsername",
  { value: daily },
  { value: connUser },
);
declare(
  "InternetGatewayDevice.ManagementServer.ConnectionRequestPassword",
  { value: daily },
  { value: connPass },
);
declare(
  "Device.ManagementServer.ConnectionRequestUsername",
  { value: daily },
  { value: connUser },
);
declare(
  "Device.ManagementServer.ConnectionRequestPassword",
  { value: daily },
  { value: connPass },
);
declare(
  "InternetGatewayDevice.ManagementServer.PeriodicInformEnable",
  { value: daily },
  { value: true },
);
declare(
  "InternetGatewayDevice.ManagementServer.PeriodicInformInterval",
  { value: daily },
  { value: 300 },
);
declare(
  "Device.ManagementServer.PeriodicInformEnable",
  { value: daily },
  { value: true },
);
declare(
  "Device.ManagementServer.PeriodicInformInterval",
  { value: daily },
  { value: 300 },
);
