package httpapi

import "testing"

func TestRoleIn(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{
		{"developer", true}, {"admin", true}, {"superadmin", true},
		{"user,Developer", true}, {" admin ", true},
		{"user", false}, {"", false}, {"superadmin2", false},
	}
	for _, c := range cases {
		if got := roleIn(c.role, "superadmin", "admin", "developer"); got != c.want {
			t.Errorf("roleIn(%q) = %v, want %v", c.role, got, c.want)
		}
	}
}
