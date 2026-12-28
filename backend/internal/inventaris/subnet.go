package inventaris

import (
	"fmt"
	"net/netip"
	"strings"
)

// parseRanges menghitung total alamat dari format ranges MikroTik:
// "172.16.0.2-172.16.15.254", daftar dipisah koma, atau CIDR.
func parseRanges(ranges string) (uint64, []ipRange, error) {
	var total uint64
	var out []ipRange
	for _, part := range strings.Split(ranges, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		r, err := parseRange(part)
		if err != nil {
			return 0, nil, err
		}
		out = append(out, r)
		total += r.size()
	}
	return total, out, nil
}

type ipRange struct{ lo, hi netip.Addr }

func (r ipRange) size() uint64 {
	lo, hi := addrToUint32(r.lo), addrToUint32(r.hi)
	if hi < lo {
		return 0
	}
	return uint64(hi-lo) + 1
}

func (r ipRange) contains(a netip.Addr) bool {
	v := addrToUint32(a)
	return v >= addrToUint32(r.lo) && v <= addrToUint32(r.hi)
}

func (r ipRange) overlaps(o ipRange) bool {
	return addrToUint32(r.lo) <= addrToUint32(o.hi) &&
		addrToUint32(o.lo) <= addrToUint32(r.hi)
}

func parseRange(part string) (ipRange, error) {
	if strings.Contains(part, "/") {
		p, err := netip.ParsePrefix(part)
		if err != nil || !p.Addr().Is4() {
			return ipRange{}, fmt.Errorf("CIDR tidak valid: %q", part)
		}
		lo := p.Masked().Addr()
		hostBits := 32 - p.Bits()
		hi := uint32ToAddr(addrToUint32(lo) | (uint32(1<<hostBits) - 1))
		if hostBits == 32 {
			hi = uint32ToAddr(0xffffffff)
		}
		return ipRange{lo, hi}, nil
	}
	if i := strings.Index(part, "-"); i > 0 {
		lo, err1 := netip.ParseAddr(strings.TrimSpace(part[:i]))
		hi, err2 := netip.ParseAddr(strings.TrimSpace(part[i+1:]))
		if err1 != nil || err2 != nil || !lo.Is4() || !hi.Is4() {
			return ipRange{}, fmt.Errorf("rentang tidak valid: %q", part)
		}
		return ipRange{lo, hi}, nil
	}
	a, err := netip.ParseAddr(part)
	if err != nil || !a.Is4() {
		return ipRange{}, fmt.Errorf("alamat tidak valid: %q", part)
	}
	return ipRange{a, a}, nil
}

func addrToUint32(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func uint32ToAddr(v uint32) netip.Addr {
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// SubnetResult adalah hasil kalkulator subnet + cek tumpang tindih.
type SubnetResult struct {
	Input      string   `json:"input"`
	Network    string   `json:"network"`
	Broadcast  string   `json:"broadcast"`
	Total      uint64   `json:"total"`
	Usable     uint64   `json:"usable"`
	Overlaps   []string `json:"overlaps"`   // nama pool yang tumpang tindih
	UsedInside int      `json:"usedInside"` // alamat terpakai di dalam rentang ini
}

func subnetCalc(input string) (ipRange, *SubnetResult, error) {
	input = strings.TrimSpace(input)
	if input == "" || len(input) > 64 {
		return ipRange{}, nil, fmt.Errorf("masukkan CIDR, mis. 172.16.0.0/20")
	}
	r, err := parseRange(input)
	if err != nil {
		return ipRange{}, nil, err
	}
	res := &SubnetResult{
		Input: input, Network: r.lo.String(), Broadcast: r.hi.String(),
		Total: r.size(), Overlaps: []string{},
	}
	res.Usable = res.Total
	if strings.Contains(input, "/") && res.Total > 2 {
		res.Usable = res.Total - 2 // network + broadcast
	}
	return r, res, nil
}
