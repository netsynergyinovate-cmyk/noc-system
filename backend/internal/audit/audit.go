package audit

import "context"

// Entry adalah satu baris audit_log. Detail harus berasal dari BuildDetail
// agar sudah tersanitasi; Recorder tidak menyaring ulang (penyaringan ulang
// akan meredaksi requestId/apiKeyId yang disuntikkan pasca-sanitasi).
type Entry struct {
	UserID string
	Action string
	Target string
	Detail map[string]any
}

// Recorder menyimpan satu Entry audit.
type Recorder interface {
	Record(ctx context.Context, entry Entry) error
}

// BuildDetail menyusun detail audit final dari detail pemanggil:
//
//  1. kunci method/actorType/requestId/apiKeyId dari pemanggil dibuang
//     (pemanggil tidak bisa memalsukan identitas jejak);
//  2. sisanya disanitasi dengan SanitizeDetail;
//  3. method, actorType, dan requestId disuntikkan pasca-sanitasi, plus
//     apiKeyId hanya bila actorType == "api-key" dan id-nya non-kosong.
func BuildDetail(caller map[string]any, method, actorType, requestID, apiKeyID string) map[string]any {
	filtered := make(map[string]any, len(caller))
	for key, value := range caller {
		switch key {
		case "method", "actorType", "requestId", "apiKeyId":
			continue
		}
		filtered[key] = value
	}
	out := SanitizeDetail(filtered)
	out["method"] = method
	out["actorType"] = actorType
	out["requestId"] = requestID
	if actorType == "api-key" && apiKeyID != "" {
		out["apiKeyId"] = apiKeyID
	}
	return out
}
