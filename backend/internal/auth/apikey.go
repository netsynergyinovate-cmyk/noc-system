package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// apiKeyPrefix adalah awalan token API key eksternal (lihat
// src/db/schema/api-keys.ts). Token berawalan ini selalu jalur api-key,
// tidak pernah dicoba sebagai JWT.
const apiKeyPrefix = "noc_"

// IsAPIKeyToken melaporkan apakah token adalah API key (awalan persis
// "noc_", peka kapital).
func IsAPIKeyToken(token string) bool {
	return strings.HasPrefix(token, apiKeyPrefix)
}

// HashAPIKey adalah SHA-256 hex dari token apa adanya, sama dengan
// key_hash yang disimpan saat API key dibuat.
func HashAPIKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
