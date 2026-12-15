package auth

import "testing"

func TestAPIKeyTokenAndHash(t *testing.T) {
	if !IsAPIKeyToken("noc_abc123") {
		t.Error("noc_ harus jalur api-key")
	}
	for _, token := range []string{"", "noc", "NOC_abc", " noc_abc", "xnoc_abc"} {
		if IsAPIKeyToken(token) {
			t.Errorf("IsAPIKeyToken(%q) = true, want false", token)
		}
	}
	// SHA-256 hex yang diketahui: hash dari "abc".
	if got := HashAPIKey("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("HashAPIKey(abc) = %q", got)
	}
	if HashAPIKey("noc_a") == HashAPIKey("noc_b") {
		t.Error("hash token berbeda tidak boleh sama")
	}
}
