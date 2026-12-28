package auth

import "strings"

// Permission adalah satu izin "resource:action" yang sama dengan statement
// Better Auth di src/lib/permissions.ts. Fondasi mutasi Go memakai string
// yang persis sama agar peran di kolom "user".role berarti sama di kedua sisi.
type Permission string

const (
	PermNotesReadAny     Permission = "notes:read-any"
	PermNotesDeleteAny   Permission = "notes:delete-any"
	PermCPEManage        Permission = "cpe:manage"
	PermRouterManage     Permission = "router:manage"
	PermAlertHandle      Permission = "alert:handle"
	PermThresholdManage  Permission = "threshold:manage"
	PermAuditRead        Permission = "audit:read"
	PermBillingManage    Permission = "billing:manage"
	PermAPIKeyManage     Permission = "apiKey:manage"
	PermMapManage        Permission = "map:manage"
	PermSystemManage     Permission = "system:manage"
	PermDeployManage     Permission = "deploy:manage"
	PermInventarisManage Permission = "inventaris:manage"

	PermUserCreate      Permission = "user:create"
	PermUserList        Permission = "user:list"
	PermUserSetRole     Permission = "user:set-role"
	PermUserBan         Permission = "user:ban"
	PermUserImpersonate Permission = "user:impersonate"
	PermUserDelete      Permission = "user:delete"
	PermUserSetPassword Permission = "user:set-password"
	PermUserSetEmail    Permission = "user:set-email"
	PermUserGet         Permission = "user:get"
	PermUserUpdate      Permission = "user:update"

	PermSessionList   Permission = "session:list"
	PermSessionRevoke Permission = "session:revoke"
	PermSessionDelete Permission = "session:delete"
)

// appPermissions adalah semua izin aplikasi selain deploy. Admin dan
// superadmin memegang semuanya; developer menambah deploy:manage.
var appPermissions = []Permission{
	PermNotesReadAny, PermNotesDeleteAny, PermCPEManage, PermRouterManage,
	PermAlertHandle, PermThresholdManage, PermAuditRead, PermBillingManage,
	PermAPIKeyManage, PermMapManage, PermSystemManage, PermInventarisManage,
}

// userSessionPermissions adalah izin Better Auth admin plugin. Sengaja TANPA
// user:impersonate-admins: izin itu tidak diberikan ke peran mana pun.
var userSessionPermissions = []Permission{
	PermUserCreate, PermUserList, PermUserSetRole, PermUserBan,
	PermUserImpersonate, PermUserDelete, PermUserSetPassword,
	PermUserSetEmail, PermUserGet, PermUserUpdate,
	PermSessionList, PermSessionRevoke, PermSessionDelete,
}

// rolePermissions memetakan nama peran ke izinnya, meniru roles di
// src/lib/permissions.ts:
//   - user: hanya audit:read.
//   - admin: semua izin aplikasi kecuali deploy, tanpa user/session.
//   - superadmin: admin + user/session, tanpa deploy.
//   - developer: semuanya, termasuk deploy:manage.
var rolePermissions = map[string]map[Permission]bool{
	"user":  permissionSet(PermAuditRead),
	"admin": permissionSet(appPermissions...),
	"superadmin": permissionSet(
		append(append([]Permission{}, appPermissions...), userSessionPermissions...)...),
	"developer": permissionSet(
		append(append(append([]Permission{}, appPermissions...),
			userSessionPermissions...), PermDeployManage)...),
}

func permissionSet(perms ...Permission) map[Permission]bool {
	set := make(map[Permission]bool, len(perms))
	for _, p := range perms {
		set[p] = true
	}
	return set
}

// allPermissions adalah gabungan semua izin yang dikenal, untuk
// ValidPermission. user:impersonate-admins sengaja tidak termasuk.
var allPermissions = func() map[Permission]bool {
	set := permissionSet(appPermissions...)
	for _, p := range userSessionPermissions {
		set[p] = true
	}
	set[PermDeployManage] = true
	return set
}()

// ValidPermission melaporkan apakah p adalah izin yang dikenal fondasi ini.
func ValidPermission(p Permission) bool {
	return allPermissions[p]
}

// RoleNames memecah kolom role mentah menjadi nama peran. Pemecahan hanya
// pada koma, TANPA trim dan peka kapital: "admin, user" menghasilkan peran
// kedua " user" yang tidak dikenal, sama seperti pembacaan Better Auth.
// String kosong menghasilkan daftar kosong.
func RoleNames(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

// RoleCan melaporkan apakah SATU nama peran memegang semua izin yang
// diminta. Peran tak dikenal tidak memegang izin apa pun, dan tanpa izin
// yang diminta hasilnya false (bukan true vakum).
func RoleCan(role string, perms ...Permission) bool {
	if len(perms) == 0 {
		return false
	}
	set, ok := rolePermissions[role]
	if !ok {
		return false
	}
	for _, p := range perms {
		if !set[p] {
			return false
		}
	}
	return true
}
