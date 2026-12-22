package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/avalokhq/avalok/internal/model"
)

// ---- products ----
//
// A product's members are the sources matched by any of its rules. Rules compile to label
// selectors over effective labels (model.ProductRule.Compile), so SQL filtering here and
// access checks in authz use the same matcher.

const productCols = `p.id, p.name, p.display_name, p.description, p.labels, p.owner_teams, p.owner_users, p.viewer_users, p.created_by, p.created_at, p.updated_at`

// maxProducts caps the product list (it is not paginated).
const maxProducts = 1000

// MaxProductRules caps the rules of one product.
const MaxProductRules = 500

func scanProduct(row pgx.Row) (*model.Product, error) {
	var p model.Product
	var labels []byte
	if err := row.Scan(&p.ID, &p.Name, &p.DisplayName, &p.Description, &labels, &p.OwnerTeams, &p.OwnerUsers, &p.ViewerUsers, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(labels, &p.Labels)
	if p.Labels == nil {
		p.Labels = model.Labels{}
	}
	normalizeProductPeople(&p)
	p.Rules = []model.ProductRule{}
	return &p, nil
}

// ProductFilter filters ListProducts.
type ProductFilter struct {
	Q   string
	Vis Visibility
	// Teams are the caller's teams and UserID the caller: products they own or are assigned
	// to are listed even with no visible members.
	Teams  []string
	UserID string
}

// ListProducts returns the products the caller can see (admins: all; others: products with a
// visible member or owned by one of their teams), with rules and stats over visible sources.
func (s *Store) ListProducts(ctx context.Context, f ProductFilter) ([]model.Product, error) {
	b := &sqlBuilder{}
	searchFilter(b, "(lower(p.name) || ' ' || lower(p.display_name))", f.Q)
	rows, err := s.pool.Query(ctx, "SELECT "+productCols+" FROM products p"+b.clause()+" ORDER BY p.name LIMIT "+fmt.Sprint(maxProducts), b.args...)
	if err != nil {
		return nil, err
	}
	var all []*model.Product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachRules(ctx, all); err != nil {
		return nil, err
	}
	if err := s.attachStats(ctx, all, f.Vis); err != nil {
		return nil, err
	}
	out := []model.Product{}
	for _, p := range all {
		if f.Vis.All || p.Stats.Sources > 0 || overlaps(p.OwnerTeams, f.Teams) || (f.UserID != "" && (contains(p.OwnerUsers, f.UserID) || contains(p.ViewerUsers, f.UserID))) {
			out = append(out, *p)
		}
	}
	return out, nil
}

// GetProduct returns a product with its rules (target names resolved), without stats.
func (s *Store) GetProduct(ctx context.Context, id string) (*model.Product, error) {
	p, err := scanProduct(s.pool.QueryRow(ctx, "SELECT "+productCols+" FROM products p WHERE p.id=$1", id))
	if err != nil {
		return nil, err
	}
	if err := s.attachRules(ctx, []*model.Product{p}); err != nil {
		return nil, err
	}
	return p, nil
}

// GetProductByName returns a product by its unique name.
func (s *Store) GetProductByName(ctx context.Context, name string) (*model.Product, error) {
	var id string
	if err := s.pool.QueryRow(ctx, "SELECT id FROM products WHERE name=$1", name).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	return s.GetProduct(ctx, id)
}

// ProductStats fills p.Stats and each rule's Matches over sources visible through vis.
func (s *Store) ProductStats(ctx context.Context, p *model.Product, vis Visibility) error {
	if err := s.attachStats(ctx, []*model.Product{p}, vis); err != nil {
		return err
	}
	if len(p.Rules) == 0 {
		return nil
	}
	b := &sqlBuilder{}
	visPred := vis.predicate(b, "s.effective_labels")
	var parts []string
	for i, r := range p.Rules {
		sel, ok := r.Compile()
		if !ok {
			continue
		}
		parts = append(parts, fmt.Sprintf("SELECT %d, count(*) FROM v s WHERE %s", i, selectorSQL(b, "s.effective_labels", sel)))
	}
	if len(parts) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, "WITH v AS (SELECT s.effective_labels FROM sources s WHERE "+visPred+") "+strings.Join(parts, " UNION ALL "), b.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i, n int
		if err := rows.Scan(&i, &n); err != nil {
			return err
		}
		p.Rules[i].Matches = n
	}
	return rows.Err()
}

// ProductSelectors returns the compiled rules of the given products, keyed by product id.
// A product without usable rules maps to an empty (non-nil) slice: it has no members.
func (s *Store) ProductSelectors(ctx context.Context, ids []string) (map[string][]model.Selector, error) {
	ps := make([]*model.Product, 0, len(ids))
	for _, id := range ids {
		ps = append(ps, &model.Product{ID: id})
	}
	if err := s.attachRules(ctx, ps); err != nil {
		return nil, err
	}
	out := make(map[string][]model.Selector, len(ps))
	for _, p := range ps {
		out[p.ID] = model.CompileRules(p.Rules)
	}
	return out, nil
}

// CreateProduct inserts a product and its rules.
func (s *Store) CreateProduct(ctx context.Context, p *model.Product) error {
	if p.ID == "" {
		p.ID = NewID("prod")
	}
	normalizeProductPeople(p)
	return s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO products (id, name, display_name, description, labels, owner_teams, owner_users, viewer_users, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING created_at, updated_at`,
			p.ID, p.Name, p.DisplayName, p.Description, toJSON(p.Labels), p.OwnerTeams, p.OwnerUsers, p.ViewerUsers, p.CreatedBy).Scan(&p.CreatedAt, &p.UpdatedAt)
		if err != nil {
			return mapErr(err)
		}
		return writeRules(ctx, tx, p.ID, p.Rules)
	})
}

// UpdateProduct replaces the product's fields and rules.
func (s *Store) UpdateProduct(ctx context.Context, p *model.Product) error {
	normalizeProductPeople(p)
	return s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE products SET name=$2, display_name=$3, description=$4, labels=$5, owner_teams=$6,
			owner_users=$7, viewer_users=$8, updated_at=now()
			WHERE id=$1 RETURNING updated_at`, p.ID, p.Name, p.DisplayName, p.Description, toJSON(p.Labels), p.OwnerTeams,
			p.OwnerUsers, p.ViewerUsers).Scan(&p.UpdatedAt)
		if err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM product_rules WHERE product_id=$1", p.ID); err != nil {
			return err
		}
		return writeRules(ctx, tx, p.ID, p.Rules)
	})
}

// DeleteProduct deletes a product; its rules and product policies go with it.
func (s *Store) DeleteProduct(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM products WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ProductPolicyCount counts access policies that grant a role on the product.
func (s *Store) ProductPolicyCount(ctx context.Context, id string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM access_policies WHERE product_id=$1", id).Scan(&n)
	return n, err
}

// CountOutside counts sources matched by sel that are NOT visible through vis (used to stop
// product owners adding sources they can't edit).
func (s *Store) CountOutside(ctx context.Context, sel model.Selector, vis Visibility) (int, error) {
	if vis.All {
		return 0, nil
	}
	b := &sqlBuilder{}
	match := selectorSQL(b, "s.effective_labels", sel)
	visPred := vis.predicate(b, "s.effective_labels")
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM sources s WHERE "+match+" AND NOT "+visPred, b.args...).Scan(&n)
	return n, err
}

func writeRules(ctx context.Context, tx pgx.Tx, productID string, rules []model.ProductRule) error {
	for i := range rules {
		r := &rules[i]
		r.ID = NewID("rule")
		var sel any
		if r.Selector != nil {
			sel = toJSON(r.Selector)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO product_rules (id, product_id, position, kind, connection_id, agent_id, service_id, source_id, namespace, selector, note)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			r.ID, productID, i, r.Kind, nullable(r.ConnectionID), nullable(r.AgentID), nullable(r.ServiceID), nullable(r.SourceID), r.Namespace, sel, r.Note); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// attachRules loads the rules of ps, with the name of what each rule points at.
func (s *Store) attachRules(ctx context.Context, ps []*model.Product) error {
	if len(ps) == 0 {
		return nil
	}
	ids := make([]string, len(ps))
	byID := make(map[string]*model.Product, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
		byID[p.ID] = p
		p.Rules = []model.ProductRule{}
	}
	rows, err := s.pool.Query(ctx, `SELECT r.product_id, r.id, r.kind, coalesce(r.connection_id,''), coalesce(r.agent_id,''), coalesce(r.service_id,''),
			coalesce(r.source_id,''), r.namespace, r.selector, r.note,
			coalesce(src.name, sv.name, a.name, c.name, '')
		FROM product_rules r
			LEFT JOIN connections c ON c.id = r.connection_id
			LEFT JOIN agents a ON a.id = r.agent_id
			LEFT JOIN services sv ON sv.id = r.service_id
			LEFT JOIN sources src ON src.id = r.source_id
		WHERE r.product_id = ANY($1) ORDER BY r.product_id, r.position`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var r model.ProductRule
		var sel []byte
		if err := rows.Scan(&pid, &r.ID, &r.Kind, &r.ConnectionID, &r.AgentID, &r.ServiceID, &r.SourceID, &r.Namespace, &sel, &r.Note, &r.TargetName); err != nil {
			return err
		}
		if len(sel) > 0 && string(sel) != "null" {
			var x model.Selector
			if err := json.Unmarshal(sel, &x); err != nil {
				continue // corrupted selector: drop the rule (fail closed)
			}
			r.Selector = &x
		}
		if p := byID[pid]; p != nil {
			p.Rules = append(p.Rules, r)
		}
	}
	return rows.Err()
}

// attachStats sets Stats on every product: visible member sources, distinct services, and
// counts per kind and per health, in one round trip.
func (s *Store) attachStats(ctx context.Context, ps []*model.Product, vis Visibility) error {
	b := &sqlBuilder{}
	visPred := vis.predicate(b, "s.effective_labels")
	var parts []string
	for i, p := range ps {
		p.Stats = &model.ProductStats{Kinds: map[string]int{}, Health: map[string]int{}}
		sels := model.CompileRules(p.Rules)
		if len(sels) == 0 {
			continue
		}
		pred := Visibility{Selectors: sels}.predicate(b, "s.effective_labels")
		parts = append(parts, fmt.Sprintf(`SELECT %d AS i, s.kind, s.health, GROUPING(s.kind) AS gk, GROUPING(s.health) AS gh, count(*), count(DISTINCT s.service_id)
			FROM v s WHERE %s GROUP BY GROUPING SETS ((s.kind), (s.health), ())`, i, pred))
	}
	if len(parts) == 0 {
		return nil
	}
	query := `WITH v AS (SELECT s.kind, coalesce(s.status ->> 'health', 'unknown') AS health, s.service_id, s.effective_labels
		FROM sources s WHERE ` + visPred + `) ` + strings.Join(parts, " UNION ALL ")
	rows, err := s.pool.Query(ctx, query, b.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i, gk, gh, n, services int
		var kind, health *string
		if err := rows.Scan(&i, &kind, &health, &gk, &gh, &n, &services); err != nil {
			return err
		}
		st := ps[i].Stats
		switch {
		case gk == 1 && gh == 1: // grand total
			st.Sources, st.Services = n, services
		case gk == 0 && kind != nil:
			st.Kinds[*kind] = n
		case gh == 0 && health != nil:
			st.Health[*health] = n
		}
	}
	return rows.Err()
}

func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func normalizeProductPeople(p *model.Product) {
	if p.OwnerTeams == nil {
		p.OwnerTeams = []string{}
	}
	if p.OwnerUsers == nil {
		p.OwnerUsers = []string{}
	}
	if p.ViewerUsers == nil {
		p.ViewerUsers = []string{}
	}
}

// ProductAssignment is a product a user is assigned to, and whether as an owner.
type ProductAssignment struct {
	ProductID string
	Name      string
	Owner     bool
}

// AssignedProducts returns the products userID may view (viewer_users) and, when owners is
// set, the products they own directly or through one of their teams.
func (s *Store) AssignedProducts(ctx context.Context, userID string, teams []string, owners bool) ([]ProductAssignment, error) {
	if teams == nil {
		teams = []string{}
	}
	rows, err := s.pool.Query(ctx, `SELECT id, CASE WHEN display_name <> '' THEN display_name ELSE name END,
			$3 AND ($1 = ANY(owner_users) OR owner_teams && $2::text[])
		FROM products
		WHERE $1 = ANY(viewer_users) OR ($3 AND ($1 = ANY(owner_users) OR owner_teams && $2::text[]))
		ORDER BY name`, userID, teams, owners)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProductAssignment
	for rows.Next() {
		var a ProductAssignment
		if err := rows.Scan(&a.ProductID, &a.Name, &a.Owner); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
