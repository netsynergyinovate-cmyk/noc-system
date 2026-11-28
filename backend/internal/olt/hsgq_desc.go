package olt

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrDescriptionRejected: OLT menolak perintah penamaan ONU.
var ErrDescriptionRejected = errors.New("OLT menolak perintah nama ONU")

// ErrInvalidOnuName: nomor PON/ONU di luar rentang atau nama kosong setelah sanitasi; OLT tidak disentuh.
var ErrInvalidOnuName = errors.New("nomor atau nama ONU tidak sah")

// ErrSaveFailed: nama sudah berubah di running-config, tetapi OLT tidak mengonfirmasi
// penyimpanan; perubahan hilang bila OLT mati sebelum disimpan.
var ErrSaveFailed = errors.New("OLT tidak mengonfirmasi penyimpanan konfigurasi")

// OnuDescriber diimplementasikan driver yang bisa menamai satu ONU lewat OLT.
type OnuDescriber interface {
	SetOnuDescription(ctx context.Context, ref OnuRef, desc string) (string, error)
}

// OnuName adalah satu ONU dan nama barunya.
type OnuName struct {
	Ref  OnuRef
	Name string
}

// OnuNameResult: Name berisi nama yang benar-benar dikirim; Err nil berarti OLT menerima.
type OnuNameResult struct {
	Ref  OnuRef
	Name string
	Err  error
}

// OnuNamer menamai banyak ONU dalam SATU sesi telnet lalu menyimpan konfigurasi.
// Galat kembalian (bukan per ONU) = sesi putus atau penyimpanan gagal.
type OnuNamer interface {
	SetOnuNames(ctx context.Context, items []OnuName) ([]OnuNameResult, error)
}

var descCleanRE = regexp.MustCompile(`[^a-zA-Z0-9_\-\. ]`)

// SanitizeDescription membersihkan karakter berbahaya dan membatasi panjang (maks 32 karakter).
// Cermin sanitizeOnuName di src/lib/dashboard/onu-name-sync.ts: keduanya harus sama persis,
// karena aplikasi membandingkan hasilnya dengan nama yang dibaca kembali dari OLT.
func SanitizeDescription(desc string) string {
	s := strings.TrimSpace(desc)
	s = descCleanRE.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 32 {
		s = s[:32]
	}
	return strings.TrimSpace(s)
}

// nameCommands merakit perintah nama ONU (kolom ONU-Name, yang dibaca poller dari
// "show onu-version all"). Diverifikasi pada HSGQ-XE08 produksi 2026-11-16:
//
//	interface onu <pon>/<onu>
//	name "<nama>"
//
// "onu description" di node epon mengisi kolom ONU-Desc yang lain, dan "bind-onu ..."
// ulang ditolak ("ONU ID has been bound"); keduanya tidak dipakai.
func nameCommands(ref OnuRef, name string) (string, []string, error) {
	if !validRef(ref) {
		return "", nil, fmt.Errorf("%w: PON/ONU %d/%d di luar rentang OLT", ErrInvalidOnuName, ref.Pon, ref.Onu)
	}
	clean := SanitizeDescription(name)
	if clean == "" {
		return "", nil, fmt.Errorf("%w: nama kosong", ErrInvalidOnuName)
	}
	return clean, []string{
		fmt.Sprintf("interface onu %d/%d", ref.Pon, ref.Onu),
		fmt.Sprintf("name %q", clean),
	}, nil
}

func (d *hsgqTelnetDriver) SetOnuNames(ctx context.Context, items []OnuName) ([]OnuNameResult, error) {
	if d.isClosed() {
		return nil, errors.New("olt/hsgq-telnet: driver sudah ditutup")
	}
	results := make([]OnuNameResult, len(items))
	cmdsOf := make([][]string, len(items))
	valid := 0
	for i, it := range items {
		results[i].Ref = it.Ref
		results[i].Name, cmdsOf[i], results[i].Err = nameCommands(it.Ref, it.Name)
		if results[i].Err == nil {
			valid++
		}
	}
	if valid == 0 { // nomor/nama tak sah tidak pernah menyentuh OLT
		return results, nil
	}
	c, err := d.open(ctx)
	if err != nil {
		for i := range results {
			if results[i].Err == nil {
				results[i].Err = err
			}
		}
		return results, err
	}
	defer closeSession(ctx, c)

	changed := false
	for i := range items {
		if results[i].Err != nil {
			continue
		}
		for _, cmd := range cmdsOf[i] {
			out, err := c.run(ctx, cmd)
			if err != nil {
				// Sesi tidak bisa dipercaya lagi: sisa ONU ditandai gagal dengan galat yang sama.
				for j := i; j < len(items); j++ {
					if results[j].Err == nil {
						results[j].Err = fmt.Errorf("perintah %q: %w", cmd, err)
					}
				}
				return results, err
			}
			if cliRejected(out) {
				results[i].Err = fmt.Errorf("%w: %q -> %s", ErrDescriptionRejected, cmd, strings.TrimSpace(out))
				break
			}
		}
		if results[i].Err == nil {
			changed = true
		}
		// Kembali ke (config)# untuk ONU berikutnya.
		for _, cmd := range []string{"end", "configure"} {
			if _, err := c.run(ctx, cmd); err != nil {
				return results, fmt.Errorf("perintah %q: %w", cmd, err)
			}
		}
	}
	if !changed {
		return results, nil
	}
	// "save" di mode config = copy running-config startup-config; jawaban sukses
	// terverifikasi: " Configuration saved successfully".
	out, err := c.run(ctx, "save")
	if err != nil {
		return results, fmt.Errorf("%w: %v", ErrSaveFailed, err)
	}
	if !strings.Contains(strings.ToLower(out), "saved successfully") {
		return results, fmt.Errorf("%w: %s", ErrSaveFailed, strings.TrimSpace(out))
	}
	return results, nil
}

func (d *hsgqTelnetDriver) SetOnuDescription(ctx context.Context, ref OnuRef, desc string) (string, error) {
	res, err := d.SetOnuNames(ctx, []OnuName{{Ref: ref, Name: desc}})
	if len(res) == 1 && res[0].Err != nil {
		return "", res[0].Err
	}
	if err != nil {
		return "", err
	}
	return res[0].Name, nil
}

// DescribeOne menamai satu ONU lewat driver. ErrNotSupported bila driver tidak bisa.
func DescribeOne(ctx context.Context, drv Driver, ref OnuRef, desc string) (string, error) {
	describer, ok := drv.(OnuDescriber)
	if !ok {
		return "", fmt.Errorf("driver %q: %w", drv.Name(), ErrNotSupported)
	}
	return describer.SetOnuDescription(ctx, ref, desc)
}

// NameMany menamai banyak ONU dalam satu sesi. ErrNotSupported bila driver tidak bisa.
func NameMany(ctx context.Context, drv Driver, items []OnuName) ([]OnuNameResult, error) {
	namer, ok := drv.(OnuNamer)
	if !ok {
		return nil, fmt.Errorf("driver %q: %w", drv.Name(), ErrNotSupported)
	}
	return namer.SetOnuNames(ctx, items)
}
