package inventaris

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// ErrInvalid adalah masukan tidak valid (422 di HTTP).
var ErrInvalid = errors.New("masukan tidak valid")

func clean(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max]
	}
	return s
}

type ReservationInput struct {
	Address      string `json:"address"`
	PoolName     string `json:"poolName"`
	CustomerName string `json:"customerName"`
	Username     string `json:"username"`
	Reason       string `json:"reason"`
}

// Reserve mencatat reservasi alamat statis di database NOC (bukan
// mengubah MikroTik). Alamat yang sedang terpakai sesi ditolak.
func (s *Store) Reserve(ctx context.Context, actor string, in ReservationInput) error {
	if err := s.EnsureSchema(ctx); err != nil {
		return err
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(in.Address))
	if err != nil || !addr.Is4() {
		return fmt.Errorf("%w: alamat IP tidak valid", ErrInvalid)
	}
	in.CustomerName = clean(in.CustomerName, 120)
	in.Reason = clean(in.Reason, 300)
	in.PoolName = clean(in.PoolName, 80)
	in.Username = clean(in.Username, 120)
	if in.CustomerName == "" || in.Reason == "" {
		return fmt.Errorf("%w: nama pelanggan dan alasan wajib diisi", ErrInvalid)
	}
	var usedNow bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM ipam_used_addresses WHERE address=$1::inet)`,
		addr.String()).Scan(&usedNow); err != nil {
		return err
	}
	if usedNow {
		return fmt.Errorf("%w: alamat %s sedang terpakai, tidak bisa direservasi", ErrInvalid, addr)
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO ipam_assignments (address,pool_name,customer_name,pppoe_username,reason,created_by)
		VALUES ($1::inet,$2,$3,$4,$5,$6)`,
		addr.String(), in.PoolName, in.CustomerName, in.Username, in.Reason, actor); err != nil {
		if strings.Contains(err.Error(), "ipam_assignments_active_address_idx") {
			return fmt.Errorf("%w: alamat %s sudah direservasi", ErrInvalid, addr)
		}
		return err
	}
	s.audit(ctx, actor, "reservasi_ip",
		fmt.Sprintf("%s untuk %s: %s", addr, in.CustomerName, in.Reason))
	return nil
}

func (s *Store) ReleaseReservation(ctx context.Context, actor, id string) error {
	if err := s.EnsureSchema(ctx); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE ipam_assignments SET released_at=now()
		WHERE id=$1::uuid AND released_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("%w: id reservasi tidak valid", ErrInvalid)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: reservasi tidak ditemukan atau sudah dilepas", ErrInvalid)
	}
	s.audit(ctx, actor, "lepas_reservasi_ip", id)
	return nil
}

type StockItemInput struct {
	Name     string   `json:"name"`
	Unit     string   `json:"unit"`
	MinStock float64  `json:"minStock"`
	Price    *float64 `json:"price"`
	Opening  float64  `json:"opening"` // stok awal opname, boleh 0
}

func (s *Store) CreateStockItem(ctx context.Context, actor string, in StockItemInput) error {
	if err := s.EnsureSchema(ctx); err != nil {
		return err
	}
	in.Name = clean(in.Name, 120)
	in.Unit = clean(in.Unit, 20)
	if in.Name == "" {
		return fmt.Errorf("%w: nama material wajib diisi", ErrInvalid)
	}
	if in.Unit == "" {
		in.Unit = "unit"
	}
	if in.MinStock < 0 || in.Opening < 0 {
		return fmt.Errorf("%w: stok tidak boleh negatif", ErrInvalid)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO inventory_items (name,unit,min_stock,price)
		VALUES ($1,$2,$3,$4) RETURNING id::text`,
		in.Name, in.Unit, in.MinStock, in.Price).Scan(&id); err != nil {
		if strings.Contains(err.Error(), "inventory_items_name_key") {
			return fmt.Errorf("%w: material %q sudah ada", ErrInvalid, in.Name)
		}
		return err
	}
	if in.Opening > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO stock_movements (item_id,kind,qty,note,created_by)
			VALUES ($1::uuid,'awal',$2,'Stok awal opname',$3)`,
			id, in.Opening, actor); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.audit(ctx, actor, "stok_material_baru",
		fmt.Sprintf("%s stok awal %v %s", in.Name, in.Opening, in.Unit))
	return nil
}

type StockMovementInput struct {
	ItemID       string  `json:"itemId"`
	Kind         string  `json:"kind"` // masuk | keluar
	Qty          float64 `json:"qty"`
	CustomerName string  `json:"customerName"`
	Technician   string  `json:"technician"`
	Note         string  `json:"note"`
}

// MoveStock mencatat mutasi; keluar wajib sebut pelanggan/teknisi dan
// tidak boleh membuat stok negatif.
func (s *Store) MoveStock(ctx context.Context, actor string, in StockMovementInput) error {
	if err := s.EnsureSchema(ctx); err != nil {
		return err
	}
	if in.Kind != "masuk" && in.Kind != "keluar" {
		return fmt.Errorf("%w: jenis mutasi harus masuk atau keluar", ErrInvalid)
	}
	if in.Qty <= 0 {
		return fmt.Errorf("%w: jumlah harus lebih dari 0", ErrInvalid)
	}
	in.CustomerName = clean(in.CustomerName, 120)
	in.Technician = clean(in.Technician, 120)
	in.Note = clean(in.Note, 300)
	if in.Kind == "keluar" && in.CustomerName == "" && in.Technician == "" {
		return fmt.Errorf("%w: stok keluar wajib sebut pelanggan atau teknisi", ErrInvalid)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var name string
	var stock float64
	if err := tx.QueryRow(ctx, `
		SELECT i.name,
		       COALESCE(sum(CASE WHEN m.kind='keluar' THEN -m.qty ELSE m.qty END),0)::float8
		FROM inventory_items i LEFT JOIN stock_movements m ON m.item_id=i.id
		WHERE i.id=$1::uuid GROUP BY i.id`, in.ItemID).Scan(&name, &stock); err != nil {
		return fmt.Errorf("%w: material tidak ditemukan", ErrInvalid)
	}
	if in.Kind == "keluar" && in.Qty > stock {
		return fmt.Errorf("%w: stok %s hanya %v, tidak cukup untuk keluar %v",
			ErrInvalid, name, stock, in.Qty)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_movements (item_id,kind,qty,customer_name,technician,note,created_by)
		VALUES ($1::uuid,$2,$3,$4,$5,$6,$7)`,
		in.ItemID, in.Kind, in.Qty, in.CustomerName, in.Technician, in.Note, actor); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.audit(ctx, actor, "mutasi_stok",
		fmt.Sprintf("%s %s %v untuk %s/%s", in.Kind, name, in.Qty, in.CustomerName, in.Technician))
	return nil
}
