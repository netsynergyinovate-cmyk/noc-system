package auth

import "testing"

func strPtr(s string) *string { return &s }

func TestActorCanAsymmetry(t *testing.T) {
	cases := []struct {
		name  string
		actor Actor
		perm  Permission
		want  bool
	}{
		{"sesi role null = user audit", Actor{Type: ActorSession}, PermAuditRead, true},
		{"sesi role null = user bukan admin", Actor{Type: ActorSession}, PermRouterManage, false},
		{"sesi role kosong = user", Actor{Type: ActorSession, RawRole: strPtr("")}, PermAuditRead, true},
		{"api-key role null tanpa izin audit", Actor{Type: ActorAPIKey}, PermAuditRead, false},
		{"api-key role null tanpa izin apa pun", Actor{Type: ActorAPIKey}, PermRouterManage, false},
		{"api-key role kosong = user", Actor{Type: ActorAPIKey, RawRole: strPtr("")}, PermAuditRead, true},
		{"api-key role kosong bukan admin", Actor{Type: ActorAPIKey, RawRole: strPtr("")}, PermRouterManage, false},
		{"sesi admin", Actor{Type: ActorSession, RawRole: strPtr("admin")}, PermRouterManage, true},
		{"api-key admin", Actor{Type: ActorAPIKey, RawRole: strPtr("admin")}, PermRouterManage, true},
		{"kapital beda", Actor{Type: ActorSession, RawRole: strPtr("Admin")}, PermRouterManage, false},
		{"spasi sesudah koma", Actor{Type: ActorSession, RawRole: strPtr("user, admin")}, PermRouterManage, false},
		{"tanpa spasi", Actor{Type: ActorSession, RawRole: strPtr("user,admin")}, PermRouterManage, true},
	}
	for _, tc := range cases {
		if got := tc.actor.Can(tc.perm); got != tc.want {
			t.Errorf("%s: Can(%q) = %v, want %v", tc.name, tc.perm, got, tc.want)
		}
	}
	// Tanpa izin yang diminta Can() false untuk semua aktor.
	if (Actor{Type: ActorAPIKey}).Can() || (Actor{Type: ActorSession, RawRole: strPtr("developer")}).Can() {
		t.Error("Can() tanpa izin harus false")
	}
}

func TestActorCanOneRoleMustSatisfyAll(t *testing.T) {
	// user memegang audit:read, admin memegang router:manage; gabungan
	// keduanya tidak boleh memenuhi permintaan dua izin sekaligus kecuali
	// satu peran (admin) memang memegang keduanya.
	actor := Actor{Type: ActorSession, RawRole: strPtr("user,admin")}
	if !actor.Can(PermAuditRead, PermRouterManage) {
		t.Error("admin sendiri memegang audit:read + router:manage")
	}
	actor = Actor{Type: ActorSession, RawRole: strPtr("user,superadmin")}
	if actor.Can(PermDeployManage, PermAuditRead) {
		t.Error("tidak ada satu peran yang memegang deploy:manage di sini")
	}
	actor = Actor{Type: ActorSession, RawRole: strPtr("developer,user")}
	if !actor.Can(PermDeployManage, PermUserBan, PermSessionRevoke) {
		t.Error("developer memegang semuanya")
	}
}

func TestActorIsAPIKey(t *testing.T) {
	if (Actor{Type: ActorSession}).IsAPIKey() {
		t.Error("sesi bukan api-key")
	}
	if !(Actor{Type: ActorAPIKey}).IsAPIKey() {
		t.Error("api-key harus IsAPIKey")
	}
}
