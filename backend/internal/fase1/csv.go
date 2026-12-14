package fase1

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Port src/lib/csv-export.ts: sel string berawalan karakter formula
// (= + - @ tab CR) diberi awalan ', kutip digandakan, baris CRLF termasuk
// CRLF penutup.

// csvCell meniru cell() legacy untuk sel string.
func csvCell(text string) string {
	if text != "" {
		switch text[0] {
		case '=', '+', '-', '@', '\t', '\r':
			text = "'" + text
		}
	}
	if strings.ContainsAny(text, "\",\r\n") {
		return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	}
	return text
}

func toCSV(headers []string, rows [][]string) string {
	var b strings.Builder
	writeRow := func(row []string) {
		for i, cell := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(csvCell(cell))
		}
		b.WriteString("\r\n")
	}
	writeRow(headers)
	for _, row := range rows {
		writeRow(row)
	}
	return b.String()
}

// BuildAuditCSV membangun isi CSV audit/export persis route legacy
// (tanpa BOM; pemanggil menambahkan BOM UTF-8).
func BuildAuditCSV(rows []AuditRow) string {
	out := make([][]string, 0, len(rows))
	for _, e := range rows {
		var actor string
		switch {
		case e.ActorName != nil && *e.ActorName != "":
			email := "null" // template JS legacy: `${name} <${email}>`
			if e.ActorEmail != nil {
				email = *e.ActorEmail
			}
			actor = *e.ActorName + " <" + email + ">"
		case e.ActorEmail != nil:
			actor = *e.ActorEmail
		default:
			actor = "Sistem"
		}
		detail := "{}"
		if len(e.Detail) > 0 && string(e.Detail) != "null" {
			// Rapatkan byte jsonb apa adanya (urutan kunci tersimpan),
			// bukan re-marshal map yang mengurutkan kunci.
			var buf bytes.Buffer
			if err := json.Compact(&buf, e.Detail); err == nil {
				detail = buf.String()
			} else {
				detail = string(e.Detail)
			}
		}
		out = append(out, []string{
			FormatISOms(e.CreatedAt),
			e.Action,
			e.Target,
			actor,
			detail,
		})
	}
	return toCSV([]string{"Waktu", "Aksi", "Target", "Aktor", "Detail"}, out)
}
