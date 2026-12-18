package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/marees-godev/GoCart-Server/pkg/metrics"
	pkgredis "github.com/marees-godev/GoCart-Server/pkg/redis"
)

const (
	personalizationServiceName = "personalization-service"
	userVersionTTL             = 15 * time.Minute
)

type CacheConfig struct {
	Enabled           bool
	PreferencesTTL    time.Duration
	RecentlyViewedTTL time.Duration
	PurchasedTTL      time.Duration
	PopularTTL        time.Duration
	ActivitiesTTL     time.Duration
}

type pagedResult[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

type recommendationCache struct {
	client *pkgredis.Client
	cfg    CacheConfig
	log    *slog.Logger
}

func newRecommendationCache(client *pkgredis.Client, cfg CacheConfig, log *slog.Logger) *recommendationCache {
	if log == nil {
		log = slog.Default()
	}
	return &recommendationCache{
		client: client,
		cfg:    cfg,
		log:    log,
	}
}

func (c *recommendationCache) enabled() bool {
	return c != nil && c.client != nil && c.cfg.Enabled
}

func userCacheKey(userID, sessionID string) string {
	if userID != "" {
		return "u:" + userID
	}
	return "s:" + sessionID
}

func (c *recommendationCache) userVersion(ctx context.Context, userKey string) int64 {
	if !c.enabled() || userKey == "" {
		return 0
	}

	val, err := c.client.Get(ctx, "pers:ver:"+userKey)
	if err != nil {
		if !errors.Is(err, pkgredis.ErrKeyNotFound) {
			c.log.WarnContext(ctx, "Failed to read user cache version, using default", "user_key", userKey, "error", err)
		}
		return 0
	}

	ver, err := strconv.ParseInt(val, 10, 64)
	if err != nil || ver < 0 {
		return 0
	}
	return ver
}

func (c *recommendationCache) invalidateUser(ctx context.Context, userID, sessionID string) {
	if !c.enabled() {
		return
	}

	userKeys := make([]string, 0, 2)
	if userID != "" {
		userKeys = append(userKeys, "u:"+userID)
	}
	if sessionID != "" {
		userKeys = append(userKeys, "s:"+sessionID)
	}

	for _, userKey := range userKeys {
		start := time.Now()
		verKey := "pers:ver:" + userKey
		if _, err := c.client.Incr(ctx, verKey); err != nil {
			c.log.WarnContext(ctx, "Failed to invalidate user recommendation cache", "user_key", userKey, "error", err)
			continue
		}
		_, _ = c.client.Expire(ctx, verKey, userVersionTTL)
		metrics.RecordCacheOperation(personalizationServiceName, "user_version", "invalidate", time.Since(start))
	}
}

func getOrLoad[T any](
	ctx context.Context,
	c *recommendationCache,
	cacheName string,
	key string,
	ttl time.Duration,
	loader func(context.Context) (T, error),
) (T, error) {
	if !c.enabled() || ttl <= 0 {
		return loader(ctx)
	}

	start := time.Now()
	var cached T
	err := c.client.GetJSON(ctx, key, &cached)
	if err == nil {
		metrics.RecordCacheRequest(personalizationServiceName, cacheName, "hit", time.Since(start))
		return cached, nil
	}

	if errors.Is(err, pkgredis.ErrKeyNotFound) {
		metrics.RecordCacheRequest(personalizationServiceName, cacheName, "miss", time.Since(start))
	} else {
		metrics.RecordCacheRequest(personalizationServiceName, cacheName, "error", time.Since(start))
		c.log.WarnContext(ctx, "Redis cache read failed, falling back to database",
			"cache_name", cacheName,
			"key", key,
			"error", err,
		)
	}

	res, err := loader(ctx)
	if err != nil {
		return res, err
	}

	setStart := time.Now()
	if setErr := c.client.SetJSON(ctx, key, res, ttl); setErr != nil {
		c.log.WarnContext(ctx, "Redis cache write failed",
			"cache_name", cacheName,
			"key", key,
			"error", setErr,
		)
	} else {
		metrics.RecordCacheOperation(personalizationServiceName, cacheName, "set", time.Since(setStart))
	}

	return res, nil
}

func (c *recommendationCache) userKey(ctx context.Context, prefix, userID, sessionID string, limit, offset int) string {
	uKey := userCacheKey(userID, sessionID)
	ver := c.userVersion(ctx, uKey)
	return fmt.Sprintf("pers:%s:%s:v%d:%d:%d", prefix, uKey, ver, limit, offset)
}

func popularCacheKey(limit, offset int) string {
	return fmt.Sprintf("pers:popular:%d:%d", limit, offset)
}
