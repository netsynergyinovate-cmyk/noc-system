package lite

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"time"
)

// Klien MongoDB paling kecil untuk SATU bacaan read-only GenieACS standby:
// hello + aggregate count/max(_lastInform) di koleksi devices. Sengaja
// tanpa driver resmi (binary Lite tetap kecil, nol dependensi baru) dan
// perintahnya hardcoded — tidak ada jalur tulis apa pun dari sini.
// Protokol OP_MSG (opcode 2013) + BSON seperlunya.

type bsonDoc []bsonElem

// bsonArray ter-encode sebagai array BSON (0x04), bukan dokumen (0x03);
// server menolak pipeline aggregate yang berbentuk dokumen.
type bsonArray []bsonDoc

type bsonElem struct {
	key string
	val any // string | int32 | int64 | float64 | bool | nil | bsonDoc | time.Time
}

func encodeBSON(doc bsonDoc) []byte {
	var body bytes.Buffer
	for _, e := range doc {
		switch v := e.val.(type) {
		case float64:
			body.WriteByte(0x01)
			writeCString(&body, e.key)
			var b [8]byte
			binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
			body.Write(b[:])
		case string:
			body.WriteByte(0x02)
			writeCString(&body, e.key)
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], uint32(len(v)+1))
			body.Write(b[:])
			body.WriteString(v)
			body.WriteByte(0)
		case bsonDoc:
			body.WriteByte(0x03)
			writeCString(&body, e.key)
			body.Write(encodeBSON(v))
		case bsonArray:
			body.WriteByte(0x04)
			writeCString(&body, e.key)
			arr := make(bsonDoc, len(v))
			for i, elem := range v {
				arr[i] = bsonElem{key: fmt.Sprint(i), val: elem}
			}
			body.Write(encodeBSON(arr))
		case bool:
			body.WriteByte(0x08)
			writeCString(&body, e.key)
			if v {
				body.WriteByte(1)
			} else {
				body.WriteByte(0)
			}
		case time.Time:
			body.WriteByte(0x09)
			writeCString(&body, e.key)
			var b [8]byte
			binary.LittleEndian.PutUint64(b[:], uint64(v.UnixMilli()))
			body.Write(b[:])
		case nil:
			body.WriteByte(0x0A)
			writeCString(&body, e.key)
		case int32:
			body.WriteByte(0x10)
			writeCString(&body, e.key)
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], uint32(v))
			body.Write(b[:])
		case int64:
			body.WriteByte(0x12)
			writeCString(&body, e.key)
			var b [8]byte
			binary.LittleEndian.PutUint64(b[:], uint64(v))
			body.Write(b[:])
		}
	}
	out := make([]byte, 4, body.Len()+5)
	binary.LittleEndian.PutUint32(out, uint32(body.Len()+5))
	out = append(out, body.Bytes()...)
	out = append(out, 0)
	return out
}

func writeCString(buf *bytes.Buffer, s string) {
	buf.WriteString(s)
	buf.WriteByte(0)
}

// decodeBSON membaca dokumen BSON menjadi map; tipe tak dikenal dilewati
// dengan error supaya respons aneh tidak ditafsir sembarangan.
func decodeBSON(data []byte) (map[string]any, error) {
	if len(data) < 5 {
		return nil, errors.New("dokumen BSON terlalu pendek")
	}
	n := int(binary.LittleEndian.Uint32(data))
	if n < 5 || n > len(data) {
		return nil, fmt.Errorf("panjang BSON tidak masuk akal: %d", n)
	}
	out := map[string]any{}
	pos := 4
	for pos < n-1 {
		typ := data[pos]
		pos++
		end := bytes.IndexByte(data[pos:n], 0)
		if end < 0 {
			return nil, errors.New("kunci BSON tanpa terminator")
		}
		key := string(data[pos : pos+end])
		pos += end + 1
		var val any
		var err error
		val, pos, err = decodeBSONValue(typ, data, pos, n)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	return out, nil
}

func decodeBSONValue(typ byte, data []byte, pos, limit int) (any, int, error) {
	need := func(k int) error {
		if pos+k > limit {
			return errors.New("nilai BSON terpotong")
		}
		return nil
	}
	switch typ {
	case 0x01: // double
		if err := need(8); err != nil {
			return nil, pos, err
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(data[pos:])), pos + 8, nil
	case 0x02, 0x0D: // string, javascript
		if err := need(4); err != nil {
			return nil, pos, err
		}
		l := int(binary.LittleEndian.Uint32(data[pos:]))
		if l < 1 || pos+4+l > limit {
			return nil, pos, errors.New("panjang string BSON tidak masuk akal")
		}
		return string(data[pos+4 : pos+4+l-1]), pos + 4 + l, nil
	case 0x03, 0x04: // document, array (kunci "0","1",...)
		if err := need(4); err != nil {
			return nil, pos, err
		}
		l := int(binary.LittleEndian.Uint32(data[pos:]))
		if l < 5 || pos+l > limit {
			return nil, pos, errors.New("panjang subdokumen BSON tidak masuk akal")
		}
		sub, err := decodeBSON(data[pos : pos+l])
		return sub, pos + l, err
	case 0x05: // binary
		if err := need(5); err != nil {
			return nil, pos, err
		}
		l := int(binary.LittleEndian.Uint32(data[pos:]))
		if l < 0 || pos+5+l > limit {
			return nil, pos, errors.New("panjang binary BSON tidak masuk akal")
		}
		return data[pos+5 : pos+5+l], pos + 5 + l, nil
	case 0x07: // ObjectId
		if err := need(12); err != nil {
			return nil, pos, err
		}
		return data[pos : pos+12], pos + 12, nil
	case 0x08: // bool
		if err := need(1); err != nil {
			return nil, pos, err
		}
		return data[pos] != 0, pos + 1, nil
	case 0x09: // datetime
		if err := need(8); err != nil {
			return nil, pos, err
		}
		ms := int64(binary.LittleEndian.Uint64(data[pos:]))
		return time.UnixMilli(ms).UTC(), pos + 8, nil
	case 0x0A: // null
		return nil, pos, nil
	case 0x10: // int32
		if err := need(4); err != nil {
			return nil, pos, err
		}
		return int32(binary.LittleEndian.Uint32(data[pos:])), pos + 4, nil
	case 0x11, 0x12: // timestamp, int64
		if err := need(8); err != nil {
			return nil, pos, err
		}
		return int64(binary.LittleEndian.Uint64(data[pos:])), pos + 8, nil
	case 0x13: // decimal128
		if err := need(16); err != nil {
			return nil, pos, err
		}
		return nil, pos + 16, nil
	default:
		return nil, pos, fmt.Errorf("tipe BSON 0x%02x tidak didukung klien Lite", typ)
	}
}

// mongoCommand mengirim satu OP_MSG dan membaca balasannya.
func mongoCommand(conn net.Conn, requestID int32, doc bsonDoc) (map[string]any, error) {
	body := encodeBSON(doc)
	msg := make([]byte, 16, 16+4+1+len(body))
	binary.LittleEndian.PutUint32(msg[0:], uint32(16+4+1+len(body)))
	binary.LittleEndian.PutUint32(msg[4:], uint32(requestID))
	binary.LittleEndian.PutUint32(msg[8:], 0)
	binary.LittleEndian.PutUint32(msg[12:], 2013) // OP_MSG
	msg = append(msg, 0, 0, 0, 0)                 // flagBits
	msg = append(msg, 0)                          // section kind 0
	msg = append(msg, body...)
	if _, err := conn.Write(msg); err != nil {
		return nil, err
	}
	header := make([]byte, 16)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, err
	}
	total := int(binary.LittleEndian.Uint32(header))
	if total < 21 || total > 16<<20 {
		return nil, fmt.Errorf("panjang balasan Mongo tidak masuk akal: %d", total)
	}
	rest := make([]byte, total-16)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return nil, err
	}
	// rest = flagBits(4) + section kind(1) + BSON
	if rest[4] != 0 {
		return nil, fmt.Errorf("section balasan Mongo kind %d tidak didukung", rest[4])
	}
	return decodeBSON(rest[5:])
}

func bsonNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// readGenieACSMongo membaca jumlah device + inform terakhir dari Mongo
// standby GenieACS. Hanya hello + aggregate; tidak menyentuh inform.
func readGenieACSMongo(ctx context.Context, addr string) (*GenieACS, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	hello, err := mongoCommand(conn, 1, bsonDoc{
		{"hello", int32(1)},
		{"$db", "admin"},
	})
	if err != nil {
		return nil, fmt.Errorf("hello Mongo: %w", err)
	}
	if ok, _ := bsonNumber(hello["ok"]); ok != 1 {
		return nil, errors.New("hello Mongo ditolak server")
	}
	resp, err := mongoCommand(conn, 2, bsonDoc{
		{"aggregate", "devices"},
		{"pipeline", bsonArray{
			{{"$group", bsonDoc{
				{"_id", nil},
				{"n", bsonDoc{{"$sum", int32(1)}}},
				{"last", bsonDoc{{"$max", "$_lastInform"}}},
			}}},
		}},
		{"cursor", bsonDoc{}},
		{"$db", "genieacs"},
	})
	if err != nil {
		return nil, fmt.Errorf("aggregate devices Mongo: %w", err)
	}
	if ok, _ := bsonNumber(resp["ok"]); ok != 1 {
		return nil, fmt.Errorf("aggregate devices Mongo ditolak server: %v", resp["errmsg"])
	}
	g := &GenieACS{Source: "Mongo standby BACKUP"}
	cursor, _ := resp["cursor"].(map[string]any)
	batch, _ := cursor["firstBatch"].(map[string]any)
	first, _ := batch["0"].(map[string]any)
	if first == nil {
		// Koleksi kosong: nol device adalah fakta, bukan karangan.
		zero := 0
		g.DeviceCount = &zero
		return g, nil
	}
	if n, ok := bsonNumber(first["n"]); ok {
		count := int(n)
		g.DeviceCount = &count
	}
	if last, ok := first["last"].(time.Time); ok {
		g.LastInformAt = &last
	}
	return g, nil
}
