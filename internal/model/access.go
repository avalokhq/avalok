package model

import "time"

// AccessLevel is what someone may do on a product.
type AccessLevel string

const (
	// LevelViewer reads the product's logs (guests: without downloads).
	LevelViewer AccessLevel = "viewer"
	// LevelOwner reads the product's logs and manages viewer access to it.
	LevelOwner AccessLevel = "owner"
)

// AccessLevelRank orders levels for "highest wins" (0 for unknown levels).
func AccessLevelRank(l AccessLevel) int {
	switch l {
	case LevelViewer:
		return 1
	case LevelOwner:
		return 2
	}
	return 0
}

// GrantScope says which products a grant covers.
type GrantScope string

const (
	// ScopeSelector: products whose labels match Selector.
	ScopeSelector GrantScope = "selector"
	// ScopeProducts: the products listed in ProductIDs.
	ScopeProducts GrantScope = "products"
	// ScopeAll: every product.
	ScopeAll GrantScope = "all"
)

// AccessGrant gives teams and users a level on a set of products. Avalok gives product labels
// no meaning: a selector matches them literally.
type AccessGrant struct {
	ID         string      `json:"id"`
	Level      AccessLevel `json:"level"`
	Scope      GrantScope  `json:"scope"`
	Selector   *Selector   `json:"selector,omitempty"`
	ProductIDs []string    `json:"product_ids"`
	TeamIDs    []string    `json:"team_ids"`
	UserIDs    []string    `json:"user_ids"`
	ExpiresAt  *time.Time  `json:"expires_at,omitempty"`
	// BoundedBy is set when an owner (not an admin) created the grant: it then only covers
	// products that user owns at the time of each check.
	BoundedBy string    `json:"bounded_by,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Expired reports whether the grant has expired at now.
func (g *AccessGrant) Expired(now time.Time) bool {
	return g.ExpiresAt != nil && !g.ExpiresAt.After(now)
}
