package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
)

type CouponRepository interface {
	CreateCoupon(ctx context.Context, coupon *model.Coupon) error
	UpdateCoupon(ctx context.Context, coupon *model.Coupon) error
	DeleteCoupon(ctx context.Context, id, storeID string) error
	SoftDeleteExpiredCoupons(ctx context.Context) (int64, error)
	GetCouponByID(ctx context.Context, id string) (*model.Coupon, error)
	GetCouponByCode(ctx context.Context, storeID, code string) (*model.Coupon, error)
	ListCouponsByStoreID(ctx context.Context, storeID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error)
	RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*model.Coupon, error)
}

type pgCouponRepository struct {
	pool *pgxpool.Pool
}

func NewCouponRepository(pool *pgxpool.Pool) CouponRepository {
	return &pgCouponRepository{pool: pool}
}

const couponColumns = `
	id, store_id, code, description, discount_type::text, discount_value, min_order_amount,
	max_discount_amount, usage_limit, used_count, starts_at, expires_at, is_active, deleted_at, created_at, updated_at
`

func scanCoupon(scanner interface{ Scan(...any) error }) (*model.Coupon, error) {
	var c model.Coupon
	var discountType string
	if err := scanner.Scan(
		&c.ID,
		&c.StoreID,
		&c.Code,
		&c.Description,
		&discountType,
		&c.DiscountValue,
		&c.MinOrderAmount,
		&c.MaxDiscountAmount,
		&c.UsageLimit,
		&c.UsedCount,
		&c.StartsAt,
		&c.ExpiresAt,
		&c.IsActive,
		&c.DeletedAt,
		&c.CreatedAt,
		&c.UpdatedAt,
	); err != nil {
		return nil, err
	}
	c.DiscountType = model.DiscountType(discountType)
	return &c, nil
}

func (r *pgCouponRepository) CreateCoupon(ctx context.Context, coupon *model.Coupon) error {
	query := `
		INSERT INTO store_coupons (
			id, store_id, code, description, discount_type, discount_value, min_order_amount,
			max_discount_amount, usage_limit, used_count, starts_at, expires_at, is_active, deleted_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5::coupon_discount_type, $6, $7,
			$8, $9, $10, $11, $12, $13, $14, $15, $16
		)
	`
	_, err := r.pool.Exec(ctx, query,
		coupon.ID,
		coupon.StoreID,
		strings.ToUpper(strings.TrimSpace(coupon.Code)),
		coupon.Description,
		string(coupon.DiscountType),
		coupon.DiscountValue,
		coupon.MinOrderAmount,
		coupon.MaxDiscountAmount,
		coupon.UsageLimit,
		coupon.UsedCount,
		coupon.StartsAt,
		coupon.ExpiresAt,
		coupon.IsActive,
		coupon.DeletedAt,
		coupon.CreatedAt,
		coupon.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("coupon code already exists for this store")
		}
		return appErrors.Internal(err, "failed to create coupon")
	}
	return nil
}

func (r *pgCouponRepository) UpdateCoupon(ctx context.Context, coupon *model.Coupon) error {
	query := `
		UPDATE store_coupons
		SET code = $1,
		    description = $2,
		    discount_type = $3::coupon_discount_type,
		    discount_value = $4,
		    min_order_amount = $5,
		    max_discount_amount = $6,
		    usage_limit = $7,
		    starts_at = $8,
		    expires_at = $9,
		    is_active = $10,
		    deleted_at = $11,
		    updated_at = $12
		WHERE id = $13 AND store_id = $14 AND deleted_at IS NULL
	`
	tag, err := r.pool.Exec(ctx, query,
		strings.ToUpper(strings.TrimSpace(coupon.Code)),
		coupon.Description,
		string(coupon.DiscountType),
		coupon.DiscountValue,
		coupon.MinOrderAmount,
		coupon.MaxDiscountAmount,
		coupon.UsageLimit,
		coupon.StartsAt,
		coupon.ExpiresAt,
		coupon.IsActive,
		coupon.DeletedAt,
		coupon.UpdatedAt,
		coupon.ID,
		coupon.StoreID,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("coupon code already exists for this store")
		}
		return appErrors.Internal(err, "failed to update coupon")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("coupon not found")
	}
	return nil
}

func (r *pgCouponRepository) DeleteCoupon(ctx context.Context, id, storeID string) error {
	query := `
		UPDATE store_coupons
		SET is_active = FALSE,
		    deleted_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1 AND store_id = $2 AND deleted_at IS NULL
	`
	tag, err := r.pool.Exec(ctx, query, id, storeID)
	if err != nil {
		return appErrors.Internal(err, "failed to delete coupon")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("coupon not found")
	}
	return nil
}

func (r *pgCouponRepository) SoftDeleteExpiredCoupons(ctx context.Context) (int64, error) {
	query := `
		UPDATE store_coupons
		SET is_active = FALSE,
		    deleted_at = NOW(),
		    updated_at = NOW()
		WHERE deleted_at IS NULL
		  AND expires_at <= NOW()
	`
	tag, err := r.pool.Exec(ctx, query)
	if err != nil {
		return 0, appErrors.Internal(err, "failed to soft delete expired coupons")
	}
	return tag.RowsAffected(), nil
}

func (r *pgCouponRepository) GetCouponByID(ctx context.Context, id string) (*model.Coupon, error) {
	query := `SELECT ` + couponColumns + ` FROM store_coupons WHERE id = $1 AND deleted_at IS NULL`
	c, err := scanCoupon(r.pool.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("coupon not found")
		}
		return nil, appErrors.Internal(err, "failed to get coupon")
	}
	return c, nil
}

func (r *pgCouponRepository) GetCouponByCode(ctx context.Context, storeID, code string) (*model.Coupon, error) {
	query := `SELECT ` + couponColumns + ` FROM store_coupons WHERE store_id = $1 AND UPPER(code) = UPPER($2) AND deleted_at IS NULL`
	c, err := scanCoupon(r.pool.QueryRow(ctx, query, storeID, strings.TrimSpace(code)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("coupon not found")
		}
		return nil, appErrors.Internal(err, "failed to get coupon by code")
	}
	return c, nil
}

func (r *pgCouponRepository) ListCouponsByStoreID(ctx context.Context, storeID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	whereClause := `store_id = $1 AND deleted_at IS NULL`
	if activeOnly {
		whereClause += ` AND is_active = TRUE`
	}

	var total int
	countQuery := fmt.Sprintf(`SELECT COUNT(*)::int FROM store_coupons WHERE %s`, whereClause)
	if err := r.pool.QueryRow(ctx, countQuery, storeID).Scan(&total); err != nil {
		return nil, 0, appErrors.Internal(err, "failed to count store coupons")
	}

	query := fmt.Sprintf(`
		SELECT %s
		FROM store_coupons
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`, couponColumns, whereClause)

	rows, err := r.pool.Query(ctx, query, storeID, limit, offset)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to list store coupons")
	}
	defer rows.Close()

	coupons := make([]*model.Coupon, 0)
	for rows.Next() {
		c, err := scanCoupon(rows)
		if err != nil {
			return nil, 0, appErrors.Internal(err, "failed to scan coupon")
		}
		coupons = append(coupons, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, appErrors.Internal(err, "failed to iterate store coupons")
	}
	return coupons, total, nil
}

func (r *pgCouponRepository) RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*model.Coupon, error) {
	query := `
		UPDATE store_coupons
		SET used_count = used_count + 1,
		    updated_at = NOW()
		WHERE store_id = $1
		  AND UPPER(code) = UPPER($2)
		  AND deleted_at IS NULL
		  AND is_active = TRUE
		  AND (starts_at IS NULL OR starts_at <= NOW())
		  AND expires_at > NOW()
		  AND (usage_limit IS NULL OR used_count < usage_limit)
		  AND min_order_amount <= $3
		RETURNING ` + couponColumns

	c, err := scanCoupon(r.pool.QueryRow(ctx, query, storeID, strings.TrimSpace(code), orderAmount))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("coupon cannot be redeemed")
		}
		return nil, appErrors.Internal(err, "failed to redeem coupon")
	}
	return c, nil
}
