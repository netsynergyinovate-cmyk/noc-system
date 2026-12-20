package netflow

import (
	"net/netip"
	"testing"
)

// Paket v9 yang sama dengan buildV9WithTemplate tetapi urutan flowset
// dibalik: data dulu, template belakangan dalam datagram yang sama.
func v9DataBeforeTemplate(templateID uint16) []byte {
	b := buildV9WithTemplate(templateID, 1)
	out := append([]byte{}, b[:HeaderLenV9]...)
	out = append(out, b[HeaderLenV9+44:]...)            // data flowset
	out = append(out, b[HeaderLenV9:HeaderLenV9+44]...) // template flowset
	return out
}

func v9Only(templateID uint16, template bool) []byte {
	b := buildV9WithTemplate(templateID, 1)
	out := append([]byte{}, b[:HeaderLenV9]...)
	if template {
		return append(out, b[HeaderLenV9:HeaderLenV9+44]...)
	}
	return append(out, b[HeaderLenV9+44:]...)
}

func ipfixDataBeforeTemplate(templateID uint16) []byte {
	b := buildIPFIXWithTemplate(templateID)
	out := append([]byte{}, b[:HeaderLenIPFIX]...)
	out = append(out, b[HeaderLenIPFIX+40:]...)
	out = append(out, b[HeaderLenIPFIX:HeaderLenIPFIX+40]...)
	return out
}

func TestV9DataBeforeTemplateSamePacketDecodes(t *testing.T) {
	tc := NewTemplateCache()
	from := netip.MustParseAddr("10.0.0.1")
	recs, _, unk, err := ParseV9WithCache(from, v9DataBeforeTemplate(300), tc)
	if err != nil {
		t.Fatal(err)
	}
	if unk != 0 || len(recs) != 1 {
		t.Fatalf("unk=%d recs=%d, mau 0/1 (template dalam paket sama harus terdaftar dulu)", unk, len(recs))
	}
	if tc.PendingTemplates() != 0 || tc.RegisteredTemplates(from) != 1 {
		t.Fatalf("pending=%d registered=%d, mau 0/1", tc.PendingTemplates(), tc.RegisteredTemplates(from))
	}
}

func TestIPFIXDataBeforeTemplateSamePacketDecodes(t *testing.T) {
	tc := NewTemplateCache()
	from := netip.MustParseAddr("10.0.0.2")
	recs, _, unk, err := ParseIPFIXWithCache(from, ipfixDataBeforeTemplate(301), tc)
	if err != nil {
		t.Fatal(err)
	}
	if unk != 0 || len(recs) != 1 {
		t.Fatalf("unk=%d recs=%d, mau 0/1", unk, len(recs))
	}
	if tc.PendingTemplates() != 0 || tc.RegisteredTemplates(from) != 1 {
		t.Fatalf("pending=%d registered=%d, mau 0/1", tc.PendingTemplates(), tc.RegisteredTemplates(from))
	}
}

// Data tiba sebelum template (mis. collector baru restart): pending naik
// satu per template berbeda (bukan kumulatif per paket), lalu turun ke 0
// begitu template exporter tiba dan data berikutnya terbaca.
func TestPendingTemplateClearsWhenExporterTemplateArrives(t *testing.T) {
	tc := NewTemplateCache()
	from := netip.MustParseAddr("10.0.0.3")
	for i := 0; i < 12; i++ {
		recs, _, unk, err := ParseV9WithCache(from, v9Only(300, false), tc)
		if err != nil {
			t.Fatal(err)
		}
		if unk != 1 || len(recs) != 0 {
			t.Fatalf("paket %d: unk=%d recs=%d, mau 1/0", i, unk, len(recs))
		}
	}
	if tc.PendingTemplates() != 1 {
		t.Fatalf("pending=%d, mau 1 (satu template berbeda, bukan 12 paket)", tc.PendingTemplates())
	}
	if _, _, _, err := ParseV9WithCache(from, v9Only(300, true), tc); err != nil {
		t.Fatal(err)
	}
	if tc.PendingTemplates() != 0 {
		t.Fatalf("pending=%d sesudah template tiba, mau 0", tc.PendingTemplates())
	}
	recs, _, unk, err := ParseV9WithCache(from, v9Only(300, false), tc)
	if err != nil {
		t.Fatal(err)
	}
	if unk != 0 || len(recs) != 1 {
		t.Fatalf("sesudah terdaftar: unk=%d recs=%d, mau 0/1", unk, len(recs))
	}
}

// Template ID sama di v9 dan IPFIX dari exporter yang sama tidak menimpa.
func TestV9AndIPFIXSameTemplateIDDoNotCollide(t *testing.T) {
	tc := NewTemplateCache()
	from := netip.MustParseAddr("10.0.0.4")
	if _, _, _, err := ParseV9WithCache(from, buildV9WithTemplate(300, 1), tc); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ParseIPFIXWithCache(from, buildIPFIXWithTemplate(300), tc); err != nil {
		t.Fatal(err)
	}
	if got := tc.RegisteredTemplates(from); got != 2 {
		t.Fatalf("registered=%d, mau 2 (v9+IPFIX)", got)
	}
	recs, _, unk, err := ParseV9WithCache(from, v9Only(300, false), tc)
	if err != nil || unk != 0 || len(recs) != 1 || recs[0].Bytes != 15000 {
		t.Fatalf("v9 sesudah IPFIX: err=%v unk=%d recs=%+v", err, unk, recs)
	}
}
