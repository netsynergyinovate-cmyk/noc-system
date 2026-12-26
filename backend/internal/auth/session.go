package auth

// ActorType membedakan jalur kredensial yang lolos guard. Nilainya dipakai
// apa adanya sebagai actorType pada detail audit.
type ActorType string

const (
	ActorSession ActorType = "session"
	ActorAPIKey  ActorType = "api-key"
)

// Actor adalah identitas terverifikasi di balik satu permintaan: pemilik
// sesi login, atau pemilik API key bila jalurnya api-key.
type Actor struct {
	Type   ActorType
	UserID string
	// RawRole adalah kolom "user".role mentah dari database (nil bila NULL).
	// Sengaja tidak di-coalesce: arti nil berbeda antara sesi dan api-key
	// (lihat Can).
	RawRole *string
	// Subject klaim sub JWT sesi apa adanya (legacy
	// getSession: nama = row.name || claims.sub ||
	// "User"); kosong pada jalur api-key.
	Subject any
	// APIKeyID dan APIKeyAccess hanya terisi pada jalur api-key.
	APIKeyID     string
	APIKeyAccess string
}

// IsAPIKey melaporkan apakah aktor datang lewat API key.
func (a Actor) IsAPIKey() bool {
	return a.Type == ActorAPIKey
}

// Can melaporkan apakah aktor memegang semua izin yang diminta. Satu peran
// harus memenuhi semuanya; izin tidak digabung lintas peran. Tanpa izin
// yang diminta hasilnya false: Can() bukan jalan pintas "aktor sah"
// (RequireSession tidak memakai Can).
//
// Asimetri role kosong (keputusan terkunci fondasi mutasi):
//   - sesi dengan role NULL atau "" diperlakukan sebagai peran "user".
//   - api-key dengan role NULL tidak memegang izin apa pun (tetap lolos
//     RequireSession, gagal RequirePermission), sedangkan "" berarti "user".
func (a Actor) Can(perms ...Permission) bool {
	if len(perms) == 0 {
		return false
	}
	if a.RawRole == nil {
		if a.IsAPIKey() {
			return false
		}
		return RoleCan("user", perms...)
	}
	raw := *a.RawRole
	if raw == "" {
		raw = "user"
	}
	for _, role := range RoleNames(raw) {
		if RoleCan(role, perms...) {
			return true
		}
	}
	return false
}
