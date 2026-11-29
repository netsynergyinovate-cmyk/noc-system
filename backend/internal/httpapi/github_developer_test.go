package httpapi

import (
	"testing"

	"noc-isp/backend/internal/store"
)

func TestIsGithubDeveloper(t *testing.T) {
	cases := []struct {
		list, login string
		want        bool
	}{
		{"netsi-dev, Alice ", "alice", true},
		{"netsi-dev,alice", "NETSI-DEV", true},
		{"netsi-dev", "netsi-dev2", false},
		{"", "alice", false},
		{" , ", "", false},
		{"alice", "", false},
	}
	for _, c := range cases {
		if got := isGithubDeveloper(c.list, c.login); got != c.want {
			t.Errorf("isGithubDeveloper(%q, %q) = %v, mau %v", c.list, c.login, got, c.want)
		}
	}
}

func TestDeveloperEmail(t *testing.T) {
	cases := map[[2]string]string{
		{"budi@gmail.com", "42"}: "budi+developer@gmail.com",
		{" a.b@x.co.id ", "42"}:  "a.b+developer@x.co.id",
		{"", "42"}:               "github-42+developer@github.local",
		{"@tanpa-nama", "7"}:     "github-7+developer@github.local",
	}
	for in, want := range cases {
		if got := store.DeveloperEmail(in[0], in[1]); got != want {
			t.Errorf("DeveloperEmail(%q, %q) = %q, mau %q", in[0], in[1], got, want)
		}
	}
}
