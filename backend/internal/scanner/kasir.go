package scanner

import (
	"context"
	"fmt"
	"time"
)

// Sinkron Kasir -> Scanner: data Kasir/RunsNet yang sudah tersinkron di
// database NOC (runsnet_invoices/runsnet_payments) DITAMBAHKAN ke
// Pendapatan + Pengeluaran Tetap, bukan hanya dibandingkan.
// Anti-dobel: invoice Kasir berkode sama dengan baris Scanner tidak
// ditambah lagi; yang ditambah hanya invoice Kasir di luar baris Scanner.
// Potongan PPN/BHP-USO dari pendapatan tambahan Kasir masuk
// scanner_expenses berpenanda source='kasir', dedup_key tetap per
// bulan+kategori sehingga sinkron berulang tidak dobel. Input manual
// pengguna tetap menang (lihat SummarizeExpenses). Kasir tidak punya
// tabel pengeluaran alat/lainnya: tampil 0 apa adanya, tidak dikarang.
type KasirSync struct {
	Month             string    `json:"month"`
	Source            string    `json:"source"`
	SyncedAt          time.Time `json:"syncedAt"`
	KasirGross        int64     `json:"kasirGross"`        // semua invoice Kasir periode bulan
	KasirCount        int       `json:"kasirCount"`
	KasirCollected    int64     `json:"kasirCollected"`    // pembayaran Kasir bulan ini
	KasirUncollected  int64     `json:"kasirUncollected"`
	ScannerGross      int64     `json:"scannerGross"`
	OverlapGross      int64     `json:"overlapGross"`      // sudah ada di Scanner, tidak ditambah
	AddedGross        int64     `json:"addedGross"`        // ditambahkan ke Pendapatan
	AddedCount        int       `json:"addedCount"`
	AddedCollected    int64     `json:"addedCollected"`
	TotalGrossAfter   int64     `json:"totalGrossAfter"`   // kotor sesudah ditambah Kasir
	TotalCollectedAfter int64   `json:"totalCollectedAfter"`
	KasirPajak        int64     `json:"kasirPajak"`        // ditambahkan ke Pengeluaran
	KasirBHPUSO       int64     `json:"kasirBhpUso"`
	KasirExpenseTotal int64     `json:"kasirExpenseTotal"`
	KasirAlat         int64     `json:"kasirAlat"`         // Kasir tidak punya: 0 jujur
	KasirLainnya      int64     `json:"kasirLainnya"`
	DiffGross         int64     `json:"diffGross"`         // Scanner - Kasir
}

// SyncKasir menghitung + menyimpan tambahan Kasir bulan itu (idempotent).
func (s *Store) SyncKasir(ctx context.Context, month string) (KasirSync, error) {
	out := KasirSync{Month: month, Source: "Kasir (RunsNet tersinkron di NOC)", SyncedAt: time.Now()}
	if err := s.ensureExpenses(ctx); err != nil {
		return out, err
	}
	a, _ := s.Latest(ctx, month)
	// Anti-dobel per pelanggan: PDF bulan ini bisa berisi kode invoice
	// bulan lama untuk pelanggan yang sama, jadi kode saja tidak cukup.
	codes := []string{}
	if a != nil {
		out.ScannerGross = a.Gross
		for _, r := range a.Rows {
			if r.ID != "" {
				codes = append(codes, r.ID)
			}
		}
	}
	q := func(sql string, args ...any) (int64, int) {
		var sum float64
		var n int
		_ = s.Pool.QueryRow(ctx, sql, args...).Scan(&n, &sum)
		return int64(sum + 0.5), n
	}
	out.KasirGross, out.KasirCount = q(`SELECT COUNT(*),COALESCE(SUM(amount),0) FROM runsnet_invoices WHERE COALESCE(periode,'') LIKE $1||'%'`, month)
	out.KasirCollected, _ = q(`SELECT COUNT(*),COALESCE(SUM(amount),0) FROM runsnet_payments WHERE pay_date LIKE $1||'%'`, month)
	out.AddedGross, out.AddedCount = q(`SELECT COUNT(*),COALESCE(SUM(amount),0) FROM runsnet_invoices
		WHERE COALESCE(periode,'') LIKE $1||'%' AND NOT (cust_id = ANY($2))`, month, codes)
	out.AddedCollected, _ = q(`SELECT COUNT(*),COALESCE(SUM(p.amount),0) FROM runsnet_payments p
		JOIN runsnet_invoices i ON i.invoice_code=p.invoice_code
		WHERE COALESCE(i.periode,'') LIKE $1||'%' AND NOT (i.cust_id = ANY($2))`, month, codes)
	out.OverlapGross = out.KasirGross - out.AddedGross
	out.KasirUncollected = out.KasirGross - out.KasirCollected
	if out.KasirUncollected < 0 {
		out.KasirUncollected = 0
	}
	out.TotalGrossAfter = out.ScannerGross + out.AddedGross
	collected := int64(0)
	if a != nil {
		collected = a.Collected
	}
	out.TotalCollectedAfter = collected + out.AddedCollected
	out.DiffGross = out.ScannerGross - out.KasirGross
	// Potongan dari tambahan Kasir: tarif sama invoice Mitra
	// (PPN 11% dari DPP= kotor/1,11; BHP/USO 1,75% dari DPP).
	dpp := float64(out.AddedGross) / 1.11
	out.KasirPajak = int64(dpp*0.11 + 0.5)
	out.KasirBHPUSO = int64(dpp*0.0175 + 0.5)
	out.KasirExpenseTotal = out.KasirPajak + out.KasirBHPUSO
	// Simpan berpenanda Kasir, dedup tetap: sinkron ulang meng-update
	// nominal yang sama, tidak menambah baris dobel.
	for _, e := range []Expense{
		{Month: month, Category: "pajak", Name: "PPN 11% pendapatan tambahan Kasir", Amount: out.KasirPajak, Note: "sumber Kasir, sinkron otomatis"},
		{Month: month, Category: "bhp", Name: "BHP/USO 1,75% pendapatan tambahan Kasir", Amount: out.KasirBHPUSO, Note: "sumber Kasir, sinkron otomatis"},
	} {
		key := fmt.Sprintf("kasir|%s|%s", month, e.Category)
		if e.Amount <= 0 {
			_, _ = s.Pool.Exec(ctx, `DELETE FROM scanner_expenses WHERE dedup_key=$1`, key)
			continue
		}
		_, err := s.Pool.Exec(ctx, `INSERT INTO scanner_expenses(month,category,name,amount,recurring,note,active,source,dedup_key)
			VALUES($1,$2,$3,$4,false,$5,true,'kasir',$6)
			ON CONFLICT(dedup_key) DO UPDATE SET amount=EXCLUDED.amount,name=EXCLUDED.name,note=EXCLUDED.note,active=true,source='kasir',updated_at=now()`,
			e.Month, e.Category, e.Name, e.Amount, e.Note, key)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}
