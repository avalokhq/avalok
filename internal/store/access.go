package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
)

// ---- access grants ----
//
// A grant gives teams and users a level (owner or viewer) on the products it matches. A user's
// access is the union of every grant reaching them (authz.ResolveProducts).

const grantCols = `id, level, scope, selector, product_ids, team_ids, user_ids, expires_at, bounded_by, note, created_by, created_at, updated_at`

func scanGrant(row pgx.Row) (*model.AccessGrant, error) {
	var g model.AccessGrant
	var sel []byte
	if err := row.Scan(&g.ID, &g.Level, &g.Scope, &sel, &g.ProductIDs, &g.TeamIDs, &g.UserIDs, &g.ExpiresAt,
		&g.BoundedBy, &g.Note, &g.CreatedBy, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	if len(sel) > 0 && string(sel) != "null" {
		var x model.Selector
		if err := json.Unmarshal(sel, &x); err != nil {
			// A corrupted selector must never widen access: make it match nothing.
			g.Scope = "invalid"
		} else {
			g.Selector = &x
		}
	}
	normalizeGrant(&g)
	return &g, nil
}

func normalizeGrant(g *model.AccessGrant) {
	if g.ProductIDs == nil {
		g.ProductIDs = []string{}
	}
	if g.TeamIDs == nil {
		g.TeamIDs = []string{}
	}
	if g.UserIDs == nil {
		g.UserIDs = []string{}
	}
}

func (s *Store) queryGrants(ctx context.Context, where string, args ...any) ([]model.AccessGrant, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+grantCols+" FROM access_grants "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AccessGrant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

// ListAccessGrants returns every grant, oldest first.
func (s *Store) ListAccessGrants(ctx context.Context) ([]model.AccessGrant, error) {
	return s.queryGrants(ctx, "ORDER BY created_at, id")
}

// GetAccessGrant returns one grant.
func (s *Store) GetAccessGrant(ctx context.Context, id string) (*model.AccessGrant, error) {
	return scanGrant(s.pool.QueryRow(ctx, "SELECT "+grantCols+" FROM access_grants WHERE id=$1", id))
}

// GrantsReaching returns the unexpired grants that name the user or one of their teams.
func (s *Store) GrantsReaching(ctx context.Context, userID string, teams []string) ([]model.AccessGrant, error) {
	if teams == nil {
		teams = []string{}
	}
	return s.queryGrants(ctx, `WHERE ($1 = ANY(user_ids) OR team_ids && $2::text[])
		AND (expires_at IS NULL OR expires_at > now()) ORDER BY created_at, id`, userID, teams)
}

// CreateAccessGrant inserts a grant.
func (s *Store) CreateAccessGrant(ctx context.Context, g *model.AccessGrant) error {
	g.ID = NewID("grant")
	normalizeGrant(g)
	return mapErr(s.pool.QueryRow(ctx, `INSERT INTO access_grants
		(id, level, scope, selector, product_ids, team_ids, user_ids, expires_at, bounded_by, note, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING created_at, updated_at`,
		g.ID, g.Level, g.Scope, selectorJSON(g.Selector), g.ProductIDs, g.TeamIDs, g.UserIDs, g.ExpiresAt,
		g.BoundedBy, g.Note, g.CreatedBy).Scan(&g.CreatedAt, &g.UpdatedAt))
}

// UpdateAccessGrant replaces a grant's fields (BoundedBy and CreatedBy are kept as stored).
func (s *Store) UpdateAccessGrant(ctx context.Context, g *model.AccessGrant) error {
	normalizeGrant(g)
	err := s.pool.QueryRow(ctx, `UPDATE access_grants SET level=$2, scope=$3, selector=$4, product_ids=$5, team_ids=$6,
		user_ids=$7, expires_at=$8, note=$9, updated_at=now() WHERE id=$1 RETURNING updated_at`,
		g.ID, g.Level, g.Scope, selectorJSON(g.Selector), g.ProductIDs, g.TeamIDs, g.UserIDs, g.ExpiresAt, g.Note).Scan(&g.UpdatedAt)
	return mapErr(err)
}

// DeleteAccessGrant deletes a grant.
func (s *Store) DeleteAccessGrant(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM access_grants WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// PruneExpiredGrants deletes grants whose expiry has passed and returns them (for the audit log).
func (s *Store) PruneExpiredGrants(ctx context.Context) ([]model.AccessGrant, error) {
	rows, err := s.pool.Query(ctx, "DELETE FROM access_grants WHERE expires_at IS NOT NULL AND expires_at <= now() RETURNING "+grantCols)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AccessGrant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

func selectorJSON(sel *model.Selector) any {
	if sel == nil {
		return nil
	}
	return toJSON(sel)
}

// dropFromGrants removes id from one array column of every grant, then deletes grants left
// with nobody (no teams and no users) or, for picked products, with no products. A grant must
// never fall back to covering more than it did.
func dropFromGrants(ctx context.Context, tx pgx.Tx, column, id string) error {
	if _, err := tx.Exec(ctx, "UPDATE access_grants SET "+column+" = array_remove("+column+", $1), updated_at=now() WHERE $1 = ANY("+column+")", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM access_grants WHERE (cardinality(team_ids) = 0 AND cardinality(user_ids) = 0)
		OR (scope = 'products' AND cardinality(product_ids) = 0)`)
	return err
}

// ProductInfos returns every product's id and labels (for grant resolution).
func (s *Store) ProductInfos(ctx context.Context) ([]authz.ProductInfo, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, labels FROM products ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []authz.ProductInfo{}
	for rows.Next() {
		var p authz.ProductInfo
		var labels []byte
		if err := rows.Scan(&p.ID, &labels); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(labels, &p.Labels)
		if p.Labels == nil {
			p.Labels = model.Labels{}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// accessResolver resolves product access for users, caching what one resolution needs.
type accessResolver struct {
	s        *Store
	ctx      context.Context
	products []authz.ProductInfo
	owned    map[string]map[string]bool
	err      error
}

func (s *Store) newResolver(ctx context.Context) (*accessResolver, error) {
	ps, err := s.ProductInfos(ctx)
	if err != nil {
		return nil, err
	}
	return &accessResolver{s: s, ctx: ctx, products: ps, owned: map[string]map[string]bool{}}, nil
}

// ownedBy returns the products userID owns right now: every product for an enabled admin,
// otherwise the products their unbounded owner grants cover. Bounded grants never give owner,
// so this needs no recursion.
func (r *accessResolver) ownedBy(userID string) map[string]bool {
	if o, ok := r.owned[userID]; ok {
		return o
	}
	out := map[string]bool{}
	r.owned[userID] = out
	u, err := r.s.GetUser(r.ctx, userID)
	if err != nil {
		if err != ErrNotFound {
			r.err = err
		}
		return out
	}
	if u.Disabled || u.Expired(time.Now()) {
		return out
	}
	if u.Role == model.GlobalAdmin {
		for _, p := range r.products {
			out[p.ID] = true
		}
		return out
	}
	teams, err := r.s.TeamsOf(r.ctx, u.ID, u.Groups)
	if err != nil {
		r.err = err
		return out
	}
	grants, err := r.s.GrantsReaching(r.ctx, u.ID, teams)
	if err != nil {
		r.err = err
		return out
	}
	owners := grants[:0]
	for _, g := range grants {
		if g.Level == model.LevelOwner && g.BoundedBy == "" {
			owners = append(owners, g)
		}
	}
	for id, l := range authz.ResolveProducts(u.Role, owners, r.products, nil, time.Now()) {
		if l == model.LevelOwner {
			out[id] = true
		}
	}
	return out
}

// resolve returns the user's level on each product.
func (r *accessResolver) resolve(u *model.User, teams []string) (map[string]model.AccessLevel, error) {
	grants, err := r.s.GrantsReaching(r.ctx, u.ID, teams)
	if err != nil {
		return nil, err
	}
	out := authz.ResolveProducts(u.Role, grants, r.products, r.ownedBy, time.Now())
	return out, r.err
}

// SubjectFor builds the authorization subject for a user.
func (s *Store) SubjectFor(ctx context.Context, u *model.User) (*authz.Subject, error) {
	sub := &authz.Subject{UserID: u.ID, Email: u.Email, Role: u.Role, Admin: u.Role == model.GlobalAdmin,
		Products: map[string]model.AccessLevel{}}
	if u.Disabled || u.Expired(time.Now()) {
		sub.Admin, sub.Role = false, "" // no access at all (callers reject them anyway)
		return sub, nil
	}
	teams, err := s.TeamsOf(ctx, u.ID, u.Groups)
	if err != nil {
		return nil, err
	}
	sub.Teams = teams
	switch u.Role {
	case model.GlobalAdmin:
		return sub, nil
	case model.GlobalAuditor:
		// Auditors read every source; the empty selector matches everything.
		sub.Grants = []authz.Grant{{Role: authz.SourceRole(u.Role)}}
		return sub, nil
	}
	role := authz.SourceRole(u.Role)
	if role == "" {
		return sub, nil // unknown account type: nothing
	}
	r, err := s.newResolver(ctx)
	if err != nil {
		return nil, err
	}
	if sub.Products, err = r.resolve(u, teams); err != nil {
		return nil, err
	}
	if len(sub.Products) == 0 {
		return sub, nil
	}
	ids := make([]string, 0, len(sub.Products))
	for id := range sub.Products {
		ids = append(ids, id)
	}
	sels, err := s.ProductSelectors(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		for _, sel := range sels[id] {
			sub.Grants = append(sub.Grants, authz.Grant{Role: role, Selector: sel, ProductID: id})
		}
	}
	return sub, nil
}

// ProductAccessEntry is one person's or team's access to a product, through one grant.
type ProductAccessEntry struct {
	GrantID string            `json:"grant_id"`
	Level   model.AccessLevel `json:"level"`
	TeamIDs []string          `json:"team_ids"`
	UserIDs []string          `json:"user_ids"`
	// Effective is false when the grant matches the product's labels but doesn't take effect
	// (a grant created by an owner who no longer owns the product).
	Effective bool               `json:"effective"`
	Grant     *model.AccessGrant `json:"grant"`
}

// ProductAccess lists the grants that cover a product, with the level each gives.
func (s *Store) ProductAccess(ctx context.Context, productID string) ([]ProductAccessEntry, error) {
	r, err := s.newResolver(ctx)
	if err != nil {
		return nil, err
	}
	var target *authz.ProductInfo
	for i := range r.products {
		if r.products[i].ID == productID {
			target = &r.products[i]
		}
	}
	if target == nil {
		return nil, ErrNotFound
	}
	grants, err := s.queryGrants(ctx, "WHERE expires_at IS NULL OR expires_at > now() ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	out := []ProductAccessEntry{}
	for i := range grants {
		g := grants[i]
		if !authz.GrantMatches(&g, *target) {
			continue
		}
		level, effective := g.Level, true
		if g.BoundedBy != "" {
			level = model.LevelViewer
			effective = r.ownedBy(g.BoundedBy)[productID]
		}
		out = append(out, ProductAccessEntry{GrantID: g.ID, Level: level, TeamIDs: g.TeamIDs, UserIDs: g.UserIDs,
			Effective: effective, Grant: &g})
	}
	return out, r.err
}

// MatchingProducts returns the ids of the products a grant would cover (BoundedBy applied).
func (s *Store) MatchingProducts(ctx context.Context, g *model.AccessGrant) ([]string, error) {
	r, err := s.newResolver(ctx)
	if err != nil {
		return nil, err
	}
	var bound map[string]bool
	if g.BoundedBy != "" {
		bound = r.ownedBy(g.BoundedBy)
	}
	out := []string{}
	for _, p := range r.products {
		if bound != nil && !bound[p.ID] {
			continue
		}
		if authz.GrantMatches(g, p) {
			out = append(out, p.ID)
		}
	}
	return out, r.err
}

// ProductTitles maps every product id to its display name (or name).
func (s *Store) ProductTitles(ctx context.Context) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, CASE WHEN display_name <> '' THEN display_name ELSE name END FROM products")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		out[id] = title
	}
	return out, rows.Err()
}

// MarkNoAccess sets NoAccess on enabled members and guests that no access grant gives any
// product. One resolver (one product list) serves the whole page.
func (s *Store) MarkNoAccess(ctx context.Context, users []model.User) error {
	var r *accessResolver
	now := time.Now()
	for i := range users {
		u := &users[i]
		if (u.Role != model.GlobalMember && u.Role != model.GlobalGuest) || u.Disabled || u.Expired(now) {
			continue
		}
		if r == nil {
			var err error
			if r, err = s.newResolver(ctx); err != nil {
				return err
			}
		}
		teams, err := s.TeamsOf(ctx, u.ID, u.Groups)
		if err != nil {
			return err
		}
		levels, err := r.resolve(u, teams)
		if err != nil {
			return err
		}
		u.NoAccess = len(levels) == 0
	}
	return nil
}
