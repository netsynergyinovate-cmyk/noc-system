package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrInvalidSessionJWT adalah satu-satunya kegagalan VerifySessionJWT.
// Pemanggil (guard) menyamarkannya menjadi 401 UNAUTHORIZED; rincian
// penyebabnya sengaja tidak dibedakan agar tidak membocorkan petunjuk.
var ErrInvalidSessionJWT = errors.New("token sesi tidak valid")

// VerifySessionJWT memverifikasi JWT sesi secara ketat dan hanya
// mengembalikan userID dari klaim user_id:
//
//   - tepat 3 bagian base64url tanpa padding;
//   - header JSON dengan alg persis "HS256";
//   - tanda tangan HMAC-SHA256 cocok (perbandingan konstan waktu);
//   - klaim exp wajib ada dan berupa angka; token lewat masa hanya bila
//     now > exp, dibandingkan dengan waktu pecahan (exp == now masih
//     lolos, token yang baru lewat < 1 detik tetap ditolak);
//   - klaim user_id wajib string non-kosong; sub BUKAN fallback;
//   - klaim role diabaikan sepenuhnya (peran dibaca dari database).
//
// ParseJWT lama tidak diubah dan tetap dipakai jalur existing; fungsi ini
// khusus fondasi mutasi.
func VerifySessionJWT(token string, secret []byte, now time.Time) (string, error) {
	userID, _, err := VerifySessionJWTWithSubject(token, secret, now)
	return userID, err
}

// VerifySessionJWTWithSubject sama persis, ditambah
// klaim sub apa adanya (legacy getSession memakai
// claims.sub sebagai fallback nama; sub bukan
// fallback user_id dan tipenya tidak divalidasi).
func VerifySessionJWTWithSubject(token string, secret []byte, now time.Time) (string, any, error) {
	if len(secret) == 0 {
		return "", nil, ErrInvalidSessionJWT
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", nil, ErrInvalidSessionJWT
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", nil, ErrInvalidSessionJWT
	}
	var header struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil || header.Alg != "HS256" {
		return "", nil, ErrInvalidSessionJWT
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", nil, ErrInvalidSessionJWT
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if subtle.ConstantTimeCompare(sig, mac.Sum(nil)) != 1 {
		return "", nil, ErrInvalidSessionJWT
	}

	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", nil, ErrInvalidSessionJWT
	}
	// Exp sebagai *float64: hilang -> nil, string/bool -> error unmarshal,
	// keduanya ditolak. UserID bertipe string: angka/objek -> error.
	var claims struct {
		UserID  string          `json:"user_id"`
		Subject json.RawMessage `json:"sub"`
		Exp     *float64        `json:"exp"`
	}
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return "", nil, ErrInvalidSessionJWT
	}
	nowFractional := float64(now.Unix()) + float64(now.Nanosecond())/1e9
	if claims.Exp == nil || nowFractional > *claims.Exp {
		return "", nil, ErrInvalidSessionJWT
	}
	if claims.UserID == "" {
		return "", nil, ErrInvalidSessionJWT
	}
	var subject any
	if len(claims.Subject) > 0 {
		_ = json.Unmarshal(claims.Subject, &subject)
	}
	return claims.UserID, subject, nil
}
