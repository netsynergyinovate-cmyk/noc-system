package olt

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func descDriver(t *testing.T, replies map[string]string) (*fakeOlt, OnuDescriber) {
	t.Helper()
	f := startFakeOlt(t, "NOCApp", "pw", replies)
	d := newTestDriver(t, f, "pw")
	r, ok := d.(OnuDescriber)
	if !ok {
		t.Fatalf("driver %q tidak mengimplementasikan OnuDescriber", d.Name())
	}
	return f, r
}

func TestSanitizeDescription(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`BUDI" ` + "\r\nreboot", "BUDI reboot"},
		{`a\b`, "ab"},
		{"Ctrl\x00\x1fChars", "CtrlChars"},
		{"   Multiple    Spaces   ", "Multiple Spaces"},
		{"Valid-Name_01.Ok", "Valid-Name_01.Ok"},
		{"ThisNameIsWayTooLongAndExceedsThirtyTwoCharsLimit", "ThisNameIsWayTooLongAndExceedsTh"},
		{"!@#$%^&*()", ""},
	}
	for _, tt := range tests {
		got := SanitizeDescription(tt.input)
		if got != tt.want {
			t.Errorf("SanitizeDescription(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

const savedOK = " Configuration saved successfully\r\n"

func TestSetOnuDescriptionSendsOnlyFixedTemplateAndSaves(t *testing.T) {
	f, r := descDriver(t, map[string]string{
		"interface onu 1/3":        "",
		`name "1396-BUDI SANTOSO"`: "",
		"save":                     savedOK,
	})
	clean, err := r.SetOnuDescription(context.Background(), OnuRef{Pon: 1, Onu: 3}, `1396-BUDI" SANTOSO`)
	if err != nil {
		t.Fatalf("set name: %v", err)
	}
	if clean != "1396-BUDI SANTOSO" {
		t.Errorf("clean = %q, want '1396-BUDI SANTOSO'", clean)
	}
	want := []string{"enable", "configure", "interface onu 1/3", `name "1396-BUDI SANTOSO"`, "end", "configure", "save", "end"}
	if got := f.commands(); !reflect.DeepEqual(got, want) {
		t.Fatalf("perintah = %v, want %v", got, want)
	}
	for _, c := range f.commands() {
		if strings.ContainsAny(c, "\r\n") {
			t.Fatalf("perintah memuat newline: %q", c)
		}
		if strings.HasPrefix(c, "name ") && strings.Count(c, `"`) != 2 {
			t.Fatalf("perintah harus punya persis 2 tanda kutip: %q", c)
		}
	}
}

func TestSetOnuNamesOneSessionOneSave(t *testing.T) {
	f := startFakeOlt(t, "NOCApp", "pw", map[string]string{
		"interface onu 1/3":    "",
		`name "1103-ALDI"`:     "",
		"interface onu 2/4":    "",
		`name "1101-JENDRIKO"`: "  Error, ONU does not exist\r\n",
		"interface onu 5/1":    "",
		`name "1121-RATIMIN"`:  "",
		"save":                 savedOK,
	})
	n := newTestDriver(t, f, "pw").(OnuNamer)
	res, err := n.SetOnuNames(context.Background(), []OnuName{
		{OnuRef{1, 3}, "1103-ALDI"},
		{OnuRef{2, 4}, "1101-JENDRIKO"},
		{OnuRef{9, 1}, "LUAR RENTANG"},
		{OnuRef{5, 1}, "1121-RATIMIN"},
	})
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if res[0].Err != nil || res[3].Err != nil {
		t.Fatalf("1/3 dan 5/1 harus sukses: %+v", res)
	}
	if !errors.Is(res[1].Err, ErrDescriptionRejected) || res[2].Err == nil {
		t.Fatalf("2/4 ditolak OLT dan 9/1 tak sah: %+v", res)
	}
	logins, saves := 0, 0
	for _, c := range f.commands() {
		switch c {
		case "enable":
			logins++
		case "save":
			saves++
		}
	}
	if logins != 1 || saves != 1 {
		t.Fatalf("harus 1 sesi dan 1 save, dapat %d sesi %d save: %v", logins, saves, f.commands())
	}
}

func TestSetOnuNamesSkipsSaveWhenNothingChanged(t *testing.T) {
	f := startFakeOlt(t, "NOCApp", "pw", map[string]string{
		"interface onu 1/2": "",
		`name "X1"`:         "  Error, ONU does not exist\r\n",
	})
	n := newTestDriver(t, f, "pw").(OnuNamer)
	if _, err := n.SetOnuNames(context.Background(), []OnuName{{OnuRef{1, 2}, "X1"}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.commands() {
		if c == "save" {
			t.Fatal("tidak ada perubahan, save tidak boleh dikirim")
		}
	}
}

func TestSetOnuNamesReportsUnconfirmedSave(t *testing.T) {
	f := startFakeOlt(t, "NOCApp", "pw", map[string]string{
		"interface onu 1/2": "",
		`name "X1"`:         "",
		"save":              "  Error, flash busy\r\n",
	})
	n := newTestDriver(t, f, "pw").(OnuNamer)
	res, err := n.SetOnuNames(context.Background(), []OnuName{{OnuRef{1, 2}, "X1"}})
	if !errors.Is(err, ErrSaveFailed) {
		t.Fatalf("err = %v, want ErrSaveFailed", err)
	}
	if res[0].Err != nil {
		t.Fatalf("nama tetap diterima OLT: %v", res[0].Err)
	}
}

func TestSetOnuDescriptionRejectsOutOfRangeAndEmpty(t *testing.T) {
	f, r := descDriver(t, nil)
	for _, ref := range []OnuRef{{0, 1}, {1, 0}, {9, 1}, {1, 65}, {-1, 5}} {
		if _, err := r.SetOnuDescription(context.Background(), ref, "BUDI"); err == nil {
			t.Fatalf("ref %+v harus ditolak", ref)
		}
	}
	if _, err := r.SetOnuDescription(context.Background(), OnuRef{Pon: 1, Onu: 1}, "!@#$%^"); err == nil {
		t.Fatal("nama simbolik kosong harus ditolak")
	}
	if n := len(f.commands()); n != 0 {
		t.Fatalf("OLT tidak boleh disentuh untuk nomor tak sah, tapi menerima %v", f.commands())
	}
}

func TestSetOnuDescriptionMapsCliRejection(t *testing.T) {
	_, r := descDriver(t, map[string]string{
		"interface onu 1/2": "",
		`name "TEST-ONU"`:   "  Error, ONU does not exist\r\n",
	})
	_, err := r.SetOnuDescription(context.Background(), OnuRef{Pon: 1, Onu: 2}, "TEST-ONU")
	if !errors.Is(err, ErrDescriptionRejected) {
		t.Fatalf("err = %v, want ErrDescriptionRejected", err)
	}
}
