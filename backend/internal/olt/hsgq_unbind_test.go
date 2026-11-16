package olt

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// scriptedCLI meniru sesi OLT yang keadaannya berubah: sesudah "no bind-onu" slot hilang dari "show onu-info all".
type scriptedCLI struct {
	seen     []string
	before   string // keluaran show onu-info all sebelum hapus
	after    string // ... sesudah "no bind-onu" diterima
	unbound  bool
	replies  map[string]string
	saveResp string
}

func (s *scriptedCLI) run(_ context.Context, cmd string) (string, error) {
	s.seen = append(s.seen, cmd)
	switch {
	case cmd == "show onu-info all":
		if s.unbound {
			return s.after, nil
		}
		return s.before, nil
	case cmd == "save":
		return s.saveResp, nil
	case strings.HasPrefix(cmd, "no bind-onu"):
		out := s.replies[cmd]
		if !cliRejected(out) {
			s.unbound = true
		}
		return out, nil
	}
	return s.replies[cmd], nil
}

func (s *scriptedCLI) Close() error { return nil }

const (
	infoWith28 = "-----\r\n PON/ONU  Mac  Status Auth Cfg Reg-time ONU-Name ONU-Desc\r\n-----\r\n" +
		" 2/8     c0:51:5c:18:47:93 Offline   TRUE  TRUE  2026/10/01 09:00:00      1717-PPPoE C NO-DESCRIPTI\r\n" +
		" 2/17    98:c7:a4:00:00:01 Online    TRUE  TRUE  2026/11/10 10:00:00      1717-PPPoE C NO-DESCRIPTI\r\n"
	infoWithout28 = "-----\r\n PON/ONU  Mac  Status Auth Cfg Reg-time ONU-Name ONU-Desc\r\n-----\r\n" +
		" 2/17    98:c7:a4:00:00:01 Online    TRUE  TRUE  2026/11/10 10:00:00      1717-PPPoE C NO-DESCRIPTI\r\n"
	saveOK = " Configuration saved successfully\r\n"
)

func unbindDriver(s *scriptedCLI) *hsgqTelnetDriver {
	return &hsgqTelnetDriver{open: func(context.Context) (cliConn, error) { return s, nil }}
}

func TestUnbindOnuChecksMacDeletesSavesAndVerifies(t *testing.T) {
	s := &scriptedCLI{before: infoWith28, after: infoWithout28, saveResp: saveOK}
	if err := unbindDriver(s).UnbindOnu(context.Background(), OnuRef{Pon: 2, Onu: 8}, "C0:51:5C:18:47:93"); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	want := []string{"show onu-info all", "interface epon 2", "no bind-onu onu-id 8", "end", "configure", "show onu-info all", "save", "end"}
	if !reflect.DeepEqual(s.seen, want) {
		t.Fatalf("perintah = %v, want %v", s.seen, want)
	}
	for _, c := range s.seen {
		if strings.Contains(c, " all") && strings.HasPrefix(c, "no ") {
			t.Fatalf("'no bind-onu all' tidak boleh pernah dikirim: %q", c)
		}
	}
}

func TestUnbindOnuRefusesWithoutTouchingConfig(t *testing.T) {
	cases := []struct {
		name string
		ref  OnuRef
		mac  string
		want error
	}{
		{"slot berisi MAC lain", OnuRef{2, 8}, "11:22:33:44:55:66", ErrUnbindMismatch},
		{"ONU online", OnuRef{2, 17}, "98:C7:A4:00:00:01", ErrUnbindOnline},
		{"slot kosong", OnuRef{2, 9}, "C0:51:5C:18:47:93", ErrOnuNotBound},
	}
	for _, tc := range cases {
		s := &scriptedCLI{before: infoWith28, saveResp: saveOK}
		err := unbindDriver(s).UnbindOnu(context.Background(), tc.ref, tc.mac)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
		for _, c := range s.seen {
			if c != "show onu-info all" && c != "end" {
				t.Fatalf("%s: perintah tulis terkirim: %v", tc.name, s.seen)
			}
		}
	}
}

func TestUnbindOnuRejectsBadInputBeforeOpeningSession(t *testing.T) {
	opened := false
	d := &hsgqTelnetDriver{open: func(context.Context) (cliConn, error) { opened = true; return nil, errors.New("x") }}
	for _, tc := range []struct {
		ref OnuRef
		mac string
	}{{OnuRef{0, 1}, "C0:51:5C:18:47:93"}, {OnuRef{1, 65}, "C0:51:5C:18:47:93"}, {OnuRef{1, 1}, ""}, {OnuRef{1, 1}, "all"}} {
		if err := d.UnbindOnu(context.Background(), tc.ref, tc.mac); err == nil {
			t.Fatalf("%+v %q harus ditolak", tc.ref, tc.mac)
		}
	}
	if opened {
		t.Fatal("sesi OLT tidak boleh dibuka untuk input tak sah")
	}
}

func TestUnbindOnuUnreadableTableIsAnErrorNotGone(t *testing.T) {
	s := &scriptedCLI{before: "garbage\r\n"}
	err := unbindDriver(s).UnbindOnu(context.Background(), OnuRef{2, 8}, "C0:51:5C:18:47:93")
	if err == nil || errors.Is(err, ErrOnuNotBound) {
		t.Fatalf("err = %v, want galat baca (bukan ErrOnuNotBound)", err)
	}
}

func TestUnbindOnuMapsRejectionStillBoundAndUnsaved(t *testing.T) {
	ref, mac := OnuRef{2, 8}, "C0:51:5C:18:47:93"

	rej := &scriptedCLI{before: infoWith28, replies: map[string]string{"no bind-onu onu-id 8": "  Error, ONU is not exist\r\n"}}
	if err := unbindDriver(rej).UnbindOnu(context.Background(), ref, mac); !errors.Is(err, ErrUnbindRejected) {
		t.Fatalf("ditolak: err = %v", err)
	}
	for _, c := range rej.seen {
		if c == "save" {
			t.Fatal("save tidak boleh dikirim sesudah penolakan")
		}
	}

	still := &scriptedCLI{before: infoWith28, after: infoWith28, saveResp: saveOK}
	if err := unbindDriver(still).UnbindOnu(context.Background(), ref, mac); !errors.Is(err, ErrUnbindRejected) {
		t.Fatalf("masih terikat: err = %v", err)
	}

	unsaved := &scriptedCLI{before: infoWith28, after: infoWithout28, saveResp: "  Error, flash busy\r\n"}
	if err := unbindDriver(unsaved).UnbindOnu(context.Background(), ref, mac); !errors.Is(err, ErrUnbindNotSaved) {
		t.Fatalf("tidak tersimpan: err = %v", err)
	}
}

// Lewat telnet sungguhan (OLT palsu): perintah sampai ke perangkat apa adanya.
func TestUnbindOnuOverTelnetSendsFixedTemplate(t *testing.T) {
	f := startFakeOlt(t, "NOCApp", "pw", map[string]string{"show onu-info all": infoWith28, "interface epon 2": "", "no bind-onu onu-id 8": ""})
	d := newTestDriver(t, f, "pw")
	// Tabel palsu statis: binding tetap terlihat sesudah hapus, jadi hasilnya ErrUnbindRejected (tidak disimpan).
	err := UnbindOne(context.Background(), d, OnuRef{2, 8}, "c0:51:5c:18:47:93")
	if !errors.Is(err, ErrUnbindRejected) {
		t.Fatalf("err = %v, want ErrUnbindRejected", err)
	}
	want := []string{"enable", "configure", "show onu-info all", "interface epon 2", "no bind-onu onu-id 8", "end", "configure", "show onu-info all", "end"}
	if got := f.commands(); !reflect.DeepEqual(got, want) {
		t.Fatalf("perintah = %v, want %v", got, want)
	}
}
