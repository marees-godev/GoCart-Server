package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/inventory-service/internal/model"
)

type WarehouseRepository interface {
	CreateWarehouse(ctx context.Context, w *model.Warehouse) error
	GetWarehouseByID(ctx context.Context, partnerID, id uuid.UUID) (*model.Warehouse, error)
	GetWarehouseByIDAndStore(ctx context.Context, storeID, id uuid.UUID) (*model.Warehouse, error)
	GetWarehousesByPartnerID(ctx context.Context, partnerID uuid.UUID) ([]*model.Warehouse, error)
	GetWarehousesByStoreID(ctx context.Context, storeID uuid.UUID) ([]*model.Warehouse, error)
	GetAvailableWarehouses(ctx context.Context) ([]*model.Warehouse, error)
	HasActiveInventory(ctx context.Context, warehouseID uuid.UUID) (bool, error)
	HasReservedInventory(ctx context.Context, warehouseID uuid.UUID) (bool, error)
	UpdateWarehouse(ctx context.Context, w *model.Warehouse) (*model.Warehouse, error)
	DeleteWarehouse(ctx context.Context, partnerID, id uuid.UUID) error
	DeleteStoreWarehouse(ctx context.Context, storeID, id uuid.UUID) error
}

type pgWarehouseRepository struct {
	pool *pgxpool.Pool
}

func NewWarehouseRepository(pool *pgxpool.Pool) WarehouseRepository {
	return &pgWarehouseRepository{pool: pool}
}

const warehouseColumns = `id, delivery_partner_id, store_id, name, code, street, city, state, postal_code, is_active, created_at, updated_at`

func nullableUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func scanWarehouse(scanner interface{ Scan(...any) error }) (*model.Warehouse, error) {
	var w model.Warehouse
	var dpID, storeID *uuid.UUID
	if err := scanner.Scan(
		&w.ID,
		&dpID,
		&storeID,
		&w.Name,
		&w.Code,
		&w.Street,
		&w.City,
		&w.State,
		&w.PostalCode,
		&w.IsActive,
		&w.CreatedAt,
		&w.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if dpID != nil {
		w.DeliveryPartnerID = *dpID
	}
	if storeID != nil {
		w.StoreID = *storeID
	}
	return &w, nil
}

func (r *pgWarehouseRepository) CreateWarehouse(ctx context.Context, w *model.Warehouse) error {
	if (w.DeliveryPartnerID != uuid.Nil) == (w.StoreID != uuid.Nil) {
		return appErrors.BadRequest("warehouse must belong to exactly one owner: either delivery_partner_id or store_id")
	}
	if w.ID == uuid.Nil {
		w.ID = uuid.New()
	}
	now := time.Now().UTC()
	if w.CreatedAt.IsZero() {
		w.CreatedAt = now
	}
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = now
	}

	query := `
		INSERT INTO warehouses (id, delivery_partner_id, store_id, name, code, street, city, state, postal_code, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`
	_, err := r.pool.Exec(
		ctx, query,
		w.ID, nullableUUID(w.DeliveryPartnerID), nullableUUID(w.StoreID),
		w.Name, w.Code, w.Street, w.City, w.State, w.PostalCode, w.IsActive, w.CreatedAt, w.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("warehouse code already exists for this owner")
		}
		return appErrors.Internal(err, "failed to create warehouse")
	}
	return nil
}

func (r *pgWarehouseRepository) GetWarehouseByID(ctx context.Context, partnerID, id uuid.UUID) (*model.Warehouse, error) {
	if id == uuid.Nil {
		return nil, appErrors.BadRequest("warehouse id is required")
	}

	query := `SELECT ` + warehouseColumns + ` FROM warehouses WHERE id = $1`
	args := []any{id}
	if partnerID != uuid.Nil {
		query += ` AND delivery_partner_id = $2`
		args = append(args, partnerID)
	}

	w, err := scanWarehouse(r.pool.QueryRow(ctx, query, args...))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("warehouse not found")
		}
		return nil, appErrors.Internal(err, "failed to get warehouse")
	}
	return w, nil
}

func (r *pgWarehouseRepository) GetWarehouseByIDAndStore(ctx context.Context, storeID, id uuid.UUID) (*model.Warehouse, error) {
	if id == uuid.Nil {
		return nil, appErrors.BadRequest("warehouse id is required")
	}
	if storeID == uuid.Nil {
		return nil, appErrors.BadRequest("store_id is required")
	}

	query := `SELECT ` + warehouseColumns + ` FROM warehouses WHERE id = $1 AND store_id = $2`
	w, err := scanWarehouse(r.pool.QueryRow(ctx, query, id, storeID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("warehouse not found")
		}
		return nil, appErrors.Internal(err, "failed to get warehouse")
	}
	return w, nil
}

func (r *pgWarehouseRepository) GetWarehousesByPartnerID(ctx context.Context, partnerID uuid.UUID) ([]*model.Warehouse, error) {
	query := `SELECT ` + warehouseColumns + ` FROM warehouses`
	var args []any
	if partnerID != uuid.Nil {
		query += ` WHERE delivery_partner_id = $1`
		args = append(args, partnerID)
	}
	query += ` ORDER BY name ASC`
	return r.queryWarehouses(ctx, query, args...)
}

func (r *pgWarehouseRepository) GetWarehousesByStoreID(ctx context.Context, storeID uuid.UUID) ([]*model.Warehouse, error) {
	if storeID == uuid.Nil {
		return nil, appErrors.BadRequest("store_id is required")
	}
	query := `SELECT ` + warehouseColumns + ` FROM warehouses WHERE store_id = $1 ORDER BY name ASC`
	return r.queryWarehouses(ctx, query, storeID)
}

func (r *pgWarehouseRepository) GetAvailableWarehouses(ctx context.Context) ([]*model.Warehouse, error) {
	query := `SELECT ` + warehouseColumns + ` FROM warehouses WHERE is_active = TRUE ORDER BY name ASC`
	return r.queryWarehouses(ctx, query)
}

func (r *pgWarehouseRepository) HasActiveInventory(ctx context.Context, warehouseID uuid.UUID) (bool, error) {
	if warehouseID == uuid.Nil {
		return false, appErrors.BadRequest("warehouse id is required")
	}
	var exists bool
	query := `SELECT EXISTS (SELECT 1 FROM inventories WHERE warehouse_id = $1 AND (available_quantity > 0 OR reserved_quantity > 0))`
	if err := r.pool.QueryRow(ctx, query, warehouseID).Scan(&exists); err != nil {
		return false, appErrors.Internal(err, "failed to check warehouse inventory")
	}
	return exists, nil
}

func (r *pgWarehouseRepository) HasReservedInventory(ctx context.Context, warehouseID uuid.UUID) (bool, error) {
	if warehouseID == uuid.Nil {
		return false, appErrors.BadRequest("warehouse id is required")
	}
	var exists bool
	query := `SELECT EXISTS (SELECT 1 FROM inventories WHERE warehouse_id = $1 AND reserved_quantity > 0)`
	if err := r.pool.QueryRow(ctx, query, warehouseID).Scan(&exists); err != nil {
		return false, appErrors.Internal(err, "failed to check warehouse reserved inventory")
	}
	return exists, nil
}

func (r *pgWarehouseRepository) queryWarehouses(ctx context.Context, query string, args ...any) ([]*model.Warehouse, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to query warehouses")
	}
	defer rows.Close()

	warehouses := make([]*model.Warehouse, 0)
	for rows.Next() {
		w, err := scanWarehouse(rows)
		if err != nil {
			return nil, appErrors.Internal(err, "failed to scan warehouse")
		}
		warehouses = append(warehouses, w)
	}
	return warehouses, nil
}

func (r *pgWarehouseRepository) UpdateWarehouse(ctx context.Context, w *model.Warehouse) (*model.Warehouse, error) {
	if w.ID == uuid.Nil {
		return nil, appErrors.BadRequest("warehouse id is required")
	}
	w.UpdatedAt = time.Now().UTC()

	whereClause := "WHERE id = $9"
	args := []any{w.Name, w.Code, w.Street, w.City, w.State, w.PostalCode, w.IsActive, w.UpdatedAt, w.ID}
	switch {
	case w.StoreID != uuid.Nil && w.DeliveryPartnerID == uuid.Nil:
		whereClause = "WHERE id = $9 AND store_id = $10"
		args = append(args, w.StoreID)
	case w.DeliveryPartnerID != uuid.Nil:
		whereClause = "WHERE id = $9 AND delivery_partner_id = $10"
		args = append(args, w.DeliveryPartnerID)
	}

	query := `
		UPDATE warehouses
		SET name = $1, code = $2, street = $3, city = $4, state = $5, postal_code = $6, is_active = $7, updated_at = $8
		` + whereClause + `
		RETURNING ` + warehouseColumns

	updated, err := scanWarehouse(r.pool.QueryRow(ctx, query, args...))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("warehouse not found")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, appErrors.Conflict("warehouse code already exists for this owner")
		}
		return nil, appErrors.Internal(err, "failed to update warehouse")
	}
	return updated, nil
}

func (r *pgWarehouseRepository) DeleteWarehouse(ctx context.Context, partnerID, id uuid.UUID) error {
	if id == uuid.Nil {
		return appErrors.BadRequest("warehouse id is required")
	}

	query := `DELETE FROM warehouses WHERE id = $1`
	args := []any{id}
	if partnerID != uuid.Nil {
		query += ` AND delivery_partner_id = $2`
		args = append(args, partnerID)
	}

	tag, err := r.pool.Exec(ctx, query, args...)
	if err != nil {
		return appErrors.Internal(err, "failed to delete warehouse")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("warehouse not found")
	}
	return nil
}

func (r *pgWarehouseRepository) DeleteStoreWarehouse(ctx context.Context, storeID, id uuid.UUID) error {
	if id == uuid.Nil {
		return appErrors.BadRequest("warehouse id is required")
	}
	if storeID == uuid.Nil {
		return appErrors.BadRequest("store_id is required")
	}

	tag, err := r.pool.Exec(ctx, `DELETE FROM warehouses WHERE id = $1 AND store_id = $2`, id, storeID)
	if err != nil {
		return appErrors.Internal(err, "failed to delete warehouse")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("warehouse not found")
	}
	return nil
}
