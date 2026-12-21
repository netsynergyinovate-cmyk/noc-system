package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
)

// Batch 13 v1/data: allowlist 30 dataset persis
// external-data.service.ts (urutan daftar = urutan respons
// tanpa dataset). Kolom + urutan JSON dari definisi Drizzle
// src/db/schema/*; omit rahasia routers/olts.passwordEnc,
// cpe-tasks.payload, runsnet-customers.phone tidak pernah
// dipilih. Nama tabel/kolom hardcode di sini, tidak pernah
// dari kiriman klien; limit/offset parameter terikat.
// Tipe meniru Drizzle: timestamp -> ISO ms, numeric/bigint
// mode number -> Number(teks), jsonb -> JSON.parse, uuid[]
// -> array string, double NaN/Infinity -> null JSON.

type extKind int

const (
	extText extKind = iota
	extInt
	extFloat
	extNumeric
	extBigInt
	extBool
	extTime
	extJSON
	extTextArray
)

type extColumn struct {
	key  string
	col  string
	kind extKind
}

type extDataset struct {
	name  string
	table string
	order []string
	cols  []extColumn
}

var externalDatasets = []extDataset{
	{name: "routers", table: "routers", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"host", "host", extText},
		{"username", "username", extText},
		{"protocol", "protocol", extText},
		{"status", "status", extText},
		{"latitude", "latitude", extFloat},
		{"longitude", "longitude", extFloat},
		{"lastSeenAt", "last_seen_at", extTime},
		{"createdAt", "created_at", extTime},
	}},
	{name: "olts", table: "olts", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"host", "host", extText},
		{"brand", "brand", extText},
		{"driver", "driver", extText},
		{"username", "username", extText},
		{"status", "status", extText},
		{"latitude", "latitude", extFloat},
		{"longitude", "longitude", extFloat},
		{"lastSeenAt", "last_seen_at", extTime},
		{"tr069AutobindSince", "tr069_autobind_since", extTime},
		{"createdAt", "created_at", extTime},
	}},
	{name: "olt-pon-ports", table: "olt_pon_ports", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"oltId", "olt_id", extText},
		{"ponIndex", "pon_index", extInt},
		{"rxPower", "rx_power", extNumeric},
		{"txPower", "tx_power", extNumeric},
		{"attenuation", "attenuation", extNumeric},
		{"onuOnlineCount", "onu_online_count", extInt},
		{"capturedAt", "captured_at", extTime},
	}},
	{name: "olt-onus", table: "olt_onus", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"oltId", "olt_id", extText},
		{"ponIndex", "pon_index", extInt},
		{"onuIndex", "onu_index", extInt},
		{"description", "description", extText},
		{"model", "model", extText},
		{"serialNumber", "serial_number", extText},
		{"customerId", "customer_id", extText},
		{"rxPower", "rx_power", extNumeric},
		{"txPower", "tx_power", extNumeric},
		{"attenuation", "attenuation", extNumeric},
		{"status", "status", extText},
		{"capturedAt", "captured_at", extTime},
		{"firstSeenAt", "first_seen_at", extTime},
		{"offlineSince", "offline_since", extTime},
		{"tr069BoundAt", "tr069_bound_at", extTime},
	}},
	{name: "customers", table: "customers", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"pppoeUsername", "pppoe_username", extText},
		{"routerId", "router_id", extText},
		{"address", "address", extText},
		{"latitude", "latitude", extNumeric},
		{"longitude", "longitude", extNumeric},
		{"odpName", "odp_name", extText},
		{"billingStatus", "billing_status", extText},
		{"isolirRouter", "isolir_router", extBool},
		{"isolirRouterAt", "isolir_router_at", extTime},
		{"opticalPower", "optical_power", extNumeric},
		{"isOnline", "is_online", extBool},
		{"lastUpdatedAt", "last_updated_at", extTime},
	}},
	{name: "bot-phones", table: "bot_phones", order: []string{"phone"}, cols: []extColumn{
		{"phone", "phone", extText},
		{"customerId", "customer_id", extText},
		{"role", "role", extText},
		{"createdAt", "created_at", extTime},
	}},
	{name: "alerts", table: "alerts", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"routerId", "router_id", extText},
		{"customerId", "customer_id", extText},
		{"type", "type", extText},
		{"severity", "severity", extText},
		{"status", "status", extText},
		{"title", "title", extText},
		{"message", "message", extText},
		{"startedAt", "started_at", extTime},
		{"detectedAt", "detected_at", extTime},
		{"endedAt", "ended_at", extTime},
		{"timeSource", "time_source", extText},
		{"timeUncertaintySeconds", "time_uncertainty_seconds", extInt},
		{"endTimeSource", "end_time_source", extText},
		{"endTimeUncertaintySeconds", "end_time_uncertainty_seconds", extInt},
		{"handledBy", "handled_by", extText},
		{"handledAt", "handled_at", extTime},
		{"locationName", "location_name", extText},
		{"locationAddress", "location_address", extText},
		{"locationOdp", "location_odp", extText},
		{"latitude", "latitude", extFloat},
		{"longitude", "longitude", extFloat},
		{"detail", "detail", extJSON},
		{"ticketStatus", "ticket_status", extText},
		{"ticketPriority", "ticket_priority", extText},
		{"ticketNotes", "ticket_notes", extText},
		{"actionTaken", "action_taken", extText},
		{"dispatchTechnician", "dispatch_technician", extBool},
		{"technicianName", "technician_name", extText},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "alert-thresholds", table: "alert_thresholds", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"ruleKind", "rule_kind", extText},
		{"threshold", "threshold", extFloat},
		{"forSeconds", "for_seconds", extInt},
		{"updatedBy", "updated_by", extText},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "network-logs", table: "network_logs", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"routerId", "router_id", extText},
		{"customerId", "customer_id", extText},
		{"type", "type", extText},
		{"severity", "severity", extText},
		{"startedAt", "started_at", extTime},
		{"endedAt", "ended_at", extTime},
		{"detail", "detail", extJSON},
	}},
	{name: "cpe-tasks", table: "cpe_tasks", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"customerId", "customer_id", extText},
		{"action", "action", extText},
		{"status", "status", extText},
		{"createdBy", "created_by", extText},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "device-test-results", table: "device_test_results", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"deviceType", "device_type", extText},
		{"deviceId", "device_id", extText},
		{"host", "host", extText},
		{"port", "port", extInt},
		{"username", "username", extText},
		{"endpointTested", "endpoint_tested", extText},
		{"mode", "mode", extText},
		{"status", "status", extText},
		{"code", "code", extText},
		{"statusCode", "status_code", extInt},
		{"message", "message", extText},
		{"latencyMs", "latency_ms", extInt},
		{"ok", "ok", extBool},
		{"details", "details", extJSON},
		{"testedBy", "tested_by", extText},
		{"testedAt", "tested_at", extTime},
		{"createdAt", "created_at", extTime},
	}},
	{name: "traffic-samples", table: "traffic_samples", order: []string{"router_id", "sampled_at"}, cols: []extColumn{
		{"routerId", "router_id", extText},
		{"sampledAt", "sampled_at", extTime},
		{"rxMbps", "rx_mbps", extFloat},
		{"txMbps", "tx_mbps", extFloat},
	}},
	{name: "vlan-traffic-samples", table: "vlan_traffic_samples", order: []string{"vlan_name", "sampled_at"}, cols: []extColumn{
		{"vlanName", "vlan_name", extText},
		{"vlanId", "vlan_id", extInt},
		{"ponIndex", "pon_index", extInt},
		{"sampledAt", "sampled_at", extTime},
		{"downloadMbps", "download_mbps", extFloat},
		{"uploadMbps", "upload_mbps", extFloat},
		{"rxBytes", "rx_bytes", extBigInt},
		{"txBytes", "tx_bytes", extBigInt},
	}},
	{name: "netflow-samples", table: "netflow_samples", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"routerId", "router_id", extText},
		{"customerId", "customer_id", extText},
		{"direction", "direction", extText},
		{"srcIp", "src_ip", extText},
		{"dstIp", "dst_ip", extText},
		{"srcPort", "src_port", extInt},
		{"dstPort", "dst_port", extInt},
		{"protocol", "protocol", extText},
		{"bytes", "bytes", extBigInt},
		{"packets", "packets", extInt},
		{"flows", "flows", extInt},
		{"capturedAt", "captured_at", extTime},
	}},
	{name: "billing-status", table: "billing_status", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"customerId", "customer_id", extText},
		{"status", "status", extText},
		{"invoiceRef", "invoice_ref", extText},
		{"syncedAt", "synced_at", extTime},
		{"matchKind", "match_kind", extText},
		{"billingName", "billing_name", extText},
		{"runId", "run_id", extText},
	}},
	{name: "billing-mismatches", table: "billing_mismatches", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"runId", "run_id", extText},
		{"invoiceName", "invoice_name", extText},
		{"invoiceRef", "invoice_ref", extText},
		{"invoiceStatus", "invoice_status", extText},
		{"reason", "reason", extText},
		{"customerIds", "customer_ids", extTextArray},
		{"createdAt", "created_at", extTime},
	}},
	{name: "billing-sync-runs", table: "billing_sync_runs", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"startedAt", "started_at", extTime},
		{"finishedAt", "finished_at", extTime},
		{"status", "status", extText},
		{"trigger", "trigger", extText},
		{"errorMessage", "error_message", extText},
		{"invoicesTotal", "invoices_total", extInt},
		{"matchedExact", "matched_exact", extInt},
		{"matchedNormalized", "matched_normalized", extInt},
		{"unmatchedUnknown", "unmatched_unknown", extInt},
		{"unmatchedDuplicate", "unmatched_duplicate", extInt},
		{"unmatchedAmbiguous", "unmatched_ambiguous", extInt},
		{"customersWithoutInvoice", "customers_without_invoice", extInt},
		{"statusesChanged", "statuses_changed", extInt},
		{"createdAt", "created_at", extTime},
	}},
	{name: "runsnet-customers", table: "runsnet_customers", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"custId", "cust_id", extText},
		{"name", "name", extText},
		{"serviceProfile", "service_profile", extText},
		{"type", "type", extText},
		{"spkDate", "spk_date", extText},
		{"activeDate", "active_date", extText},
		{"expiredDate", "expired_date", extText},
		{"connectivity", "connectivity", extText},
		{"status", "status", extText},
		{"rawJson", "raw_json", extText},
		{"ipAddress", "ip_address", extText},
		{"macAddress", "mac_address", extText},
		{"ipSyncedAt", "ip_synced_at", extTime},
		{"syncedAt", "synced_at", extTime},
	}},
	{name: "runsnet-invoices", table: "runsnet_invoices", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"invoiceCode", "invoice_code", extText},
		{"custId", "cust_id", extText},
		{"custName", "cust_name", extText},
		{"periode", "periode", extText},
		{"dueDate", "due_date", extText},
		{"amount", "amount", extNumeric},
		{"remainingAmount", "remaining_amount", extNumeric},
		{"agent", "agent", extText},
		{"status", "status", extText},
		{"fileUrl", "file_url", extText},
		{"syncedAt", "synced_at", extTime},
	}},
	{name: "runsnet-payments", table: "runsnet_payments", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"paymentCode", "payment_code", extText},
		{"invoiceCode", "invoice_code", extText},
		{"custId", "cust_id", extText},
		{"custName", "cust_name", extText},
		{"periode", "periode", extText},
		{"payDate", "pay_date", extText},
		{"amount", "amount", extNumeric},
		{"method", "method", extText},
		{"agent", "agent", extText},
		{"operator", "operator", extText},
		{"syncedAt", "synced_at", extTime},
	}},
	{name: "runsnet-sync-logs", table: "runsnet_sync_logs", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"status", "status", extText},
		{"customersCount", "customers_count", extInt},
		{"invoicesCount", "invoices_count", extInt},
		{"paymentsCount", "payments_count", extInt},
		{"errorMessage", "error_message", extText},
		{"startedAt", "started_at", extTime},
		{"completedAt", "completed_at", extTime},
	}},
	{name: "network-infrastructure", table: "network_infrastructure", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"type", "type", extText},
		{"host", "host", extText},
		{"status", "status", extText},
		{"latitude", "latitude", extNumeric},
		{"longitude", "longitude", extNumeric},
		{"parentId", "parent_id", extText},
		{"routeId", "route_id", extText},
		{"capacity", "capacity", extInt},
		{"usedCapacity", "used_capacity", extInt},
		{"description", "description", extText},
		{"address", "address", extText},
		{"details", "details", extJSON},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "network-cables", table: "network_cables", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"sourceId", "source_id", extText},
		{"targetId", "target_id", extText},
		{"targetType", "target_type", extText},
		{"cableType", "cable_type", extText},
		{"coreCapacity", "core_capacity", extInt},
		{"color", "color", extText},
		{"lengthMeters", "length_meters", extNumeric},
		{"polyline", "polyline", extJSON},
		{"status", "status", extText},
		{"details", "details", extJSON},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "network-device-relations", table: "network_device_relations", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"parentId", "parent_id", extText},
		{"childId", "child_id", extText},
		{"relationType", "relation_type", extText},
		{"parentPort", "parent_port", extText},
		{"childPort", "child_port", extText},
		{"status", "status", extText},
		{"details", "details", extJSON},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "network-routes", table: "network_routes", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"oltId", "olt_id", extText},
		{"odcId", "odc_id", extText},
		{"ponPort", "pon_port", extText},
		{"status", "status", extText},
		{"description", "description", extText},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "map-drawing-layers", table: "map_drawing_layers", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"description", "description", extText},
		{"opacity", "opacity", extNumeric},
		{"zIndex", "z_index", extInt},
		{"isVisible", "is_visible", extBool},
		{"shapes", "shapes", extJSON},
		{"createdBy", "created_by", extText},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "whatsapp-recipients", table: "whatsapp_recipients", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"name", "name", extText},
		{"target", "target", extText},
		{"type", "type", extText},
		{"isActive", "is_active", extBool},
		{"createdAt", "created_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
	{name: "whatsapp-logs", table: "whatsapp_logs", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"recipientId", "recipient_id", extText},
		{"recipientTarget", "recipient_target", extText},
		{"recipientName", "recipient_name", extText},
		{"message", "message", extText},
		{"alertKind", "alert_kind", extText},
		{"status", "status", extText},
		{"error", "error", extText},
		{"sentAt", "sent_at", extTime},
		{"createdAt", "created_at", extTime},
	}},
	{name: "audit-log", table: "audit_log", order: []string{"id"}, cols: []extColumn{
		{"id", "id", extText},
		{"userId", "user_id", extText},
		{"action", "action", extText},
		{"target", "target", extText},
		{"detail", "detail", extJSON},
		{"createdAt", "created_at", extTime},
	}},
	{name: "kasir-registrations", table: "kasir_registrations", order: []string{"kasir_id"}, cols: []extColumn{
		{"kasirId", "kasir_id", extText},
		{"name", "name", extText},
		{"phone", "phone", extText},
		{"address", "address", extText},
		{"packageName", "package_name", extText},
		{"price", "price", extInt},
		{"pppoeUsername", "pppoe_username", extText},
		{"latitude", "latitude", extFloat},
		{"longitude", "longitude", extFloat},
		{"kasirStatus", "kasir_status", extText},
		{"receivedAt", "received_at", extTime},
		{"updatedAt", "updated_at", extTime},
	}},
}

// ExternalDatasetNames urutan persis Object.keys legacy.
func ExternalDatasetNames() []string {
	names := make([]string, len(externalDatasets))
	for i, d := range externalDatasets {
		names[i] = d.name
	}
	return names
}

func externalDatasetByName(name string) *extDataset {
	for i := range externalDatasets {
		if externalDatasets[i].name == name {
			return &externalDatasets[i]
		}
	}
	return nil
}

// ReadExternalDataset mengambil limit+1 baris urut PK naik;
// hasMore dari baris ekstra. Dataset asing = error (handler
// sudah menolak 404 lebih dulu). Error DB diteruskan (500
// persis legacy, tidak ditelan seperti export).
func (s *ExportReportsStore) ReadExternalDataset(
	ctx context.Context, name string, limit, offset int,
) ([]*Obj, bool, error) {
	if err := s.checkPool(); err != nil {
		return nil, false, err
	}
	ds := externalDatasetByName(name)
	if ds == nil {
		return nil, false, errors.New("dataset tidak dikenal")
	}
	exprs := make([]string, len(ds.cols))
	for i, c := range ds.cols {
		switch c.kind {
		case extText, extNumeric, extBigInt:
			exprs[i] = fmt.Sprintf("%q::text", c.col)
		case extInt:
			exprs[i] = fmt.Sprintf("%q::bigint", c.col)
		case extFloat:
			exprs[i] = fmt.Sprintf("%q::float8", c.col)
		case extTextArray:
			exprs[i] = fmt.Sprintf("%q::text[]", c.col)
		default:
			exprs[i] = fmt.Sprintf("%q", c.col)
		}
	}
	orders := make([]string, len(ds.order))
	for i, o := range ds.order {
		orders[i] = fmt.Sprintf("%q ASC", o)
	}
	query := fmt.Sprintf("SELECT %s FROM %q ORDER BY %s LIMIT $1 OFFSET $2",
		strings.Join(exprs, ", "), ds.table, strings.Join(orders, ", "))
	rows, err := s.pool.Query(ctx, query, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []*Obj{}
	for rows.Next() {
		holders := make([]any, len(ds.cols))
		for i, c := range ds.cols {
			switch c.kind {
			case extText, extNumeric, extBigInt:
				var v *string
				holders[i] = &v
			case extInt:
				var v *int64
				holders[i] = &v
			case extFloat:
				var v *float64
				holders[i] = &v
			case extBool:
				var v *bool
				holders[i] = &v
			case extTime:
				var v *time.Time
				holders[i] = &v
			case extTextArray:
				var v []string
				holders[i] = &v
			default: // extJSON
				var v []byte
				holders[i] = &v
			}
		}
		if err := rows.Scan(holders...); err != nil {
			return nil, false, err
		}
		obj := NewObj()
		for i, c := range ds.cols {
			var val any
			switch c.kind {
			case extText:
				if v := holders[i].(**string); *v != nil {
					val = **v
				}
			case extNumeric, extBigInt:
				// Number(teks) JS: presisi float64, "NaN" -> NaN
				// (JSON null), nilai raksasa -> Infinity (null).
				if v := holders[i].(**string); *v != nil {
					val = fase1.JSNumberString(**v)
				}
			case extInt:
				if v := holders[i].(**int64); *v != nil {
					val = **v
				}
			case extFloat:
				if v := holders[i].(**float64); *v != nil {
					val = **v
				}
			case extBool:
				if v := holders[i].(**bool); *v != nil {
					val = **v
				}
			case extTime:
				if v := holders[i].(**time.Time); *v != nil {
					val = fase1.FormatISOms(**v)
				}
			case extTextArray:
				if v := holders[i].(*[]string); *v != nil {
					val = *v
				}
			default:
				if v := holders[i].(*[]byte); *v != nil {
					parsed, err := ParseJSJSON(*v)
					if err != nil {
						return nil, false, err
					}
					val = parsed
				}
			}
			obj.Set(c.key, val)
		}
		out = append(out, obj)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}
