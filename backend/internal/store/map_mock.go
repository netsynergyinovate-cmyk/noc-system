package store

import "time"

import "noc-isp/backend/internal/fase1"

// Mock peta lokal persis network-map-mock.ts (terjangkau hanya
// forceMock kabel zoom + detail infrastruktur; Q3 paritas).
// lastSynchronizedAt segar tiap panggil, sisanya tetap.

const mockCenterLat = -2.5786
const mockCenterLng = 101.2185

func mockCustomer(id, name, pppoe, address string, latOff, lngOff float64,
	odp, billing string, optical *float64, online bool, updated string,
	onu *Obj) *Obj {
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("pppoeUsername", pppoe)
	o.Set("routerId", "mock-router-ciara")
	o.Set("routerName", "Core CIARA Mukomuko")
	o.Set("address", address)
	o.Set("latitude", mockCenterLat+latOff)
	o.Set("longitude", mockCenterLng+lngOff)
	o.Set("odpName", odp)
	o.Set("billingStatus", billing)
	o.Set("opticalPower", optical)
	o.Set("isOnline", online)
	o.Set("lastUpdatedAt", updated)
	o.Set("onuDetails", onu)
	return o
}

func mockOnu(serial string, pon, onu int, level float64) *Obj {
	o := NewObj()
	o.Set("serialNumber", serial)
	o.Set("ponIndex", pon)
	o.Set("onuIndex", onu)
	o.Set("opticalLevel", level)
	return o
}

func mockInfra(id, name, typ string, host *string, latOff, lngOff float64,
	details *Obj) *Obj {
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("type", typ)
	if host != nil {
		o.Set("host", *host)
	}
	o.Set("status", "active")
	o.Set("latitude", mockCenterLat+latOff)
	o.Set("longitude", mockCenterLng+lngOff)
	o.Set("details", details)
	return o
}

func detailsObj(pairs ...any) *Obj {
	o := NewObj()
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

// localMockMapData = getLocalMockMapData().
func localMockMapData(now time.Time) *Obj {
	customers := []*Obj{
		mockCustomer("mock-cust-01", "17060001609@runsnet.id",
			"17060001609@runsnet.id",
			"Jl. Lintas Barat Sumatera No. 12, Teras Terunjam",
			0.0028, 0.0034, "ODP-TTJ-01", "lunas", f64p(-18.4), true,
			"2026-10-16T10:00:00.000Z", mockOnu("ZTEGC892A101", 1, 1, -18.4)),
		mockCustomer("mock-cust-02", "MARSAM (17060001610)",
			"17060001610@runsnet.id", "Desa Karang Jaya RT 02, Teras Terunjam",
			0.0041, 0.0021, "ODP-TTJ-01", "lunas", f64p(-26.2), true,
			"2026-10-16T10:00:00.000Z", mockOnu("ZTEGC892A102", 1, 2, -26.2)),
		mockCustomer("mock-cust-03", "SUWANDI (17060001611)",
			"17060001611@runsnet.id", "Simpang Tiga Terunjam",
			-0.0032, 0.0045, "ODP-TTJ-02", "isolir", nil, false,
			"2026-10-16T09:30:00.000Z", nil),
		mockCustomer("mock-cust-04", "BAMBANG SETIAWAN",
			"17060001612@runsnet.id", "Blok B Perkebunan Sawit",
			-0.0021, -0.0038, "ODP-TTJ-03", "lunas", f64p(-21.8), true,
			"2026-10-16T10:05:00.000Z", mockOnu("HWTC99482110", 2, 1, -21.8)),
		mockCustomer("mock-cust-05", "KANTOR DESA TERAS TERUNJAM",
			"17060001613@runsnet.id", "Jl. Balai Desa No. 1",
			0.0012, -0.0029, "ODP-TTJ-04", "lunas", f64p(-19.5), true,
			"2026-10-16T10:10:00.000Z", mockOnu("ZTEGC892A105", 2, 2, -19.5)),
	}
	infra := []*Obj{
		mockInfra("infra-router-ciara", "Core CIARA Mukomuko", "router",
			strp("10.10.0.1"), 0, 0,
			detailsObj("role", "Core Gateway BGP & PPPoE Server",
				"model", "MikroTik CCR2004")),
		mockInfra("infra-olt-hsgq", "OLT HSGQ Teras Terunjam", "olt",
			strp("192.168.10.2"), 0.0015, 0.0018,
			detailsObj("brand", "HSGQ EPON/GPON 8-Port",
				"uplink", "SFP+ 10G to Core CIARA")),
		mockInfra("infra-odp-01", "ODP-TTJ-01", "odp", nil, 0.0035, 0.0028,
			detailsObj("capacity", "1:8 Splitter", "connectedCustomers", 2)),
		mockInfra("infra-odp-02", "ODP-TTJ-02", "odp", nil, -0.0028, 0.0039,
			detailsObj("capacity", "1:16 Splitter", "connectedCustomers", 1)),
		mockInfra("infra-odp-03", "ODP-TTJ-03", "odp", nil, -0.0019, -0.0032,
			detailsObj("capacity", "1:8 Splitter", "connectedCustomers", 1)),
		mockInfra("infra-odp-04", "ODP-TTJ-04", "odp", nil, 0.001, -0.0025,
			detailsObj("capacity", "1:8 Splitter", "connectedCustomers", 1)),
	}
	summary := NewObj()
	summary.Set("totalCustomers", 5)
	summary.Set("geocodedCustomers", 5)
	summary.Set("onlineCustomers", 4)
	summary.Set("offlineCustomers", 1)
	summary.Set("criticalOpticsCount", 1)
	summary.Set("totalOlts", 1)
	summary.Set("totalRouters", 1)
	summary.Set("totalOdps", 4)
	ds := NewObj()
	ds.Set("provider", "Data Mock Lokal (Simulasi Topologi)")
	ds.Set("isRealData", false)
	ds.Set("lastSynchronizedAt", fase1.FormatISOms(now))
	out := NewObj()
	out.Set("customers", customers)
	out.Set("infrastructure", infra)
	out.Set("summary", summary)
	out.Set("dataSource", ds)
	return out
}
