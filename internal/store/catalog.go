package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/avalokhq/avalok/internal/model"
)

// ---- connections ----

const connCols = `id, name, kind, description, config, secret, secret_keys, labels, status, created_at, updated_at`

func (s *Store) scanConnection(row pgx.Row, withSecret bool) (*model.Connection, error) {
	var c model.Connection
	var cfg, labels, status []byte
	var secret string
	if err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Description, &cfg, &secret, &c.SecretKeys, &labels, &status, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(cfg, &c.Config)
	_ = json.Unmarshal(labels, &c.Labels)
	_ = json.Unmarshal(status, &c.Status)
	if c.Config == nil {
		c.Config = map[string]any{}
	}
	if withSecret {
		m, err := s.box.DecryptMap(secret, "connection:"+c.ID)
		if err != nil {
			return nil, fmt.Errorf("connection %s: %w", c.Name, err)
		}
		c.Secret = m
	}
	return &c, nil
}

// ListConnections returns connections without secrets.
func (s *Store) ListConnections(ctx context.Context, q string, p PageReq) (*model.Page[model.Connection], error) {
	b := &sqlBuilder{}
	searchFilter(b, "lower(name)", q)
	total, err := s.count(ctx, "connections", b)
	if err != nil {
		return nil, err
	}
	var after string
	var afterID string
	if decodeCursor(p.Cursor, &after, &afterID) {
		b.add("(name, id) > (" + b.arg(after) + ", " + b.arg(afterID) + ")")
	}
	rows, err := s.pool.Query(ctx, "SELECT "+connCols+" FROM connections"+b.clause()+" ORDER BY name, id LIMIT "+fmt.Sprint(p.limit()+1), b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &model.Page[model.Connection]{Items: []model.Connection{}, Total: total}
	for rows.Next() {
		c, err := s.scanConnection(rows, false)
		if err != nil {
			return nil, err
		}
		page.Items = append(page.Items, *c)
	}
	if len(page.Items) > p.limit() {
		page.Items = page.Items[:p.limit()]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = encodeCursor(last.Name, last.ID)
	}
	return page, rows.Err()
}

// AllConnections returns every connection including decrypted secrets (worker/hub use).
func (s *Store) AllConnections(ctx context.Context) ([]*model.Connection, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+connCols+" FROM connections ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Connection
	for rows.Next() {
		c, err := s.scanConnection(rows, true)
		if err != nil {
			s.log.Error("skipping connection with unreadable secret", "error", err)
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetConnection returns a connection; withSecret decrypts its secret fields.
func (s *Store) GetConnection(ctx context.Context, id string, withSecret bool) (*model.Connection, error) {
	return s.scanConnection(s.pool.QueryRow(ctx, "SELECT "+connCols+" FROM connections WHERE id=$1", id), withSecret)
}

// CreateConnection inserts c (ID generated when empty). c.Secret is encrypted.
func (s *Store) CreateConnection(ctx context.Context, c *model.Connection) error {
	if c.ID == "" {
		c.ID = NewID("conn")
	}
	enc, keys, err := s.sealSecret(c.Secret, "connection:"+c.ID)
	if err != nil {
		return err
	}
	c.SecretKeys = keys
	err = s.pool.QueryRow(ctx, `INSERT INTO connections (id, name, kind, description, config, secret, secret_keys, labels)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at, updated_at`,
		c.ID, c.Name, c.Kind, c.Description, toJSON(c.Config), enc, keys, toJSON(c.Labels)).Scan(&c.CreatedAt, &c.UpdatedAt)
	return mapErr(err)
}

// UpdateConnection replaces name/description/config/labels and the merged secret, then
// recomputes effective labels of its sources.
func (s *Store) UpdateConnection(ctx context.Context, c *model.Connection) error {
	enc, keys, err := s.sealSecret(c.Secret, "connection:"+c.ID)
	if err != nil {
		return err
	}
	c.SecretKeys = keys
	return s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE connections SET name=$2, description=$3, config=$4, secret=$5, secret_keys=$6, labels=$7, updated_at=now()
			WHERE id=$1 RETURNING updated_at`, c.ID, c.Name, c.Description, toJSON(c.Config), enc, keys, toJSON(c.Labels)).Scan(&c.UpdatedAt)
		if err != nil {
			return mapErr(err)
		}
		return refreshEffectiveLabels(ctx, tx, "s.connection_id = $1", c.ID)
	})
}

// DeleteConnection deletes a connection. Without cascade it fails with *InUseError when
// sources reference it.
func (s *Store) DeleteConnection(ctx context.Context, id string, cascade bool) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM sources WHERE connection_id=$1", id).Scan(&n); err != nil {
			return err
		}
		if n > 0 && !cascade {
			return &InUseError{What: "sources", Count: n}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM sources WHERE connection_id=$1", id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM connections WHERE id=$1", id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return mapErr(err)
	})
}

// SetConnectionStatus records a health result.
func (s *Store) SetConnectionStatus(ctx context.Context, id string, st model.Status) error {
	_, err := s.pool.Exec(ctx, "UPDATE connections SET status=$2 WHERE id=$1", id, toJSON(st))
	return err
}

func (s *Store) sealSecret(m map[string]string, aad string) (string, []string, error) {
	keys := make([]string, 0, len(m))
	clean := map[string]string{}
	for k, v := range m {
		if v != "" {
			clean[k] = v
			keys = append(keys, k)
		}
	}
	enc, err := s.box.EncryptMap(clean, aad)
	return enc, sortStrings(keys), err
}

// ---- services ----

const serviceCols = `sv.id, sv.name, sv.display_name, sv.description, sv.labels, sv.origin, sv.status, sv.created_at, sv.updated_at`

func scanService(row pgx.Row, extra ...any) (*model.Service, error) {
	var sv model.Service
	var labels, status []byte
	dst := append([]any{&sv.ID, &sv.Name, &sv.DisplayName, &sv.Description, &labels, &sv.Origin, &status, &sv.CreatedAt, &sv.UpdatedAt}, extra...)
	if err := row.Scan(dst...); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(labels, &sv.Labels)
	_ = json.Unmarshal(status, &sv.Status)
	if sv.Labels == nil {
		sv.Labels = model.Labels{}
	}
	return &sv, nil
}

// ServiceFilter filters ListServices.
type ServiceFilter struct {
	Q      string
	Labels []string
	Health string
	Origin string
	Sort   string // name (default) | health | updated
	Vis    Visibility
	// Groups keeps services that have a visible source with each label key=value (the catalog's
	// grouped view). An empty value means the "no value" group: a visible source without the
	// key, or no visible sources at all.
	Groups []model.GroupFilter
	// Product keeps services with a visible source in the product (its compiled rules); counts
	// then only include those sources.
	Product *ProductScope
	// NoProduct keeps services none of whose visible sources is in any of these products.
	NoProduct *ProductScope
}

// ProductScope is the compiled rules of one or more products; no selectors = no members.
type ProductScope struct {
	Selectors []model.Selector
}

func (p *ProductScope) predicate(b *sqlBuilder, col string) string {
	return Visibility{Selectors: p.Selectors}.predicate(b, col)
}

// productFilter adds Product / NoProduct to b; vis is the rendered visibility over alias s.
func productFilter(b *sqlBuilder, vis string, f ServiceFilter) {
	if f.Product != nil {
		b.add("EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id AND " + vis + " AND " + f.Product.predicate(b, "s.effective_labels") + ")")
	}
	if f.NoProduct != nil && len(f.NoProduct.Selectors) > 0 {
		b.add("NOT EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id AND " + vis + " AND " + f.NoProduct.predicate(b, "s.effective_labels") + ")")
	}
}

// groupFilter adds Groups to b; vis is the rendered visibility predicate over alias s.
func groupFilter(b *sqlBuilder, vis string, groups []model.GroupFilter) {
	for _, g := range groups {
		key := b.arg(g.Key)
		if g.Value == "" {
			b.add("(EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id AND " + vis + " AND NOT (s.effective_labels ? " + key + "))" +
				" OR NOT EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id AND " + vis + "))")
			continue
		}
		b.add("EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id AND " + vis + " AND s.effective_labels ->> " + key + " = " + b.arg(g.Value) + ")")
	}
}

// Limits on the grouped catalog view.
const (
	maxGroups    = 500
	maxSubgroups = 200
)

// ServiceGroups counts the services in each value of label key by (and of then, inside each,
// when set), using the labels of their visible sources. A service with sources in several
// environments is counted in each. Filters other than Groups apply as in ListServices.
func (s *Store) ServiceGroups(ctx context.Context, f ServiceFilter, by, then string) ([]model.ServiceGroup, error) {
	b := &sqlBuilder{}
	vis := f.Vis.predicate(b, "s.effective_labels")
	g1 := "coalesce(s.effective_labels ->> " + b.arg(by) + ", '')"
	g2 := "''"
	if then != "" {
		g2 = "coalesce(s.effective_labels ->> " + b.arg(then) + ", '')"
	}
	if !f.Vis.All {
		b.add("s.id IS NOT NULL")
	}
	searchFilter(b, "(lower(sv.name) || ' ' || lower(sv.display_name))", f.Q)
	labelFilter(b, "sv.labels", f.Labels)
	if f.Health != "" {
		b.add("sv.status->>'health' = " + b.arg(f.Health))
	}
	if f.Origin != "" {
		b.add("sv.origin = " + b.arg(f.Origin))
	}
	groupFilter(b, vis, f.Groups)
	productFilter(b, vis, f)
	if f.Product != nil {
		// Only the product's sources decide which group a service is in.
		vis = "(" + vis + " AND " + f.Product.predicate(b, "s.effective_labels") + ")"
	}
	query := `SELECT g1, coalesce(g2, ''), GROUPING(g2), count(DISTINCT id) FROM (
		SELECT sv.id, ` + g1 + ` AS g1, ` + g2 + ` AS g2
		FROM services sv LEFT JOIN sources s ON s.service_id = sv.id AND ` + vis + b.clause() + `
	) t GROUP BY GROUPING SETS ((g1), (g1, g2)) ORDER BY g1 = '', g1, g2 = '', g2`
	rows, err := s.pool.Query(ctx, query, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ServiceGroup{}
	index := map[string]int{}
	type child struct {
		parent string
		g      model.ServiceGroup
	}
	var children []child
	for rows.Next() {
		var v1, v2 string
		var sub, n int
		if err := rows.Scan(&v1, &v2, &sub, &n); err != nil {
			return nil, err
		}
		if sub == 1 { // the (g1) set: totals per first-level value
			if len(out) < maxGroups {
				index[v1] = len(out)
				out = append(out, model.ServiceGroup{Value: v1, Count: n})
			}
			continue
		}
		if then != "" {
			children = append(children, child{v1, model.ServiceGroup{Value: v2, Count: n}})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range children {
		if i, ok := index[c.parent]; ok && len(out[i].Children) < maxSubgroups {
			out[i].Children = append(out[i].Children, c.g)
		}
	}
	return out, nil
}

// ListServices lists services that have at least one visible source (all for admins).
// SourceCount counts only visible sources.
func (s *Store) ListServices(ctx context.Context, f ServiceFilter, p PageReq) (*model.Page[model.Service], error) {
	b := &sqlBuilder{}
	vis := f.Vis.predicate(b, "s.effective_labels")
	if !f.Vis.All {
		b.add("EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id AND " + vis + ")")
	}
	searchFilter(b, "(lower(sv.name) || ' ' || lower(sv.display_name))", f.Q)
	labelFilter(b, "sv.labels", f.Labels)
	if f.Health != "" {
		b.add("sv.status->>'health' = " + b.arg(f.Health))
	}
	if f.Origin != "" {
		b.add("sv.origin = " + b.arg(f.Origin))
	}
	groupFilter(b, vis, f.Groups)
	productFilter(b, vis, f)
	total, err := s.count(ctx, "services sv", b)
	if err != nil {
		return nil, err
	}
	// Rendered after the count: its args must not reach the count query.
	countVis := vis
	if f.Product != nil {
		countVis = "(" + vis + " AND " + f.Product.predicate(b, "s.effective_labels") + ")"
	}
	countExpr := "(SELECT count(*) FROM sources s WHERE s.service_id = sv.id AND " + countVis + ")"

	// Keyset pagination on (sortKey, id).
	sortExpr, desc := "sv.name", false
	switch f.Sort {
	case "health":
		sortExpr = "(CASE sv.status->>'health' WHEN 'down' THEN 0 WHEN 'degraded' THEN 1 WHEN 'unknown' THEN 2 ELSE 3 END)::text || sv.name"
	case "updated":
		sortExpr, desc = "to_char(sv.updated_at AT TIME ZONE 'UTC', 'YYYYMMDDHH24MISSUS')", true
	}
	var afterKey, afterID string
	if decodeCursor(p.Cursor, &afterKey, &afterID) {
		op := ">"
		if desc {
			op = "<"
		}
		b.add("(" + sortExpr + ", sv.id) " + op + " (" + b.arg(afterKey) + ", " + b.arg(afterID) + ")")
	}
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	query := "SELECT " + serviceCols + ", " + countExpr + ", " + sortExpr + " FROM services sv" + b.clause() +
		" ORDER BY " + sortExpr + " " + dir + ", sv.id " + dir + " LIMIT " + fmt.Sprint(p.limit()+1)
	rows, err := s.pool.Query(ctx, query, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &model.Page[model.Service]{Items: []model.Service{}, Total: total}
	var keys []string
	for rows.Next() {
		var key string
		var count int
		sv, err := scanService(rows, &count, &key)
		if err != nil {
			return nil, err
		}
		sv.SourceCount = count
		page.Items = append(page.Items, *sv)
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.Items) > p.limit() {
		page.Items = page.Items[:p.limit()]
		page.NextCursor = encodeCursor(keys[p.limit()-1], page.Items[p.limit()-1].ID)
	}
	return page, nil
}

// GetService returns a service with its visible source count.
func (s *Store) GetService(ctx context.Context, id string, vis Visibility) (*model.Service, error) {
	b := &sqlBuilder{}
	b.arg(id)
	pred := vis.predicate(b, "s.effective_labels")
	var count int
	sv, err := scanService(s.pool.QueryRow(ctx, "SELECT "+serviceCols+", (SELECT count(*) FROM sources s WHERE s.service_id = sv.id AND "+pred+") FROM services sv WHERE sv.id=$1", b.args...), &count)
	if err != nil {
		return nil, err
	}
	if !vis.All && count == 0 {
		return nil, ErrNotFound // like ListServices: only services with a visible source
	}
	sv.SourceCount = count
	return sv, nil
}

// GetServiceByName returns a service by unique name.
func (s *Store) GetServiceByName(ctx context.Context, name string) (*model.Service, error) {
	var count int
	return scanService(s.pool.QueryRow(ctx, "SELECT "+serviceCols+", 0 FROM services sv WHERE sv.name=$1", name), &count)
}

// CreateService inserts a service.
func (s *Store) CreateService(ctx context.Context, sv *model.Service) error {
	if sv.ID == "" {
		sv.ID = NewID("svc")
	}
	if sv.Origin == "" {
		sv.Origin = model.OriginManual
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO services (id, name, display_name, description, labels, origin) VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING created_at, updated_at`, sv.ID, sv.Name, sv.DisplayName, sv.Description, toJSON(sv.Labels), sv.Origin).Scan(&sv.CreatedAt, &sv.UpdatedAt)
	return mapErr(err)
}

// UpdateService updates editable fields and refreshes effective labels of its sources.
func (s *Store) UpdateService(ctx context.Context, sv *model.Service) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE services SET name=$2, display_name=$3, description=$4, labels=$5, updated_at=now() WHERE id=$1 RETURNING updated_at`,
			sv.ID, sv.Name, sv.DisplayName, sv.Description, toJSON(sv.Labels)).Scan(&sv.UpdatedAt)
		if err != nil {
			return mapErr(err)
		}
		return refreshEffectiveLabels(ctx, tx, "s.service_id = $1", sv.ID)
	})
}

// DeleteService deletes a service; cascade also deletes its sources, otherwise they're detached.
func (s *Store) DeleteService(ctx context.Context, id string, cascade bool) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if cascade {
			if _, err := tx.Exec(ctx, "DELETE FROM sources WHERE service_id=$1", id); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, "UPDATE sources SET service_id=NULL, updated_at=now() WHERE service_id=$1", id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM services WHERE id=$1", id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return refreshEffectiveLabels(ctx, tx, "s.service_id IS NULL AND s.effective_labels ? 'avalok.io/service'")
	})
}

// EnsureService returns the service with name, creating it with labels/origin when missing.
func (s *Store) EnsureService(ctx context.Context, name string, labels model.Labels, origin model.Origin) (*model.Service, error) {
	sv, err := s.GetServiceByName(ctx, name)
	if err == nil {
		return sv, nil
	}
	if err != ErrNotFound {
		return nil, err
	}
	sv = &model.Service{Name: name, Labels: labels, Origin: origin}
	if err := s.CreateService(ctx, sv); err != nil {
		if existing, gerr := s.GetServiceByName(ctx, name); gerr == nil {
			return existing, nil // lost a race with another worker
		}
		return nil, err
	}
	return sv, nil
}

// RefreshServiceHealth rolls source health up to services: down if all sources are down,
// degraded if any source is degraded/down, ok if all ok, unknown otherwise.
func (s *Store) RefreshServiceHealth(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		WITH agg AS (
			SELECT service_id,
				count(*) AS total,
				count(*) FILTER (WHERE status->>'health' = 'ok') AS ok,
				count(*) FILTER (WHERE status->>'health' = 'down') AS down,
				count(*) FILTER (WHERE status->>'health' = 'degraded') AS degraded
			FROM sources WHERE service_id IS NOT NULL GROUP BY service_id
		)
		UPDATE services sv SET status = jsonb_build_object(
			'health', CASE
				WHEN agg.down = agg.total THEN 'down'
				WHEN agg.down > 0 OR agg.degraded > 0 THEN 'degraded'
				WHEN agg.ok = agg.total THEN 'ok'
				ELSE 'unknown' END,
			'message', CASE WHEN agg.down > 0 OR agg.degraded > 0
				THEN (agg.down + agg.degraded)::text || ' of ' || agg.total::text || ' sources unhealthy' ELSE '' END,
			'checked_at', to_jsonb(now()))
		FROM agg WHERE agg.service_id = sv.id`)
	return err
}

// ---- sources ----

const sourceCols = `s.id, s.name, s.kind, coalesce(s.service_id,''), coalesce(s.connection_id,''), coalesce(s.agent_id,''), s.config, s.labels,
	s.effective_labels, s.origin, coalesce(s.discovery_key,''), s.status, s.created_at, s.updated_at`

func scanSource(row pgx.Row) (*model.Source, error) {
	var src model.Source
	var cfg, labels, eff, status []byte
	if err := row.Scan(&src.ID, &src.Name, &src.Kind, &src.ServiceID, &src.ConnectionID, &src.AgentID, &cfg, &labels, &eff,
		&src.Origin, &src.DiscoveryKey, &status, &src.CreatedAt, &src.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(cfg, &src.Config)
	_ = json.Unmarshal(labels, &src.Labels)
	_ = json.Unmarshal(eff, &src.EffectiveLabels)
	_ = json.Unmarshal(status, &src.Status)
	if src.Config == nil {
		src.Config = map[string]any{}
	}
	if src.Labels == nil {
		src.Labels = model.Labels{}
	}
	return &src, nil
}

// SourceFilter filters ListSources.
type SourceFilter struct {
	Q            string
	ServiceID    string
	ConnectionID string
	AgentID      string
	Kind         string
	Labels       []string
	Health       string
	Browsable    bool
	Vis          Visibility
	// Product keeps only members of a product.
	Product *ProductScope
	// Sort is "name" (default) or "service": grouped by service name, sources without a
	// service last, then by name.
	Sort string
}

// sourceServiceKey orders sources by service; "1" sorts sources without a service last.
const sourceServiceKey = "(CASE WHEN s.effective_labels ? '" + model.LabelService + "' THEN '0' || (s.effective_labels ->> '" + model.LabelService + "') ELSE '1' END)"

// ListSources lists visible sources ordered by name, or by service then name.
func (s *Store) ListSources(ctx context.Context, f SourceFilter, p PageReq) (*model.Page[model.Source], error) {
	b := &sqlBuilder{}
	b.add(f.Vis.predicate(b, "s.effective_labels"))
	// Search matches the source name and its service name.
	searchFilter(b, "(lower(s.name) || ' ' || lower(coalesce(s.effective_labels ->> '"+model.LabelService+"', '')))", f.Q)
	if f.ServiceID != "" {
		b.add("s.service_id = " + b.arg(f.ServiceID))
	}
	if f.ConnectionID != "" {
		b.add("s.connection_id = " + b.arg(f.ConnectionID))
	}
	if f.AgentID != "" {
		b.add("s.agent_id = " + b.arg(f.AgentID))
	}
	if f.Kind != "" {
		b.add("s.kind = " + b.arg(f.Kind))
	}
	if f.Health != "" {
		b.add("s.status->>'health' = " + b.arg(f.Health))
	}
	if f.Browsable {
		b.add("s.kind IN ('object-prefix','file','iis')")
	}
	labelFilter(b, "s.effective_labels", f.Labels)
	if f.Product != nil {
		b.add(f.Product.predicate(b, "s.effective_labels"))
	}
	total, err := s.count(ctx, "sources s", b)
	if err != nil {
		return nil, err
	}
	byService := f.Sort == "service"
	order := "s.name, s.id"
	var afterKey, afterName, afterID string
	if byService {
		order = sourceServiceKey + ", s.name, s.id"
		if decodeCursor(p.Cursor, &afterKey, &afterName, &afterID) {
			b.add("(" + order + ") > (" + b.arg(afterKey) + ", " + b.arg(afterName) + ", " + b.arg(afterID) + ")")
		}
	} else if decodeCursor(p.Cursor, &afterName, &afterID) {
		b.add("(s.name, s.id) > (" + b.arg(afterName) + ", " + b.arg(afterID) + ")")
	}
	rows, err := s.pool.Query(ctx, "SELECT "+sourceCols+" FROM sources s"+b.clause()+" ORDER BY "+order+" LIMIT "+fmt.Sprint(p.limit()+1), b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &model.Page[model.Source]{Items: []model.Source{}, Total: total}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		page.Items = append(page.Items, *src)
	}
	if len(page.Items) > p.limit() {
		page.Items = page.Items[:p.limit()]
		last := page.Items[len(page.Items)-1]
		if byService {
			key := "1"
			if svc, ok := last.EffectiveLabels[model.LabelService]; ok {
				key = "0" + svc
			}
			page.NextCursor = encodeCursor(key, last.Name, last.ID)
		} else {
			page.NextCursor = encodeCursor(last.Name, last.ID)
		}
	}
	return page, rows.Err()
}

// GetSource returns one source.
func (s *Store) GetSource(ctx context.Context, id string) (*model.Source, error) {
	return scanSource(s.pool.QueryRow(ctx, "SELECT "+sourceCols+" FROM sources s WHERE s.id=$1", id))
}

// SourcesByIDs returns the given sources (missing ids are skipped).
func (s *Store) SourcesByIDs(ctx context.Context, ids []string) ([]*model.Source, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+sourceCols+" FROM sources s WHERE s.id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Source
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// AllSources streams every source to fn (worker health checks). Ordered by id.
func (s *Store) AllSources(ctx context.Context, fn func(*model.Source) error) error {
	rows, err := s.pool.Query(ctx, "SELECT "+sourceCols+" FROM sources s ORDER BY s.id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return err
		}
		if err := fn(src); err != nil {
			return err
		}
	}
	return rows.Err()
}

// CreateSource inserts a source and computes its effective labels.
func (s *Store) CreateSource(ctx context.Context, src *model.Source) error {
	if src.ID == "" {
		src.ID = NewID("src")
	}
	if src.Origin == "" {
		src.Origin = model.OriginManual
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		if err := insertSource(ctx, tx, src); err != nil {
			return err
		}
		if err := refreshEffectiveLabels(ctx, tx, "s.id = $1", src.ID); err != nil {
			return err
		}
		return reloadSource(ctx, tx, src)
	})
}

func insertSource(ctx context.Context, q querier, src *model.Source) error {
	var dk any
	if src.DiscoveryKey != "" {
		dk = src.DiscoveryKey
	}
	_, err := q.Exec(ctx, `INSERT INTO sources (id, name, kind, service_id, connection_id, agent_id, config, labels, origin, discovery_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		src.ID, src.Name, src.Kind, nullable(src.ServiceID), nullable(src.ConnectionID), nullable(src.AgentID),
		toJSON(src.Config), toJSON(src.Labels), src.Origin, dk)
	return mapErr(err)
}

func reloadSource(ctx context.Context, q querier, src *model.Source) error {
	fresh, err := scanSource(q.QueryRow(ctx, "SELECT "+sourceCols+" FROM sources s WHERE s.id=$1", src.ID))
	if err != nil {
		return err
	}
	*src = *fresh
	return nil
}

// UpdateSource updates name/service/config/labels.
func (s *Store) UpdateSource(ctx context.Context, src *model.Source) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sources SET name=$2, service_id=$3, config=$4, labels=$5, updated_at=now() WHERE id=$1`,
			src.ID, src.Name, nullable(src.ServiceID), toJSON(src.Config), toJSON(src.Labels))
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err := refreshEffectiveLabels(ctx, tx, "s.id = $1", src.ID); err != nil {
			return err
		}
		return reloadSource(ctx, tx, src)
	})
}

// DeleteSource deletes a source.
func (s *Store) DeleteSource(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM sources WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// SetSourceStatus records a health result and returns what was stored. A result that says the
// thing is gone keeps the first time it was found missing (missing_since); any other result
// clears it, so something that comes back is never removed.
func (s *Store) SetSourceStatus(ctx context.Context, id string, st model.Status) (model.Status, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `UPDATE sources SET status = CASE WHEN $3
			THEN $2::jsonb || jsonb_build_object('missing_since', coalesce(status->'missing_since', to_jsonb(now())))
			ELSE $2::jsonb END
		WHERE id=$1 RETURNING status`, id, toJSON(st), st.Gone).Scan(&raw)
	if err != nil {
		return model.Status{}, mapErr(err)
	}
	var out model.Status
	if err := json.Unmarshal(raw, &out); err != nil {
		return model.Status{}, err
	}
	return out, nil
}

// Removed is something deleted because what it reads no longer exists.
type Removed struct {
	Kind string // "source" or "service"
	ID   string
	Name string
}

// RemoveMissingSources deletes sources that checks have found missing since before cutoff, and
// the services they leave empty. Sources and services managed by CRDs are left to their
// resources. Product rules pointing at them go too (foreign keys).
func (s *Store) RemoveMissingSources(ctx context.Context, cutoff time.Time) ([]Removed, error) {
	var out []Removed
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM sources
			WHERE origin <> 'crd' AND status ? 'missing_since'
			  AND (status->>'missing_since')::timestamptz <= $1
			RETURNING id, name, coalesce(service_id, '')`, cutoff)
		if err != nil {
			return err
		}
		var services []string
		for rows.Next() {
			var r Removed
			var svc string
			if err := rows.Scan(&r.ID, &r.Name, &svc); err != nil {
				rows.Close()
				return err
			}
			r.Kind = "source"
			out = append(out, r)
			if svc != "" {
				services = append(services, svc)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		gone, err := deleteEmptiedServices(ctx, tx, services)
		out = append(out, gone...)
		return err
	})
	return out, err
}

// deleteEmptiedServices deletes those of ids that have no sources left (except CRD-managed ones).
func deleteEmptiedServices(ctx context.Context, tx pgx.Tx, ids []string) ([]Removed, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `DELETE FROM services sv
		WHERE sv.id = ANY($1) AND sv.origin <> 'crd'
		  AND NOT EXISTS (SELECT 1 FROM sources s WHERE s.service_id = sv.id)
		RETURNING sv.id, sv.name`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Removed
	for rows.Next() {
		r := Removed{Kind: "service"}
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReconcileResult reports what discovery changed. RemovedServices are services left empty by
// the deleted sources, which were deleted too.
type ReconcileResult struct {
	Created, Updated, Deleted int
	RemovedServices          []Removed
}

// ReconcileDiscovered makes the discovered sources of one owner (connection or agent) equal to
// items: new discovery keys are created (with their services), existing ones updated, and
// discovered sources whose key disappeared are deleted, with services they leave empty. Manual
// sources are never touched here; the health worker removes them when they are gone.
// serviceIDs maps each item index to its service id (may be "").
func (s *Store) ReconcileDiscovered(ctx context.Context, ownerCol, ownerID string, items []model.Source) (ReconcileResult, error) {
	if ownerCol != "connection_id" && ownerCol != "agent_id" {
		return ReconcileResult{}, fmt.Errorf("invalid owner column %q", ownerCol)
	}
	var res ReconcileResult
	err := s.tx(ctx, func(tx pgx.Tx) error {
		existing := map[string]string{} // discovery key -> id
		rows, err := tx.Query(ctx, "SELECT id, discovery_key FROM sources WHERE "+ownerCol+" = $1 AND origin = 'discovered'", ownerID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, key string
			if err := rows.Scan(&id, &key); err != nil {
				rows.Close()
				return err
			}
			existing[key] = id
		}
		rows.Close()

		seen := map[string]bool{}
		for i := range items {
			it := &items[i]
			it.Origin = model.OriginDiscovered
			seen[it.DiscoveryKey] = true
			if id, ok := existing[it.DiscoveryKey]; ok {
				// Keep user edits to labels/service; refresh config and discovered labels.
				tag, err := tx.Exec(ctx, `UPDATE sources SET name=$2, config=$3, labels = labels || $4::jsonb,
					service_id = coalesce(service_id, $5), updated_at=now()
					WHERE id=$1 AND (name <> $2 OR config <> $3::jsonb OR NOT labels @> $4::jsonb OR (service_id IS NULL AND $5::text IS NOT NULL))`,
					id, it.Name, toJSON(it.Config), toJSON(it.Labels), nullable(it.ServiceID))
				if err != nil {
					return err
				}
				if tag.RowsAffected() > 0 {
					res.Updated++
				}
				continue
			}
			it.ID = NewID("src")
			if err := insertSource(ctx, tx, it); err != nil {
				return err
			}
			res.Created++
		}
		var stale []string
		for key, id := range existing {
			if !seen[key] {
				stale = append(stale, id)
			}
		}
		if len(stale) > 0 {
			rows, err := tx.Query(ctx, "DELETE FROM sources WHERE id = ANY($1) RETURNING coalesce(service_id, '')", stale)
			if err != nil {
				return err
			}
			var services []string
			for rows.Next() {
				var svc string
				if err := rows.Scan(&svc); err != nil {
					rows.Close()
					return err
				}
				res.Deleted++
				if svc != "" {
					services = append(services, svc)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			// A service whose last source disappeared from discovery goes with it.
			if res.RemovedServices, err = deleteEmptiedServices(ctx, tx, services); err != nil {
				return err
			}
		}
		if res.Created+res.Updated > 0 {
			return refreshEffectiveLabels(ctx, tx, "s."+ownerCol+" = $1", ownerID)
		}
		return nil
	})
	return res, err
}

// LabelValues returns label keys and values seen on visible sources (capped per key).
func (s *Store) LabelValues(ctx context.Context, vis Visibility) (map[string][]string, error) {
	b := &sqlBuilder{}
	pred := vis.predicate(b, "s.effective_labels")
	rows, err := s.pool.Query(ctx, `SELECT kv.key, array_agg(DISTINCT kv.value ORDER BY kv.value)
		FROM sources s, jsonb_each_text(s.effective_labels) kv WHERE `+pred+` AND kv.key NOT IN `+idLabelList+`
		GROUP BY kv.key ORDER BY kv.key`, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var k string
		var vals []string
		if err := rows.Scan(&k, &vals); err != nil {
			return nil, err
		}
		if len(vals) > 200 {
			vals = vals[:200]
		}
		out[k] = vals
	}
	return out, rows.Err()
}

// idLabelList is the SQL list of ID labels; they're for rules, not label pickers.
const idLabelList = "('" + model.LabelSourceID + "','" + model.LabelConnectionID + "','" + model.LabelAgentID + "','" + model.LabelServiceID + "')"

// CountVisible counts sources matching vis and returns a small sample (access preview).
func (s *Store) CountVisible(ctx context.Context, vis Visibility, sample int) (int, []model.Source, error) {
	page, err := s.ListSources(ctx, SourceFilter{Vis: vis}, PageReq{Limit: sample})
	if err != nil {
		return 0, nil, err
	}
	return page.Total, page.Items, nil
}

// refreshEffectiveLabels recomputes effective labels for sources matching cond (over alias s;
// $1.. args). Order: owner (connection/agent) labels < service labels < source labels <
// reserved labels, so reserved labels can't be spoofed. Keep api.effectiveLabels in sync.
func refreshEffectiveLabels(ctx context.Context, q querier, cond string, args ...any) error {
	_, err := q.Exec(ctx, `
		UPDATE sources t SET effective_labels =
			((coalesce(c.labels, '{}') || coalesce(a.labels, '{}') || coalesce(sv.labels, '{}') || s.labels) - ARRAY[
				'`+model.LabelKind+`', '`+model.LabelConnection+`', '`+model.LabelAgent+`', '`+model.LabelService+`',
				'`+model.LabelSourceID+`', '`+model.LabelConnectionID+`', '`+model.LabelAgentID+`', '`+model.LabelServiceID+`',
				'`+model.LabelNamespace+`']::text[]) ||
			jsonb_strip_nulls(jsonb_build_object(
				'`+model.LabelKind+`', s.kind,
				'`+model.LabelConnection+`', c.name,
				'`+model.LabelAgent+`', a.name,
				'`+model.LabelService+`', sv.name,
				'`+model.LabelSourceID+`', s.id,
				'`+model.LabelConnectionID+`', s.connection_id,
				'`+model.LabelAgentID+`', s.agent_id,
				'`+model.LabelServiceID+`', s.service_id,
				'`+model.LabelNamespace+`', CASE WHEN s.kind = '`+string(model.SourceK8sWorkload)+`' THEN nullif(s.config ->> 'namespace', '') END))
		FROM sources s
			LEFT JOIN connections c ON c.id = s.connection_id
			LEFT JOIN agents a ON a.id = s.agent_id
			LEFT JOIN services sv ON sv.id = s.service_id
		WHERE t.id = s.id AND (`+cond+`)`, args...)
	return err
}

// RefreshAllEffectiveLabels recomputes every source (used after agent/connection renames).
func (s *Store) RefreshAllEffectiveLabels(ctx context.Context) error {
	return refreshEffectiveLabels(ctx, s.pool, "TRUE")
}

func (s *Store) count(ctx context.Context, from string, b *sqlBuilder) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+from+b.clause(), b.args...).Scan(&n)
	return n, err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func sortStrings(in []string) []string {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && in[j] < in[j-1]; j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
	return in
}

// RemovalEvents builds audit events (actor "system") for things removed automatically.
// sourceReason explains removed sources; services go because their last source went.
func RemovalEvents(removed []Removed, sourceReason string) []model.AuditEvent {
	now := time.Now().UTC()
	out := make([]model.AuditEvent, 0, len(removed))
	for _, r := range removed {
		out = append(out, model.AuditEvent{At: now, ActorEmail: "system", Action: model.AuditDelete,
			TargetType: r.Kind, TargetID: r.ID, TargetName: r.Name, Outcome: "success",
			Details: map[string]any{"reason": r.Reason(sourceReason), "automatic": true}})
	}
	return out
}

// Reason is why r was removed, given why its sources were.
func (r Removed) Reason(sourceReason string) string {
	if r.Kind == "service" {
		return "its last source was removed automatically"
	}
	return sourceReason
}
