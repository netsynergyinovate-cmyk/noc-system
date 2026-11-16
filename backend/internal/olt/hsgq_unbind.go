package olt

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var reMAC = regexp.MustCompile(`^` + macPattern + `$`)

// Hapus binding SATU ONU basi (mati lama / sudah diganti modem baru) dari OLT HSGQ. Dipicu HANYA oleh
// operator per ONU lewat POST /api/v1/olts/{oltId}/onus/{pon}/{onu}/unbind; polling tidak pernah memanggilnya.
//
// Sintaks dari bantuan "?" di node "interface epon <pon>" HSGQ-XE08: "no bind-onu" dengan opsi
// all | mac | onu-id <1-64>. Yang dipakai HANYA "no bind-onu onu-id <N>" (tidak pernah "all"), dirakit dari dua
// bilangan bulat yang sudah dicek rentangnya. Sebelum menghapus, slot dibaca ulang dari OLT dalam sesi yang sama:
// MAC harus sama dengan yang diharapkan aplikasi dan ONU harus tidak online (slot bisa sudah dipakai ONU lain).
// Sesudahnya konfigurasi disimpan ("save") dan slot dibaca lagi untuk memastikan binding benar-benar hilang.

var (
	// ErrUnbindRejected: OLT menolak "no bind-onu", atau binding masih ada sesudahnya.
	ErrUnbindRejected = errors.New("OLT menolak penghapusan binding ONU")
	// ErrUnbindMismatch: slot di OLT berisi MAC lain dari yang diharapkan; tidak ada yang dihapus.
	ErrUnbindMismatch = errors.New("MAC ONU di OLT berbeda dari yang diharapkan")
	// ErrUnbindOnline: ONU sedang online; tidak ada yang dihapus.
	ErrUnbindOnline = errors.New("ONU sedang online")
	// ErrOnuNotBound: slot sudah kosong di OLT; tidak ada yang perlu dihapus.
	ErrOnuNotBound = errors.New("ONU sudah tidak terdaftar di OLT")
	// ErrUnbindNotSaved: binding sudah hilang di running-config tetapi OLT tidak mengonfirmasi "save";
	// bila OLT mati sebelum disimpan, binding kembali.
	ErrUnbindNotSaved = errors.New("OLT tidak mengonfirmasi penyimpanan konfigurasi")
)

// OnuUnbinder diimplementasikan driver yang bisa menghapus binding satu ONU di OLT.
type OnuUnbinder interface {
	UnbindOnu(ctx context.Context, ref OnuRef, mac string) error
}

// unbindCommands adalah satu-satunya tempat perintah hapus dirakit.
func unbindCommands(ref OnuRef) ([]string, error) {
	if !validRef(ref) {
		return nil, fmt.Errorf("nomor PON/ONU %d/%d di luar rentang OLT", ref.Pon, ref.Onu)
	}
	return []string{
		fmt.Sprintf("interface epon %d", ref.Pon),
		fmt.Sprintf("no bind-onu onu-id %d", ref.Onu),
	}, nil
}

// boundOnu membaca slot ref dari "show onu-info all". found=false berarti slot kosong; tabel yang tidak terbaca
// sama sekali adalah galat (bukan "kosong"), supaya keluaran rusak tidak dikira binding sudah hilang.
func boundOnu(ctx context.Context, c cliConn, ref OnuRef) (cliOnu, bool, error) {
	out, err := c.run(ctx, "show onu-info all")
	if err != nil {
		return cliOnu{}, false, fmt.Errorf("show onu-info all: %w", err)
	}
	rows := parseOnuInfo(out)
	if len(rows) == 0 {
		return cliOnu{}, false, errors.New("show onu-info all: tabel ONU tidak terbaca")
	}
	for _, r := range rows {
		if r.Pon == ref.Pon && r.Onu == ref.Onu {
			return r, true, nil
		}
	}
	return cliOnu{}, false, nil
}

func (d *hsgqTelnetDriver) UnbindOnu(ctx context.Context, ref OnuRef, mac string) error {
	cmds, err := unbindCommands(ref)
	if err != nil {
		return err
	}
	want := normalizeMAC(mac)
	if !reMAC.MatchString(want) {
		return fmt.Errorf("MAC %q tidak sah", mac)
	}
	if d.isClosed() {
		return errors.New("olt/hsgq-telnet: driver sudah ditutup")
	}
	c, err := d.open(ctx)
	if err != nil {
		return err
	}
	defer closeSession(ctx, c)

	cur, found, err := boundOnu(ctx, c, ref)
	switch {
	case err != nil:
		return err
	case !found:
		return ErrOnuNotBound
	case cur.MAC != want:
		return fmt.Errorf("%w: slot %d/%d berisi %s", ErrUnbindMismatch, ref.Pon, ref.Onu, cur.MAC)
	case cur.Status == "online":
		return ErrUnbindOnline
	}

	var failed error
	for _, cmd := range cmds {
		out, err := c.run(ctx, cmd)
		if err != nil {
			return fmt.Errorf("perintah %q: %w", cmd, err)
		}
		if cliRejected(out) {
			failed = fmt.Errorf("%w: %q -> %s", ErrUnbindRejected, cmd, strings.TrimSpace(out))
			break
		}
	}
	// Kembali ke mode config: "save" dan "show onu-info" hanya ada di sana.
	for _, cmd := range []string{"end", "configure"} {
		if _, err := c.run(ctx, cmd); err != nil && failed == nil {
			failed = fmt.Errorf("perintah %q: %w", cmd, err)
		}
	}
	if failed != nil {
		return failed
	}

	cur, found, err = boundOnu(ctx, c, ref)
	if err != nil {
		return err
	}
	if found && cur.MAC == want {
		return fmt.Errorf("%w: binding %d/%d masih ada sesudah perintah", ErrUnbindRejected, ref.Pon, ref.Onu)
	}
	out, err := c.run(ctx, "save")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnbindNotSaved, err)
	}
	if !strings.Contains(strings.ToLower(out), "saved successfully") {
		return fmt.Errorf("%w: %s", ErrUnbindNotSaved, strings.TrimSpace(out))
	}
	return nil
}

// UnbindOne menghapus binding SATU ONU lewat driver. ErrNotSupported bila driver tidak bisa.
func UnbindOne(ctx context.Context, drv Driver, ref OnuRef, mac string) error {
	u, ok := drv.(OnuUnbinder)
	if !ok {
		return fmt.Errorf("driver %q: %w", drv.Name(), ErrNotSupported)
	}
	return u.UnbindOnu(ctx, ref, mac)
}
