package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"
)

// Pesan SyntaxError JSON.parse V8 (legacy Next request.json) untuk
// body relations rusak. Parser kecil ini hanya mencari galat pertama
// dan menyusun pesan persis V8: kelas pesan, posisi/line/column dalam
// unit UTF-16, dan snippet "Unexpected token" jendela ±10 unit.
// Body didecode UTF-8 ala WHATWG (request.json) dulu: urutan rusak
// menjadi U+FFFD per maximal subpart, bukan per byte.

// jsJSONErrorMessage mengembalikan pesan galat sebagai literal string
// JSON siap tanam, agar lone surrogate di token/snippet (mis. separuh
// emoji) ter-escape \udXXX persis JSON.stringify respons legacy.
func jsJSONErrorMessage(body []byte) json.RawMessage {
	units := decodeUTF8WHATWG(body)
	message := v8JSONError(units)
	var b strings.Builder
	writeJSONStringUnits(&b, message)
	return json.RawMessage(b.String())
}

func trimUTF8BOM(body []byte) []byte {
	return bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
}

func decodeUTF8WHATWG(body []byte) []uint16 {
	// TextDecoder request.json menelan satu BOM UTF-8 di awal.
	body = trimUTF8BOM(body)
	units := make([]uint16, 0, len(body))
	for i := 0; i < len(body); {
		c := body[i]
		if c < 0x80 {
			units = append(units, uint16(c))
			i++
			continue
		}
		var need int
		var lo, hi byte = 0x80, 0xbf
		var cp rune
		switch {
		case c >= 0xc2 && c <= 0xdf:
			need, cp = 1, rune(c&0x1f)
		case c == 0xe0:
			need, cp, lo = 2, rune(c&0x0f), 0xa0
		case c >= 0xe1 && c <= 0xec:
			need, cp = 2, rune(c&0x0f)
		case c == 0xed:
			need, cp, hi = 2, rune(c&0x0f), 0x9f
		case c >= 0xee && c <= 0xef:
			need, cp = 2, rune(c&0x0f)
		case c == 0xf0:
			need, cp, lo = 3, rune(c&0x07), 0x90
		case c >= 0xf1 && c <= 0xf3:
			need, cp = 3, rune(c&0x07)
		case c == 0xf4:
			need, cp, hi = 3, rune(c&0x07), 0x8f
		default:
			units = append(units, 0xfffd)
			i++
			continue
		}
		consumed := 1
		valid := true
		for k := 0; k < need; k++ {
			if i+1+k >= len(body) {
				valid = false
				break
			}
			next := body[i+1+k]
			boundLo, boundHi := byte(0x80), byte(0xbf)
			if k == 0 {
				boundLo, boundHi = lo, hi
			}
			if next < boundLo || next > boundHi {
				valid = false
				break
			}
			cp = cp<<6 | rune(next&0x3f)
			consumed++
		}
		if !valid {
			units = append(units, 0xfffd)
			i += consumed
			continue
		}
		units = utf16.AppendRune(units, cp)
		i += consumed
	}
	return units
}

// v8MaxDepth cap rekursi parser: sejajar batas nesting
// encoding/json (10.000). Tanpa cap, body sah cap 256 KiB berisi
// '[' berulang membuat value/array rekursi ~262 ribu tingkat dan
// meledakkan stack. Di atas cap pesan cadangan yang sama seperti
// nesting sah >10.000 yang ditolak decoder Go (batas paritas
// tercatat), bukan pesan V8.
const v8MaxDepth = 10000

type v8Parser struct {
	s     []uint16
	pos   int
	depth int
}

func v8JSONError(units []uint16) []uint16 {
	// V8: tiga literal ini utuh tanpa spasi pesannya khusus.
	for _, word := range []string{"NaN", "Infinity", "undefined"} {
		if equalUnits(units, word) {
			return asciiUnits(fmt.Sprintf("%q is not valid JSON", word))
		}
	}
	p := &v8Parser{s: units}
	if message := p.value(); message != nil {
		return message
	}
	p.ws()
	if p.pos < len(p.s) {
		return p.atPosition("Unexpected non-whitespace character after JSON", p.pos)
	}
	// Sah menurut V8 tetapi ditolak decoder Go (mis. nesting >10000):
	// pemanggil tetap 500; pesan cadangan ini batas tercatat.
	return asciiUnits("Unexpected end of JSON input")
}

func equalUnits(units []uint16, word string) bool {
	if len(units) != len(word) {
		return false
	}
	for i := 0; i < len(word); i++ {
		if units[i] != uint16(word[i]) {
			return false
		}
	}
	return true
}

func asciiUnits(s string) []uint16 {
	units := make([]uint16, len(s))
	for i := 0; i < len(s); i++ {
		units[i] = uint16(s[i])
	}
	return units
}

func (p *v8Parser) atPosition(prefix string, pos int) []uint16 {
	line := 1
	column := pos + 1
	for i := 0; i < pos && i < len(p.s); i++ {
		if p.s[i] == '\n' {
			line++
			column = pos - i
		}
	}
	return asciiUnits(fmt.Sprintf(
		"%s at position %d (line %d column %d)",
		prefix, pos, line, column))
}

func (p *v8Parser) unexpectedToken(pos int) []uint16 {
	start, end := 0, len(p.s)
	if len(p.s) > 20 {
		start = pos - 10
		if start < 0 {
			start = 0
		}
		end = pos + 10
		if end > len(p.s) {
			end = len(p.s)
		}
	}
	var message []uint16
	message = append(message, asciiUnits("Unexpected token '")...)
	message = append(message, p.s[pos])
	message = append(message, asciiUnits("', ")...)
	if len(p.s) > 20 && pos >= 10 {
		message = append(message, asciiUnits("...")...)
	}
	message = append(message, '"')
	message = append(message, p.s[start:end]...)
	message = append(message, '"')
	if end < len(p.s) {
		message = append(message, asciiUnits("...")...)
	}
	message = append(message, asciiUnits(" is not valid JSON")...)
	return message
}

func (p *v8Parser) ws() {
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func isDigit(u uint16) bool { return u >= '0' && u <= '9' }

// value mem-parse satu nilai; nil berarti sah, selain itu pesan galat.
func (p *v8Parser) value() []uint16 {
	p.ws()
	if p.pos >= len(p.s) {
		return asciiUnits("Unexpected end of JSON input")
	}
	switch c := p.s[p.pos]; {
	case c == '{':
		if p.depth >= v8MaxDepth {
			return asciiUnits("Unexpected end of JSON input")
		}
		p.depth++
		message := p.object()
		p.depth--
		return message
	case c == '[':
		if p.depth >= v8MaxDepth {
			return asciiUnits("Unexpected end of JSON input")
		}
		p.depth++
		message := p.array()
		p.depth--
		return message
	case c == '"':
		return p.str()
	case c == 't':
		return p.keyword("true")
	case c == 'f':
		return p.keyword("false")
	case c == 'n':
		return p.keyword("null")
	case c == '-' || isDigit(c):
		return p.number()
	default:
		return p.unexpectedToken(p.pos)
	}
}

func (p *v8Parser) keyword(word string) []uint16 {
	for i := 0; i < len(word); i++ {
		if p.pos+i >= len(p.s) {
			return asciiUnits("Unexpected end of JSON input")
		}
		if p.s[p.pos+i] != uint16(word[i]) {
			// V8 mengklasifikasi karakter penyela keyword.
			switch c := p.s[p.pos+i]; {
			case isDigit(c) || c == '-':
				return p.atPosition("Unexpected number in JSON", p.pos+i)
			case c == '"':
				return p.atPosition("Unexpected string in JSON", p.pos+i)
			default:
				return p.unexpectedToken(p.pos + i)
			}
		}
	}
	p.pos += len(word)
	return nil
}

func (p *v8Parser) number() []uint16 {
	if p.s[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.s) || !isDigit(p.s[p.pos]) {
			return p.atPosition("No number after minus sign in JSON", p.pos)
		}
	}
	if p.s[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.s) && isDigit(p.s[p.pos]) {
			return p.atPosition("Unexpected number in JSON", p.pos)
		}
	} else {
		for p.pos < len(p.s) && isDigit(p.s[p.pos]) {
			p.pos++
		}
	}
	if p.pos < len(p.s) && p.s[p.pos] == '.' {
		p.pos++
		if p.pos >= len(p.s) || !isDigit(p.s[p.pos]) {
			return p.atPosition("Unterminated fractional number in JSON", p.pos)
		}
		for p.pos < len(p.s) && isDigit(p.s[p.pos]) {
			p.pos++
		}
	}
	if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.s) || !isDigit(p.s[p.pos]) {
			return p.atPosition("Exponent part is missing a number in JSON", p.pos)
		}
		for p.pos < len(p.s) && isDigit(p.s[p.pos]) {
			p.pos++
		}
	}
	return nil
}

func (p *v8Parser) str() []uint16 {
	p.pos++ // kutip buka
	for {
		if p.pos >= len(p.s) {
			return p.atPosition("Unterminated string in JSON", p.pos)
		}
		switch c := p.s[p.pos]; {
		case c == '"':
			p.pos++
			return nil
		case c == '\\':
			p.pos++
			if p.pos >= len(p.s) {
				return asciiUnits("Unexpected end of JSON input")
			}
			switch esc := p.s[p.pos]; esc {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				p.pos++
			case 'u':
				for k := 1; k <= 4; k++ {
					if p.pos+k >= len(p.s) || !isHexDigit(p.s[p.pos+k]) {
						return p.atPosition("Bad Unicode escape in JSON", p.pos+k)
					}
				}
				p.pos += 5
			default:
				if esc > 0xff {
					return p.unexpectedToken(p.pos)
				}
				return p.atPosition("Bad escaped character in JSON", p.pos)
			}
		case c < 0x20:
			return p.atPosition("Bad control character in string literal in JSON", p.pos)
		default:
			p.pos++
		}
	}
}

func isHexDigit(u uint16) bool {
	return isDigit(u) || (u >= 'a' && u <= 'f') || (u >= 'A' && u <= 'F')
}

func (p *v8Parser) object() []uint16 {
	p.pos++ // '{'
	p.ws()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		return nil
	}
	afterComma := false
	for {
		if p.pos >= len(p.s) || p.s[p.pos] != '"' {
			if afterComma {
				return p.atPosition("Expected double-quoted property name in JSON", p.pos)
			}
			return p.atPosition("Expected property name or '}' in JSON", p.pos)
		}
		if message := p.str(); message != nil {
			return message
		}
		p.ws()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return p.atPosition("Expected ':' after property name in JSON", p.pos)
		}
		p.pos++
		if message := p.value(); message != nil {
			return message
		}
		p.ws()
		if p.pos >= len(p.s) || (p.s[p.pos] != ',' && p.s[p.pos] != '}') {
			return p.atPosition("Expected ',' or '}' after property value in JSON", p.pos)
		}
		if p.s[p.pos] == '}' {
			p.pos++
			return nil
		}
		p.pos++
		p.ws()
		afterComma = true
	}
}

func (p *v8Parser) array() []uint16 {
	p.pos++ // '['
	p.ws()
	if p.pos < len(p.s) && p.s[p.pos] == ']' {
		p.pos++
		return nil
	}
	for {
		if message := p.value(); message != nil {
			return message
		}
		p.ws()
		if p.pos >= len(p.s) || (p.s[p.pos] != ',' && p.s[p.pos] != ']') {
			return p.atPosition("Expected ',' or ']' after array element in JSON", p.pos)
		}
		if p.s[p.pos] == ']' {
			p.pos++
			return nil
		}
		p.pos++
	}
}

// writeJSONStringUnits meniru JSON.stringify untuk string unit UTF-16:
// escape minimal, lone surrogate \udXXX, sisanya literal.
func writeJSONStringUnits(b *strings.Builder, units []uint16) {
	b.WriteByte('"')
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u == '"':
			b.WriteString(`\"`)
		case u == '\\':
			b.WriteString(`\\`)
		case u == '\b':
			b.WriteString(`\b`)
		case u == '\f':
			b.WriteString(`\f`)
		case u == '\n':
			b.WriteString(`\n`)
		case u == '\r':
			b.WriteString(`\r`)
		case u == '\t':
			b.WriteString(`\t`)
		case u < 0x20:
			fmt.Fprintf(b, `\u%04x`, u)
		case u >= 0xd800 && u <= 0xdbff:
			if i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff {
				b.WriteRune(utf16.DecodeRune(rune(u), rune(units[i+1])))
				i++
			} else {
				fmt.Fprintf(b, `\u%04x`, u)
			}
		case u >= 0xdc00 && u <= 0xdfff:
			fmt.Fprintf(b, `\u%04x`, u)
		default:
			b.WriteRune(rune(u))
		}
	}
	b.WriteByte('"')
}
