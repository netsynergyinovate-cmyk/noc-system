package audit

import "context"

// systemDetailKeys adalah kunci detail yang hanya boleh diisi sistem
// (BuildDetail/BuildEntry), tidak pernah oleh pemanggil.
var systemDetailKeys = []string{"method", "actorType", "requestId", "apiKeyId"}

// Entry adalah satu baris audit_log.
//
// Ada dua jalur masuk, dan Recorder (PGRecorder) membedakannya:
//
//   - Terpercaya: dibuat BuildEntry. Detail pemanggil sudah disanitasi dan
//     field sistem (method/actorType/requestId/apiKeyId) disimpan terpisah
//     di dalam Entry. Saat Record, detail disanitasi ULANG (mutasi map
//     sesudah BuildEntry tidak bisa menyelipkan secret), lalu field sistem
//     yang tersimpan disuntikkan kembali apa adanya — sanitasi ulang tidak
//     meredaksi requestId/apiKeyId yang sah dan tidak bisa dipalsukan
//     lewat mutasi map Detail.
//   - Mentah: Entry literal yang dibuat pemanggil sendiri, melewati
//     BuildEntry. Saat Record, target dan detail disanitasi penuh di
//     dalam recorder; kunci sistem dari pemanggil dibuang, jadi pemanggil
//     mentah tidak bisa menulis secret maupun memalsukan identitas jejak.
type Entry struct {
	UserID string
	Action string
	Target string
	Detail map[string]any

	// trusted menandai Entry dari BuildEntry; system adalah salinan field
	// sistem yang disuntikkan BuildEntry.
	trusted bool
	system  map[string]any
}

// Recorder menyimpan satu Entry audit. Implementasi wajib menyaring ulang
// entry di dalamnya lewat SanitizeEntry (PGRecorder melakukannya), agar
// pemanggil yang melewati BuildEntry tidak bisa menulis detail mentah.
type Recorder interface {
	Record(ctx context.Context, entry Entry) error
}

// BuildDetail menyusun detail audit final dari detail pemanggil:
//
//  1. kunci method/actorType/requestId/apiKeyId dari pemanggil dibuang
//     (pemanggil tidak bisa memalsukan identitas jejak);
//  2. sisanya disanitasi dengan SanitizeDetailE (termasuk normalisasi
//     JSON tipe Go);
//  3. method, actorType, dan requestId disuntikkan pasca-sanitasi, plus
//     apiKeyId hanya bila actorType == "api-key" dan id-nya non-kosong.
//
// Detail yang tidak bisa dinormalisasi JSON adalah kegagalan audit:
// BuildDetailE mengembalikan error. BuildDetail adalah pembungkus tanpa
// error untuk pemanggil lama; pada kegagalan ia hanya mengembalikan field
// sistem plus {"detail": [REDACTED]}. Jalur audit sungguhan memakai
// BuildEntry/BuildDetailE agar kegagalan itu terlihat.
func BuildDetail(caller map[string]any, method, actorType, requestID, apiKeyID string) map[string]any {
	out, err := BuildDetailE(caller, method, actorType, requestID, apiKeyID)
	if err != nil {
		out = map[string]any{"detail": Redacted}
		for key, value := range systemDetail(method, actorType, requestID, apiKeyID) {
			out[key] = value
		}
		return out
	}
	return out
}

// BuildDetailE sama dengan BuildDetail, tetapi kegagalan sanitasi
// dikembalikan sebagai error (kegagalan audit).
func BuildDetailE(caller map[string]any, method, actorType, requestID, apiKeyID string) (map[string]any, error) {
	out, err := SanitizeDetailE(withoutSystemKeys(caller))
	if err != nil {
		return nil, err
	}
	for key, value := range systemDetail(method, actorType, requestID, apiKeyID) {
		out[key] = value
	}
	return out, nil
}

// BuildEntry membuat Entry terpercaya: target disanitasi, detail pemanggil
// disanitasi dan dilengkapi field sistem, dan field sistem disimpan
// terpisah untuk sanitasi ulang di recorder. Kegagalan sanitasi adalah
// error (kegagalan audit), bukan entry mentah.
func BuildEntry(userID, action, target string, caller map[string]any, method, actorType, requestID, apiKeyID string) (Entry, error) {
	detail, err := BuildDetailE(caller, method, actorType, requestID, apiKeyID)
	if err != nil {
		return Entry{}, err
	}
	return Entry{
		UserID:  userID,
		Action:  action,
		Target:  SanitizeTarget(target),
		Detail:  detail,
		trusted: true,
		system:  systemDetail(method, actorType, requestID, apiKeyID),
	}, nil
}

func systemDetail(method, actorType, requestID, apiKeyID string) map[string]any {
	system := map[string]any{
		"method":    method,
		"actorType": actorType,
		"requestId": requestID,
	}
	if actorType == "api-key" && apiKeyID != "" {
		system["apiKeyId"] = apiKeyID
	}
	return system
}

func withoutSystemKeys(caller map[string]any) map[string]any {
	filtered := make(map[string]any, len(caller))
	for key, value := range caller {
		isSystem := false
		for _, systemKey := range systemDetailKeys {
			if key == systemKey {
				isSystem = true
				break
			}
		}
		if !isSystem {
			filtered[key] = value
		}
	}
	return filtered
}

// SanitizeEntry menyaring ulang satu Entry tepat sebelum disimpan dan
// mengembalikan salinan yang aman ditulis:
//
//   - target selalu lewat SanitizeTarget;
//   - entry terpercaya (BuildEntry): kunci sistem pada Detail dibuang,
//     sisanya disanitasi ulang, lalu field sistem tersimpan disuntikkan
//     kembali apa adanya;
//   - entry mentah: kunci sistem dari pemanggil dibuang dan sisanya
//     disanitasi penuh, tanpa injeksi apa pun.
//
// Kegagalan normalisasi JSON adalah error (kegagalan audit).
func SanitizeEntry(entry Entry) (Entry, error) {
	detail, err := SanitizeDetailE(withoutSystemKeys(entry.Detail))
	if err != nil {
		return Entry{}, err
	}
	out := Entry{
		UserID: entry.UserID,
		Action: entry.Action,
		Target: SanitizeTarget(entry.Target),
		Detail: detail,
	}
	if entry.trusted {
		out.trusted = true
		out.system = make(map[string]any, len(entry.system))
		for key, value := range entry.system {
			out.system[key] = value
			out.Detail[key] = value
		}
	}
	return out, nil
}
