package botengine

import (
	"encoding/json"
	"reflect"
	"time"
)

// Compare membandingkan keputusan Go vs legacy; mengembalikan nama field
// yang beda (tanpa isi) untuk log teredaksi shadow.
func Compare(legacy, got Result) []string {
	var diff []string
	eqStr := func(a, b *string) bool {
		if a == nil || b == nil {
			return a == b
		}
		return *a == *b
	}
	if legacy.Action != got.Action {
		diff = append(diff, "action")
	}
	if !eqStr(legacy.Text, got.Text) {
		diff = append(diff, "text")
	}
	if !eqStr(legacy.Fallback, got.Fallback) {
		diff = append(diff, "fallback")
	}
	if !eqStr(legacy.AdminNotice, got.AdminNotice) {
		diff = append(diff, "adminNotice")
	}
	if !reflect.DeepEqual(normNotify(legacy.Notify), normNotify(got.Notify)) {
		diff = append(diff, "notify")
	}
	ls, gs := legacy.Session, got.Session
	if ls.State != gs.State {
		diff = append(diff, "session.state")
	}
	if !reflect.DeepEqual(normData(ls.Data), normData(gs.Data)) {
		diff = append(diff, "session.data")
	}
	if jsonStr(ls.History) != jsonStr(gs.History) {
		diff = append(diff, "session.history")
	}
	if ls.PinFailed != gs.PinFailed {
		diff = append(diff, "session.pinFailed")
	}
	if !eqTime(ls.PinLockedUntil, gs.PinLockedUntil) {
		diff = append(diff, "session.pinLockedUntil")
	}
	if !eqTime(ls.PausedUntil, gs.PausedUntil) {
		diff = append(diff, "session.pausedUntil")
	}
	if !eqTime(&ls.UpdatedAt, &gs.UpdatedAt) {
		diff = append(diff, "session.updatedAt")
	}
	return diff
}

func normNotify(n []Notify) []Notify {
	if n == nil {
		return []Notify{}
	}
	return n
}
func normData(d map[string]string) map[string]string {
	if d == nil {
		return map[string]string{}
	}
	return d
}
func jsonStr(v any) string {
	if v == nil {
		return "null"
	}
	b, _ := json.Marshal(v)
	if string(b) == "null" {
		return "[]"
	}
	return string(b)
}
func eqTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.UnixMilli() == b.UnixMilli()
}
