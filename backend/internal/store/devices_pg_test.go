package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 4 wajib menjalankannya dengan PG efemeral nol SKIP.
func TestDevicesStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	id := func(name string) string { return "uji4-" + name + "-" + suffix }
	s := NewDevicesStore(pool)

	infra := []struct{ name, typ string }{
		{"root", "router"}, {"root2", "olt"}, {"odc", "odc"},
		{"odp", "odp"}, {"pole", "pole"}, {"pole2", "pole"},
	}
	for _, item := range infra {
		if _, err := pool.Exec(ctx, `
			INSERT INTO network_infrastructure
			  (id, name, type, status, latitude, longitude)
			VALUES ($1, $2, $3, 'active', -6.2, 106.8)`,
			id(item.name), "Uji "+item.name+" "+suffix, item.typ); err != nil {
			t.Fatalf("fixture infra %s: %v", item.name, err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE id LIKE $1`, "uji4-%-"+suffix)
		_, _ = pool.Exec(ctx,
			`DELETE FROM device_test_results WHERE host LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE host LIKE $1`, "%"+suffix+"%")
	})

	// Tier: root tidak boleh anak; odc hanya root; odp odc/root;
	// pole odp/odc/pole; feeder bebas.
	rejected := []struct{ parent, child string }{
		{"odc", "root"}, {"odp", "odc"}, {"pole", "odp"}, {"root", "pole"},
	}
	for _, c := range rejected {
		result, err := s.CreateRelation(ctx, CreateRelationInput{
			ParentID: id(c.parent), ChildID: id(c.child),
			RelationType: "hierarchy", Status: "active"})
		if err != nil || !result.Rejected {
			t.Errorf("tier %s->%s = %+v, %v; want rejected", c.parent, c.child, result, err)
		}
	}
	// Parent/child tak dikenal 422 pesan persis, parent dicek dulu.
	result, err := s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("hilang"), ChildID: id("hilang2"),
		RelationType: "hierarchy", Status: "active"})
	if err != nil || !result.Rejected ||
		!strings.Contains(result.Message, "Perangkat induk dengan ID") {
		t.Errorf("parent hilang = %+v, %v", result, err)
	}

	// Rantai hierarchy sah + parent_id sinkron.
	port := "PON1"
	result, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("root"), ChildID: id("odc"), RelationType: "hierarchy",
		ParentPort: &port, Status: "standby",
		Details: json.RawMessage(`{"warna":"biru"}`)})
	if err != nil || result.Rejected {
		t.Fatalf("create root->odc = %+v, %v", result, err)
	}
	odcRelationID := result.Relation.ID
	var parentID *string
	if err := pool.QueryRow(ctx,
		`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
		id("odc")).Scan(&parentID); err != nil || parentID == nil || *parentID != id("root") {
		t.Errorf("parent_id odc = %v, %v", parentID, err)
	}
	// Upsert triple sama: 201 di handler, field absen utuh, status
	// default active menimpa standby.
	result, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("root"), ChildID: id("odc"), RelationType: "hierarchy",
		Status: "active"})
	if err != nil || result.Relation.ID != odcRelationID ||
		result.Relation.ParentPort == nil || *result.Relation.ParentPort != "PON1" ||
		!strings.Contains(string(result.Relation.Details), "biru") {
		t.Errorf("upsert = %+v, %v", result.Relation, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM network_device_relations
		WHERE parent_id = $1 AND child_id = $2 AND relation_type = 'hierarchy'`,
		id("root"), id("odc")).Scan(&count); err != nil || count != 1 {
		t.Errorf("jumlah triple = %d, %v", count, err)
	}

	if _, err := s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("odc"), ChildID: id("odp"), RelationType: "hierarchy",
		Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("odp"), ChildID: id("pole"), RelationType: "hierarchy",
		Status: "active"}); err != nil {
		t.Fatal(err)
	}
	// Siklus: pole -> odc hierarchy ditolak tier dulu (odc hanya root);
	// siklus murni pole->pole2 lalu pole2->pole.
	if _, err := s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("pole"), ChildID: id("pole2"), RelationType: "hierarchy",
		Status: "active"}); err != nil {
		t.Fatal(err)
	}
	result, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("pole2"), ChildID: id("pole"), RelationType: "hierarchy",
		Status: "active"})
	if err != nil || !result.Rejected || !strings.Contains(result.Message, "siklus") {
		t.Errorf("siklus pole = %+v, %v", result, err)
	}
	// Feeder bebas tier + tanpa sinkron parent_id.
	result, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("pole"), ChildID: id("root"), RelationType: "feeder",
		Status: "active"})
	if err != nil || result.Rejected {
		t.Errorf("feeder bebas = %+v, %v", result, err)
	}
	feederID := result.Relation.ID
	// PATCH asimetri: feeder->hierarchy tanpa cek/sinkron parent_id.
	hierarchy := "hierarchy"
	result, err = s.UpdateRelation(ctx, feederID, UpdateRelationInput{
		RelationType: &hierarchy})
	if err != nil || result.Rejected || result.Relation.RelationType != "hierarchy" {
		t.Fatalf("patch feeder->hierarchy = %+v, %v", result, err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
		id("root")).Scan(&parentID); err != nil || parentID != nil {
		t.Errorf("PATCH menyinkronkan parent_id root = %v (asimetri legacy dilanggar)", parentID)
	}
	// PATCH tak dikenal 404.
	result, err = s.UpdateRelation(ctx, id("tidak-ada"), UpdateRelationInput{})
	if err != nil || !result.Rejected || !strings.Contains(result.Message, "tidak ditemukan") {
		t.Errorf("patch 404 = %+v, %v", result, err)
	}

	// Tree dari parent_id; rootId tak dikenal kosong.
	roots, err := s.HierarchyTree(ctx, id("root"))
	if err != nil || len(roots) != 1 || len(roots[0].Children) != 1 ||
		roots[0].Children[0].ID != id("odc") {
		t.Errorf("tree root = %+v, %v", roots, err)
	}
	roots, err = s.HierarchyTree(ctx, id("tidak-ada"))
	if err != nil || len(roots) != 0 {
		t.Errorf("tree rootId asing = %v, %v", roots, err)
	}
	// Siklus data manual: rootId di dalam siklus = ErrHierarchyCycle;
	// tree penuh menghilangkan simpul siklus.
	if _, err := pool.Exec(ctx, `
		UPDATE network_infrastructure SET parent_id = $2 WHERE id = $1`,
		id("pole"), id("pole2")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HierarchyTree(ctx, id("pole")); !errors.Is(err, ErrHierarchyCycle) {
		t.Errorf("tree siklus err = %v, want ErrHierarchyCycle", err)
	} else {
		var cycle *HierarchyCycleError
		if !errors.As(err, &cycle) || cycle.Length != 2 ||
			cycle.FirstIndex != 0 || cycle.LastIndex != 0 {
			t.Errorf("jalur siklus 2 simpul = %+v", cycle)
		}
	}
	if _, err := pool.Exec(ctx, `
		UPDATE network_infrastructure SET parent_id = $2 WHERE id = $1`,
		id("pole"), id("odp")); err != nil {
		t.Fatal(err)
	}

	// DELETE hierarchy mengosongkan parent_id bila cocok.
	result, err = s.DeleteRelation(ctx, odcRelationID)
	if err != nil || result.Rejected {
		t.Fatalf("delete odc relation = %+v, %v", result, err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
		id("odc")).Scan(&parentID); err != nil || parentID != nil {
		t.Errorf("parent_id odc sesudah delete = %v", parentID)
	}
	result, err = s.DeleteRelation(ctx, odcRelationID)
	if err != nil || !result.Rejected {
		t.Errorf("delete ulang = %+v, want 404 rejected", result)
	}

	// Balapan: dua POST triple sama bersamaan -> satu baris.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.CreateRelation(ctx, CreateRelationInput{
				ParentID: id("root2"), ChildID: id("odc"),
				RelationType: "hierarchy", Status: "active"})
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Errorf("balapan POST sama: %v", err)
		}
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM network_device_relations
		WHERE parent_id = $1 AND child_id = $2 AND relation_type = 'hierarchy'`,
		id("root2"), id("odc")).Scan(&count); err != nil || count != 1 {
		t.Errorf("balapan duplikat = %d, %v", count, err)
	}
	// Balapan lawan arah pole<->pole2 hierarchy baru (hapus dulu
	// relasi pole->pole2 existing lewat SQL fixture).
	if _, err := pool.Exec(ctx, `
		DELETE FROM network_device_relations
		WHERE relation_type = 'hierarchy' AND child_id = $1`, id("pole2")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE network_infrastructure SET parent_id = NULL WHERE id = $1`,
		id("pole2")); err != nil {
		t.Fatal(err)
	}
	results := make([]*RelationResult, 2)
	pairs := [][2]string{{"pole", "pole2"}, {"pole2", "pole"}}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = s.CreateRelation(ctx, CreateRelationInput{
				ParentID: id(pairs[i][0]), ChildID: id(pairs[i][1]),
				RelationType: "hierarchy", Status: "active"})
		}(i)
	}
	wg.Wait()
	wins := 0
	for i := range results {
		if errs[i] != nil {
			t.Errorf("balapan lawan arah: %v", errs[i])
		}
		if results[i] != nil && !results[i].Rejected {
			wins++
		}
	}
	if wins != 1 {
		t.Errorf("balapan lawan arah menang = %d, want tepat 1 (nol siklus)", wins)
	}

	// List + status + riwayat uji.
	host := "10.99." + suffix[len(suffix)-4:] + ".1"
	if _, err := pool.Exec(ctx, `
		INSERT INTO routers (name, host, username, password_enc, status)
		VALUES ($1, $2, 'admin', 'enc', 'aktif')`,
		"Router Uji "+suffix, host); err != nil {
		t.Fatal(err)
	}
	latency := 9
	if err := s.SaveTestResult(ctx, TestResultRow{
		DeviceType: "mikrotik", Host: host, Port: 80,
		EndpointTested: "GET http://" + host + ":80/rest/system/resource",
		Mode:           "simulator", Status: "connected", Code: "OK",
		Message: "Sukses", LatencyMs: &latency, OK: true,
		TestedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	routers, _, err := s.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range routers {
		if r.Host == host {
			found = true
		}
	}
	if !found {
		t.Errorf("router fixture tidak di list")
	}
	status, err := s.DevicesStatus(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, item := range status.Routers {
		if item.Host == host {
			found = true
			// Simulator mencemari status (paritas Q8 explorer).
			if item.Reachability != "reachable" || item.LastTestStatus == nil ||
				*item.LastTestStatus != "connected" {
				t.Errorf("status router = %+v", item)
			}
		}
	}
	if !found {
		t.Errorf("router fixture tidak di status")
	}
	relations, err := s.ListRelations(ctx, RelationFilter{DeviceID: id("odc")})
	if err != nil || len(relations) == 0 {
		t.Errorf("list relations filter = %d, %v", len(relations), err)
	}

	// Lone surrogate details: pesan Drizzle legacy, nol baris tertulis
	// di jalur insert, upsert existing, dan PATCH.
	lone := json.RawMessage(`{"x":"\ud800"}`)
	_, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("root2"), ChildID: id("pole2"),
		RelationType: "distribution", Status: "active", Details: lone})
	if err == nil || !strings.HasPrefix(err.Error(),
		`Failed query: insert into "network_device_relations"`) ||
		!strings.Contains(err.Error(), `,{"x":"\ud800"}`) ||
		strings.Contains(err.Error(), "SQLSTATE") {
		t.Errorf("insert lone surrogate err = %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM network_device_relations
		WHERE parent_id = $1 AND child_id = $2 AND relation_type = 'distribution'`,
		id("root2"), id("pole2")).Scan(&count); err != nil || count != 0 {
		t.Errorf("insert lone surrogate menulis %d baris, %v", count, err)
	}
	result, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("root2"), ChildID: id("pole2"),
		RelationType: "distribution", Status: "active",
		Details: json.RawMessage(`{"warna":"biru"}`)})
	if err != nil || result.Rejected {
		t.Fatalf("create distribution sah = %+v, %v", result, err)
	}
	distributionID := result.Relation.ID
	_, err = s.CreateRelation(ctx, CreateRelationInput{
		ParentID: id("root2"), ChildID: id("pole2"),
		RelationType: "distribution", Status: "active", Details: lone})
	if err == nil || !strings.HasPrefix(err.Error(),
		`Failed query: update "network_device_relations" set "parent_port"`) {
		t.Errorf("upsert lone surrogate err = %v", err)
	}
	_, err = s.UpdateRelation(ctx, distributionID, UpdateRelationInput{Details: lone})
	if err == nil || !strings.HasPrefix(err.Error(),
		`Failed query: update "network_device_relations" set "relation_type"`) {
		t.Errorf("patch lone surrogate err = %v", err)
	}
	var storedDetails string
	if err := pool.QueryRow(ctx, `
		SELECT details::text FROM network_device_relations WHERE id = $1`,
		distributionID).Scan(&storedDetails); err != nil ||
		!strings.Contains(storedDetails, "biru") {
		t.Errorf("details sesudah lone surrogate = %q, %v", storedDetails, err)
	}
}
