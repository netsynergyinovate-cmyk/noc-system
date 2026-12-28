package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Pengeluaran tetap: input pengguna (pajak/BHP/USO/alat/lainnya) tersimpan
// database. Berulang = berlaku tiap bulan sejak bulan mulai; sekali = hanya
// bulan itu. Anti-dobel sinkron ori/backup: dedup_key unik.
type Expense struct {
	ID        int64     `json:"id"`
	Month     string    `json:"month"`
	Category  string    `json:"category"` // pajak|bhp|uso|alat|lainnya
	Name      string    `json:"name"`
	Amount    int64     `json:"amount"`
	Recurring bool      `json:"recurring"`
	Note      string    `json:"note"`
	Active    bool      `json:"active"`
	Source    string    `json:"source"` // manual|otomatis
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

var ExpenseCategories = map[string]bool{"pajak": true, "bhp": true, "uso": true, "alat": true, "lainnya": true}

func (e *Expense) Validate() error {
	e.Category = strings.ToLower(strings.TrimSpace(e.Category))
	e.Name = strings.TrimSpace(e.Name)
	e.Note = strings.TrimSpace(e.Note)
	if !ExpenseCategories[e.Category] {
		return fmt.Errorf("Kategori pengeluaran tidak dikenal. Pilih pajak, BHP, USO, alat, atau lainnya.")
	}
	if e.Name == "" {
		return fmt.Errorf("Nama pengeluaran wajib diisi, contoh: Beli ONT / Pajak bulan ini.")
	}
	if e.Amount <= 0 {
		return fmt.Errorf("Nominal pengeluaran harus lebih dari Rp0.")
	}
	if len(e.Month) != 7 || e.Month[4] != '-' {
		return fmt.Errorf("Bulan pengeluaran tidak valid, format YYYY-MM.")
	}
	return nil
}

func expenseDedupKey(e *Expense) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{e.Month, e.Category, strings.ToLower(e.Name),
		fmt.Sprint(e.Amount), fmt.Sprint(e.Recurring)}, "|")))
	return hex.EncodeToString(sum[:])
}

func (s *Store) ensureExpenses(ctx context.Context) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS scanner_expenses(
		id bigserial PRIMARY KEY, month text NOT NULL, category text NOT NULL,
		name text NOT NULL, amount bigint NOT NULL, recurring boolean NOT NULL DEFAULT true,
		note text NOT NULL DEFAULT '', active boolean NOT NULL DEFAULT true,
		dedup_key text NOT NULL UNIQUE,
		source text NOT NULL DEFAULT 'manual',
		created_at timestamptz NOT NULL DEFAULT now(),
		updated_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `ALTER TABLE scanner_expenses ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'manual'`)
	return err
}

// ExpensesForMonth: pengeluaran manual aktif yang berlaku bulan itu
// (sekali di bulan itu, atau berulang sejak bulan mulai).
func (s *Store) ExpensesForMonth(ctx context.Context, month string) ([]Expense, error) {
	if err := s.ensureExpenses(ctx); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id,month,category,name,amount,recurring,note,active,COALESCE(source,'manual'),created_at,updated_at
		FROM scanner_expenses WHERE active AND ((recurring AND month<=$1) OR (NOT recurring AND month=$1))
		ORDER BY category, name`, month)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Expense{}
	for rows.Next() {
		var e Expense
		if rows.Scan(&e.ID, &e.Month, &e.Category, &e.Name, &e.Amount, &e.Recurring, &e.Note, &e.Active, &e.Source, &e.CreatedAt, &e.UpdatedAt) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Store) CreateExpense(ctx context.Context, e *Expense) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if err := s.ensureExpenses(ctx); err != nil {
		return err
	}
	e.Active = true
	e.Source = "manual"
	err := s.Pool.QueryRow(ctx, `INSERT INTO scanner_expenses(month,category,name,amount,recurring,note,active,dedup_key)
		VALUES($1,$2,$3,$4,$5,$6,true,$7)
		ON CONFLICT(dedup_key) DO UPDATE SET active=true, note=EXCLUDED.note, updated_at=now()
		RETURNING id,created_at,updated_at`,
		e.Month, e.Category, e.Name, e.Amount, e.Recurring, e.Note, expenseDedupKey(e)).
		Scan(&e.ID, &e.CreatedAt, &e.UpdatedAt)
	return err
}

func (s *Store) UpdateExpense(ctx context.Context, e *Expense) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if err := s.ensureExpenses(ctx); err != nil {
		return err
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE scanner_expenses SET month=$2,category=$3,name=$4,amount=$5,
		recurring=$6,note=$7,active=$8,dedup_key=$9,updated_at=now() WHERE id=$1`,
		e.ID, e.Month, e.Category, e.Name, e.Amount, e.Recurring, e.Note, e.Active, expenseDedupKey(e))
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("Pengeluaran tidak ditemukan, mungkin sudah dihapus.")
	}
	return err
}

func (s *Store) DeleteExpense(ctx context.Context, id int64) error {
	if err := s.ensureExpenses(ctx); err != nil {
		return err
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM scanner_expenses WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("Pengeluaran tidak ditemukan, mungkin sudah dihapus.")
	}
	return err
}

// ExpenseSummary: potongan efektif bulan itu. Pajak/BHP/USO otomatis dari
// invoice scanner; bila pengguna input manual kategori itu, manual yang
// dipakai (tidak dobel). BHP/USO invoice gabungan: manual bhp/uso mengganti
// gabungan otomatis.
type ExpenseSummary struct {
	Month        string    `json:"month"`
	Items        []Expense `json:"items"` // manual berlaku bulan ini
	AutoItems    []Expense `json:"autoItems"`
	Pajak        int64     `json:"pajak"`
	BHP          int64     `json:"bhp"`
	USO          int64     `json:"uso"`
	Alat         int64     `json:"alat"`
	Lainnya      int64     `json:"lainnya"`
	Total        int64     `json:"total"`        // semua potongan efektif
	ExtraDeduct  int64     `json:"extraDeduct"`  // potongan di luar yang sudah mengurangi bersih mitra
	NetFixed     int64     `json:"netFixed"`     // bersih tetap sesudah semua pengeluaran
	Gross        int64     `json:"gross"`
	NetMitra     int64     `json:"netMitra"`
	MarginFixed  float64   `json:"marginFixed"` // %
	Kasir        *KasirSync `json:"kasir,omitempty"`
}

func SummarizeExpenses(month string, a *Audit, items []Expense) ExpenseSummary {
	sum := ExpenseSummary{Month: month, Items: items}
	if sum.Items == nil {
		sum.Items = []Expense{}
	}
	var manPajak, manBHP, manUSO, kasirPajak, kasirBHP, kasirUSO int64
	for _, e := range items {
		kasir := e.Source == "kasir"
		switch e.Category {
		case "pajak":
			if kasir { kasirPajak += e.Amount } else { manPajak += e.Amount }
		case "bhp":
			if kasir { kasirBHP += e.Amount } else { manBHP += e.Amount }
		case "uso":
			if kasir { kasirUSO += e.Amount } else { manUSO += e.Amount }
		case "alat":
			sum.Alat += e.Amount
		case "lainnya":
			sum.Lainnya += e.Amount
		}
	}
	var autoPajak, autoBHPUSO int64
	if a != nil {
		sum.Gross, sum.NetMitra = a.Gross, a.NetMitra
		autoPajak, autoBHPUSO = a.PPN, a.BHPUSO
	}
	sum.AutoItems = []Expense{
		{Month: month, Category: "pajak", Name: "PPN 11% dari invoice scanner", Amount: autoPajak, Recurring: true, Active: true, Source: "otomatis"},
		{Month: month, Category: "bhp", Name: "BHP/USO 1,75% dari invoice scanner (gabungan)", Amount: autoBHPUSO, Recurring: true, Active: true, Source: "otomatis"},
	}
	// Manual pengguna menang; tanpa manual, otomatis invoice + tambahan
	// Kasir dijumlah (sudah anti-dobel di SyncKasir).
	sum.Pajak = autoPajak + kasirPajak
	if manPajak > 0 {
		sum.Pajak = manPajak
	}
	if manBHP+manUSO > 0 {
		sum.BHP, sum.USO = manBHP, manUSO
	} else {
		sum.BHP, sum.USO = autoBHPUSO+kasirBHP, kasirUSO
	}
	sum.Total = sum.Pajak + sum.BHP + sum.USO + sum.Alat + sum.Lainnya
	// Bersih mitra sudah dikurangi PPN + BHP/USO otomatis + bagian pusat.
	// Potongan tambahan = alat + lainnya + kelebihan manual di atas otomatis.
	extra := sum.Alat + sum.Lainnya + kasirPajak + kasirBHP + kasirUSO
	if manPajak > 0 {
		extra = sum.Alat + sum.Lainnya + kasirBHP + kasirUSO
		if manPajak > autoPajak+kasirPajak {
			extra += manPajak - autoPajak - kasirPajak
		}
	}
	if manBHP+manUSO > 0 {
		extra -= kasirBHP + kasirUSO
		if manBHP+manUSO > autoBHPUSO+kasirBHP+kasirUSO {
			extra += manBHP + manUSO - autoBHPUSO - kasirBHP - kasirUSO
		}
	}
	sum.ExtraDeduct = extra
	sum.NetFixed = sum.NetMitra - extra
	if sum.Kasir != nil {
		// Pendapatan tambahan Kasir ikut bersih tetap sesudah potongannya
		// (potongan Kasir sudah di extra, jadi tambah kotornya).
		sum.NetFixed += sum.Kasir.AddedGross
		sum.Gross = sum.Kasir.TotalGrossAfter
	}
	if sum.Gross > 0 {
		sum.MarginFixed = float64(sum.NetFixed) / float64(sum.Gross) * 100
	}
	return sum
}

func (s *Store) ExpenseSummaryForMonth(ctx context.Context, month string) (ExpenseSummary, error) {
	kasir, _ := s.SyncKasir(ctx, month) // sinkron berkala tiap dibuka, anti-dobel
	items, err := s.ExpensesForMonth(ctx, month)
	if err != nil {
		return ExpenseSummary{}, err
	}
	a, _ := s.Latest(ctx, month)
	sum := SummarizeExpenses(month, a, items)
	sum.Kasir = &kasir
	if kasir.AddedGross > 0 {
		sum.NetFixed += kasir.AddedGross
		sum.Gross = kasir.TotalGrossAfter
		if sum.Gross > 0 {
			sum.MarginFixed = float64(sum.NetFixed) / float64(sum.Gross) * 100
		}
	}
	return sum, nil
}
