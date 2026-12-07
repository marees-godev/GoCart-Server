package model

import "time"

type RecentSearch struct {
	ID          string    `json:"id" db:"id"`
	UserID      *string   `json:"user_id,omitempty" db:"user_id"`
	SessionID   *string   `json:"session_id,omitempty" db:"session_id"`
	SearchQuery string    `json:"search_query" db:"search_query"`
	SearchedAt  time.Time `json:"searched_at" db:"searched_at"`
}
