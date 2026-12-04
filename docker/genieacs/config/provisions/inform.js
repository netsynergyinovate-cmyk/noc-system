// NOC: kredensial ConnectionRequest hanya diatur provision noc-connreq. Dulu provision ini juga menyetelnya
// (ID perangkat), bertabrakan dengan noc-connreq (noc_acs) sehingga modem ditulisi bolak-balik.

const informInterval = 300;

// Refresh values daily
const daily = Date.now(86400000);

// NOC: PeriodicInformTime bawaan GenieACS (offset ms dikirim sebagai 1970-01-01T..)
// sengaja tidak diset. Huawei ZL-2113X/HG8245H, GM220-S dan sebagian F609 menolaknya
// (9007 Invalid parameter value), dan seluruh channel "inform" ikut gagal.
// Nilai bawaan modem 0001-01-01 ("tanpa jam tertentu") sudah sah menurut TR-069.

declare("InternetGatewayDevice.ManagementServer.PeriodicInformEnable", {value: daily}, {value: true});
declare("InternetGatewayDevice.ManagementServer.PeriodicInformInterval", {value: daily}, {value: informInterval});

declare("Device.ManagementServer.PeriodicInformEnable", {value: daily}, {value: true});
declare("Device.ManagementServer.PeriodicInformInterval", {value: daily}, {value: informInterval});
