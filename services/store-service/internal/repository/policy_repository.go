package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
)

type PolicyRepository interface {
	CreatePolicy(ctx context.Context, policy *model.StorePolicy) error
	UpdatePolicy(ctx context.Context, policy *model.StorePolicy) error
	DeletePolicy(ctx context.Context, id, storeID string) error
	GetPolicyByID(ctx context.Context, id string) (*model.StorePolicy, error)
	GetPolicyByStoreAndType(ctx context.Context, storeID string, policyType model.PolicyType) (*model.StorePolicy, error)
	ListPoliciesByStoreID(ctx context.Context, storeID string) ([]*model.StorePolicy, int, error)
	CreateDefaultPolicy(ctx context.Context, policy *model.StorePolicy) error
	UpdateDefaultPolicy(ctx context.Context, policy *model.StorePolicy) error
	DeleteDefaultPolicy(ctx context.Context, id string) error
	GetDefaultPolicyByID(ctx context.Context, id string) (*model.StorePolicy, error)
	GetDefaultPolicyByType(ctx context.Context, policyType model.PolicyType) (*model.StorePolicy, error)
	ListDefaultPolicies(ctx context.Context) ([]*model.StorePolicy, int, error)
}

type pgPolicyRepository struct {
	pool *pgxpool.Pool
}

func NewPolicyRepository(pool *pgxpool.Pool) PolicyRepository {
	return &pgPolicyRepository{pool: pool}
}

const policyColumns = `id, store_id, policy_type::text, content, is_active, created_at, updated_at`

func scanPolicy(scanner interface{ Scan(...any) error }) (*model.StorePolicy, error) {
	var p model.StorePolicy
	var policyType string
	if err := scanner.Scan(
		&p.ID,
		&p.StoreID,
		&policyType,
		&p.Content,
		&p.IsActive,
		&p.CreatedAt,
		&p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	p.PolicyType = model.PolicyType(policyType)
	return &p, nil
}

func (r *pgPolicyRepository) CreatePolicy(ctx context.Context, policy *model.StorePolicy) error {
	query := `
		INSERT INTO store_policies (id, store_id, policy_type, content, is_active, created_at, updated_at)
		VALUES ($1, $2, $3::store_policy_type, $4, $5, $6, $7)
	`
	_, err := r.pool.Exec(ctx, query,
		policy.ID,
		policy.StoreID,
		string(policy.PolicyType),
		policy.Content,
		policy.IsActive,
		policy.CreatedAt,
		policy.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("policy of this type already exists for this store")
		}
		return appErrors.Internal(err, "failed to create store policy")
	}
	return nil
}

func (r *pgPolicyRepository) UpdatePolicy(ctx context.Context, policy *model.StorePolicy) error {
	query := `
		UPDATE store_policies
		SET policy_type = $1::store_policy_type,
		    content = $2,
		    is_active = $3,
		    updated_at = $4
		WHERE id = $5 AND store_id = $6
	`
	tag, err := r.pool.Exec(ctx, query,
		string(policy.PolicyType),
		policy.Content,
		policy.IsActive,
		policy.UpdatedAt,
		policy.ID,
		policy.StoreID,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("policy of this type already exists for this store")
		}
		return appErrors.Internal(err, "failed to update store policy")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("store policy not found")
	}
	return nil
}

func (r *pgPolicyRepository) DeletePolicy(ctx context.Context, id, storeID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM store_policies WHERE id = $1 AND store_id = $2`, id, storeID)
	if err != nil {
		return appErrors.Internal(err, "failed to delete store policy")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("store policy not found")
	}
	return nil
}

func (r *pgPolicyRepository) GetPolicyByID(ctx context.Context, id string) (*model.StorePolicy, error) {
	query := `SELECT ` + policyColumns + ` FROM store_policies WHERE id = $1`
	p, err := scanPolicy(r.pool.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, appErrors.Internal(err, "failed to fetch store policy")
	}
	return p, nil
}

func (r *pgPolicyRepository) GetPolicyByStoreAndType(ctx context.Context, storeID string, policyType model.PolicyType) (*model.StorePolicy, error) {
	query := `SELECT ` + policyColumns + ` FROM store_policies WHERE store_id = $1 AND policy_type = $2::store_policy_type`
	p, err := scanPolicy(r.pool.QueryRow(ctx, query, storeID, string(policyType)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, appErrors.Internal(err, "failed to fetch store policy by type")
	}
	return p, nil
}

func (r *pgPolicyRepository) ListPoliciesByStoreID(ctx context.Context, storeID string) ([]*model.StorePolicy, int, error) {
	query := `SELECT ` + policyColumns + ` FROM store_policies WHERE store_id = $1 ORDER BY created_at ASC`
	rows, err := r.pool.Query(ctx, query, storeID)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to list store policies")
	}
	defer rows.Close()

	var policies []*model.StorePolicy
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, 0, appErrors.Internal(err, "failed to scan store policy")
		}
		policies = append(policies, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, appErrors.Internal(err, "failed to iterate store policies")
	}
	return policies, len(policies), nil
}

const defaultPolicyColumns = `id, policy_type::text, content, is_active, created_by, created_at, updated_at`

func scanDefaultPolicy(scanner interface{ Scan(...any) error }) (*model.StorePolicy, error) {
	var p model.StorePolicy
	var policyType string
	if err := scanner.Scan(
		&p.ID,
		&policyType,
		&p.Content,
		&p.IsActive,
		&p.CreatedBy,
		&p.CreatedAt,
		&p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	p.PolicyType = model.PolicyType(policyType)
	p.IsDefault = true
	return &p, nil
}

func (r *pgPolicyRepository) CreateDefaultPolicy(ctx context.Context, policy *model.StorePolicy) error {
	query := `
		INSERT INTO default_policies (id, policy_type, content, is_active, created_by, created_at, updated_at)
		VALUES ($1, $2::store_policy_type, $3, $4, $5, $6, $7)
	`
	_, err := r.pool.Exec(ctx, query,
		policy.ID,
		string(policy.PolicyType),
		policy.Content,
		policy.IsActive,
		policy.CreatedBy,
		policy.CreatedAt,
		policy.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("default policy of this type already exists")
		}
		return appErrors.Internal(err, "failed to create default policy")
	}
	return nil
}

func (r *pgPolicyRepository) UpdateDefaultPolicy(ctx context.Context, policy *model.StorePolicy) error {
	query := `
		UPDATE default_policies
		SET policy_type = $1::store_policy_type,
		    content = $2,
		    is_active = $3,
		    updated_at = $4
		WHERE id = $5
	`
	tag, err := r.pool.Exec(ctx, query,
		string(policy.PolicyType),
		policy.Content,
		policy.IsActive,
		policy.UpdatedAt,
		policy.ID,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("default policy of this type already exists")
		}
		return appErrors.Internal(err, "failed to update default policy")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("default policy not found")
	}
	return nil
}

func (r *pgPolicyRepository) DeleteDefaultPolicy(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM default_policies WHERE id = $1`, id)
	if err != nil {
		return appErrors.Internal(err, "failed to delete default policy")
	}
	if tag.RowsAffected() == 0 {
		return appErrors.NotFound("default policy not found")
	}
	return nil
}

func (r *pgPolicyRepository) GetDefaultPolicyByID(ctx context.Context, id string) (*model.StorePolicy, error) {
	query := `SELECT ` + defaultPolicyColumns + ` FROM default_policies WHERE id = $1`
	p, err := scanDefaultPolicy(r.pool.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, appErrors.Internal(err, "failed to fetch default policy")
	}
	return p, nil
}

func (r *pgPolicyRepository) GetDefaultPolicyByType(ctx context.Context, policyType model.PolicyType) (*model.StorePolicy, error) {
	query := `SELECT ` + defaultPolicyColumns + ` FROM default_policies WHERE policy_type = $1::store_policy_type`
	p, err := scanDefaultPolicy(r.pool.QueryRow(ctx, query, string(policyType)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, appErrors.Internal(err, "failed to fetch default policy by type")
	}
	return p, nil
}

func (r *pgPolicyRepository) ListDefaultPolicies(ctx context.Context) ([]*model.StorePolicy, int, error) {
	query := `SELECT ` + defaultPolicyColumns + ` FROM default_policies ORDER BY created_at ASC`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, 0, appErrors.Internal(err, "failed to list default policies")
	}
	defer rows.Close()

	var policies []*model.StorePolicy
	for rows.Next() {
		p, err := scanDefaultPolicy(rows)
		if err != nil {
			return nil, 0, appErrors.Internal(err, "failed to scan default policy")
		}
		policies = append(policies, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, appErrors.Internal(err, "failed to iterate default policies")
	}
	return policies, len(policies), nil
}
