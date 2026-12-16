package store

import "encoding/json"

// Mock statis Batch 5: salinan persis network-map-mock.ts
// (6 infrastruktur + 5 pelanggan). Dipakai list/detail/hierarchy
// hanya bila forceMock eksplisit, semantik per endpoint di handler.

type infraMockCustomer struct {
	ID            string
	Name          string
	PPPoEUsername string
	Address       string
	Latitude      float64
	Longitude     float64
	OdpName       string
	BillingStatus string
	OpticalPower  *float64
	IsOnline      bool
}

func f64p(v float64) *float64 { return &v }
func strp(v string) *string   { return &v }

func infraMockPoints() []InfraPoint {
	lat, lng := -2.5786, 101.2185
	return []InfraPoint{
		{ID: "infra-router-ciara", Name: "Core CIARA Mukomuko", Type: "router",
			Host: strp("10.10.0.1"), Status: "active", Latitude: lat, Longitude: lng,
			Details: json.RawMessage(`{"role":"Core Gateway BGP & PPPoE Server","model":"MikroTik CCR2004"}`)},
		{ID: "infra-olt-hsgq", Name: "OLT HSGQ Teras Terunjam", Type: "olt",
			Host: strp("192.168.10.2"), Status: "active",
			Latitude: lat + 0.0015, Longitude: lng + 0.0018,
			Details: json.RawMessage(`{"brand":"HSGQ EPON/GPON 8-Port","uplink":"SFP+ 10G to Core CIARA"}`)},
		{ID: "infra-odp-01", Name: "ODP-TTJ-01", Type: "odp", Status: "active",
			Latitude: lat + 0.0035, Longitude: lng + 0.0028,
			Details: json.RawMessage(`{"capacity":"1:8 Splitter","connectedCustomers":2}`)},
		{ID: "infra-odp-02", Name: "ODP-TTJ-02", Type: "odp", Status: "active",
			Latitude: lat - 0.0028, Longitude: lng + 0.0039,
			Details: json.RawMessage(`{"capacity":"1:16 Splitter","connectedCustomers":1}`)},
		{ID: "infra-odp-03", Name: "ODP-TTJ-03", Type: "odp", Status: "active",
			Latitude: lat - 0.0019, Longitude: lng - 0.0032,
			Details: json.RawMessage(`{"capacity":"1:8 Splitter","connectedCustomers":1}`)},
		{ID: "infra-odp-04", Name: "ODP-TTJ-04", Type: "odp", Status: "active",
			Latitude: lat + 0.001, Longitude: lng - 0.0025,
			Details: json.RawMessage(`{"capacity":"1:8 Splitter","connectedCustomers":1}`)},
	}
}

func infraMockCustomers() []infraMockCustomer {
	lat, lng := -2.5786, 101.2185
	return []infraMockCustomer{
		{ID: "mock-cust-01", Name: "17060001609@runsnet.id",
			PPPoEUsername: "17060001609@runsnet.id",
			Address:       "Jl. Lintas Barat Sumatera No. 12, Teras Terunjam",
			Latitude:      lat + 0.0028, Longitude: lng + 0.0034,
			OdpName: "ODP-TTJ-01", BillingStatus: "lunas",
			OpticalPower: f64p(-18.4), IsOnline: true},
		{ID: "mock-cust-02", Name: "MARSAM (17060001610)",
			PPPoEUsername: "17060001610@runsnet.id",
			Address:       "Desa Karang Jaya RT 02, Teras Terunjam",
			Latitude:      lat + 0.0041, Longitude: lng + 0.0021,
			OdpName: "ODP-TTJ-01", BillingStatus: "lunas",
			OpticalPower: f64p(-26.2), IsOnline: true},
		{ID: "mock-cust-03", Name: "SUWANDI (17060001611)",
			PPPoEUsername: "17060001611@runsnet.id",
			Address:       "Simpang Tiga Terunjam",
			Latitude:      lat - 0.0032, Longitude: lng + 0.0045,
			OdpName: "ODP-TTJ-02", BillingStatus: "isolir",
			OpticalPower: nil, IsOnline: false},
		{ID: "mock-cust-04", Name: "BAMBANG SETIAWAN",
			PPPoEUsername: "17060001612@runsnet.id",
			Address:       "Blok B Perkebunan Sawit",
			Latitude:      lat - 0.0021, Longitude: lng - 0.0038,
			OdpName: "ODP-TTJ-03", BillingStatus: "lunas",
			OpticalPower: f64p(-21.8), IsOnline: true},
		{ID: "mock-cust-05", Name: "KANTOR DESA TERAS TERUNJAM",
			PPPoEUsername: "17060001613@runsnet.id",
			Address:       "Jl. Balai Desa No. 1",
			Latitude:      lat + 0.0012, Longitude: lng - 0.0029,
			OdpName: "ODP-TTJ-04", BillingStatus: "lunas",
			OpticalPower: f64p(-19.5), IsOnline: true},
	}
}

// mockCapacityUsed meniru turunan details mock legacy: capacity
// string mengandung "16" -> 16 selain itu 8; used dari
// connectedCustomers number atau 0.
func mockCapacityUsed(details json.RawMessage) (int, int) {
	capacity, used := 8, 0
	var parsed map[string]json.RawMessage
	if json.Unmarshal(details, &parsed) == nil {
		var capStr string
		if raw, ok := parsed["capacity"]; ok &&
			json.Unmarshal(raw, &capStr) == nil {
			for i := 0; i+1 < len(capStr); i++ {
				if capStr[i] == '1' && capStr[i+1] == '6' {
					capacity = 16
				}
			}
		}
		var n float64
		if raw, ok := parsed["connectedCustomers"]; ok &&
			json.Unmarshal(raw, &n) == nil {
			used = int(n)
		}
	}
	return capacity, used
}
