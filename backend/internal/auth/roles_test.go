package auth

import "testing"

// allKnownPermissions adalah daftar izin lengkap fondasi, ditulis ulang di
// tes agar matriks peran diperiksa terhadap spesifikasi, bukan terhadap
// tabel implementasi itu sendiri.
var allKnownPermissions = []Permission{
	"notes:read-any", "notes:delete-any", "cpe:manage", "router:manage",
	"alert:handle", "threshold:manage", "audit:read", "billing:manage",
	"apiKey:manage", "map:manage", "system:manage", "deploy:manage",
	"user:create", "user:list", "user:set-role", "user:ban",
	"user:impersonate", "user:delete", "user:set-password", "user:set-email",
	"user:get", "user:update",
	"session:list", "session:revoke", "session:delete",
}

func TestRoleMatrixFull(t *testing.T) {
	appExceptDeploy := map[Permission]bool{}
	userSession := map[Permission]bool{}
	for _, p := range allKnownPermissions {
		switch {
		case p == PermDeployManage:
		case len(p) > 5 && (p[:5] == "user:" || p[:8] == "session:"):
			userSession[p] = true
		default:
			appExceptDeploy[p] = true
		}
	}
	want := map[string]map[Permission]bool{
		"user":       {PermAuditRead: true},
		"admin":      appExceptDeploy,
		"superadmin": {},
		"developer":  {},
	}
	for p := range appExceptDeploy {
		want["superadmin"][p] = true
		want["developer"][p] = true
	}
	for p := range userSession {
		want["superadmin"][p] = true
		want["developer"][p] = true
	}
	want["developer"][PermDeployManage] = true

	for role, allowed := range want {
		for _, p := range allKnownPermissions {
			if got := RoleCan(role, p); got != allowed[p] {
				t.Errorf("RoleCan(%q, %q) = %v, want %v", role, p, got, allowed[p])
			}
			if !ValidPermission(p) {
				t.Errorf("ValidPermission(%q) = false, want true", p)
			}
		}
	}
}

func TestRoleMatrixOddRoles(t *testing.T) {
	for _, role := range []string{"", "Admin", "ADMIN", " admin", "admin ", "support", "impersonate-admins"} {
		for _, p := range allKnownPermissions {
			if RoleCan(role, p) {
				t.Errorf("RoleCan(%q, %q) = true, want false", role, p)
			}
		}
	}
	// Izin yang sengaja tidak diberikan ke siapa pun dan izin asing.
	for _, p := range []Permission{"user:impersonate-admins", "notes:write", "", "deploy:read"} {
		if ValidPermission(p) {
			t.Errorf("ValidPermission(%q) = true, want false", p)
		}
		for _, role := range []string{"user", "admin", "superadmin", "developer"} {
			if RoleCan(role, p) {
				t.Errorf("RoleCan(%q, %q) = true, want false", role, p)
			}
		}
	}
}

func TestRoleNamesSplitWithoutTrim(t *testing.T) {
	cases := map[string][]string{
		"":            nil,
		"admin":       {"admin"},
		"admin,user":  {"admin", "user"},
		"admin, user": {"admin", " user"},
		"admin,,user": {"admin", "", "user"},
		",":           {"", ""},
	}
	for raw, want := range cases {
		got := RoleNames(raw)
		if len(got) != len(want) {
			t.Errorf("RoleNames(%q) = %q, want %q", raw, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("RoleNames(%q) = %q, want %q", raw, got, want)
			}
		}
	}
}

func TestRoleCanRequiresAllPermissions(t *testing.T) {
	if !RoleCan("admin", PermRouterManage, PermAuditRead) {
		t.Error("admin harus memegang router:manage + audit:read")
	}
	if RoleCan("admin", PermRouterManage, PermDeployManage) {
		t.Error("admin tidak boleh lolos bila salah satu izin tidak dipegang")
	}
	if RoleCan("tidak-ada") || RoleCan("admin") {
		t.Error("RoleCan tanpa izin harus false, peran dikenal atau tidak")
	}
}
