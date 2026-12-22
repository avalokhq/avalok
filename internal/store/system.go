package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/avalokhq/avalok/internal/model"
)

// ---- audit ----

// InsertAudit appends audit events.
func (s *Store) InsertAudit(ctx context.Context, events []model.AuditEvent) error {
	if len(events) == 0 {
		return nil
	}
	rows := make([][]any, len(events))
	for i, e := range events {
		var details any
		if len(e.Details) > 0 {
			details = toJSON(e.Details)
		}
		at := e.At
		if at.IsZero() {
			at = time.Now()
		}
		rows[i] = []any{at, e.ActorID, e.ActorEmail, e.Action, e.TargetType, e.TargetID, e.TargetName, e.IP, e.Outcome, details}
	}
	_, err := s.pool.CopyFrom(ctx, pgx.Identifier{"audit_events"},
		[]string{"at", "actor_id", "actor_email", "action", "target_type", "target_id", "target_name", "ip", "outcome", "details"},
		pgx.CopyFromRows(rows))
	return err
}

// AuditFilter filters ListAudit.
type AuditFilter struct {
	ActorID  string
	Action   string // prefix match, e.g. "auth." or "stream.open"
	TargetID string
	Outcome  string
	Q        string // actor email / target name substring
	Since    *time.Time
	Until    *time.Time
}

func (f AuditFilter) apply(b *sqlBuilder) {
	if f.ActorID != "" {
		b.add("actor_id = " + b.arg(f.ActorID))
	}
	if f.Action != "" {
		b.add("action LIKE " + b.arg(escapeLike(f.Action)+"%"))
	}
	if f.TargetID != "" {
		b.add("target_id = " + b.arg(f.TargetID))
	}
	if f.Outcome != "" {
		b.add("outcome = " + b.arg(f.Outcome))
	}
	searchFilter(b, "(lower(actor_email) || ' ' || lower(target_name))", f.Q)
	if f.Since != nil {
		b.add("at >= " + b.arg(*f.Since))
	}
	if f.Until != nil {
		b.add("at < " + b.arg(*f.Until))
	}
}

// ListAudit lists events newest first. Cursor is the last id. Total is not computed
// (the table is large); it's -1.
func (s *Store) ListAudit(ctx context.Context, f AuditFilter, p PageReq) (*model.Page[model.AuditEvent], error) {
	b := &sqlBuilder{}
	f.apply(b)
	var before int64
	if decodeCursor(p.Cursor, &before) {
		b.add("id < " + b.arg(before))
	}
	page := &model.Page[model.AuditEvent]{Items: []model.AuditEvent{}, Total: -1}
	err := s.EachAudit(ctx, b, p.limit()+1, func(e model.AuditEvent) error {
		page.Items = append(page.Items, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(page.Items) > p.limit() {
		page.Items = page.Items[:p.limit()]
		page.NextCursor = encodeCursor(page.Items[len(page.Items)-1].ID)
	}
	return page, nil
}

// ExportAudit streams matching events (newest first, up to max) to fn.
func (s *Store) ExportAudit(ctx context.Context, f AuditFilter, max int, fn func(model.AuditEvent) error) error {
	b := &sqlBuilder{}
	f.apply(b)
	return s.EachAudit(ctx, b, max, fn)
}

// EachAudit runs a filtered audit query.
func (s *Store) EachAudit(ctx context.Context, b *sqlBuilder, limit int, fn func(model.AuditEvent) error) error {
	rows, err := s.pool.Query(ctx, `SELECT id, at, actor_id, actor_email, action, target_type, target_id, target_name, ip, outcome, details
		FROM audit_events`+b.clause()+` ORDER BY id DESC LIMIT `+fmt.Sprint(limit), b.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e model.AuditEvent
		var details []byte
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.ActorEmail, &e.Action, &e.TargetType, &e.TargetID, &e.TargetName, &e.IP, &e.Outcome, &details); err != nil {
			return err
		}
		if len(details) > 0 {
			_ = json.Unmarshal(details, &e.Details)
		}
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PruneAudit deletes events older than retention in batches; returns rows deleted.
func (s *Store) PruneAudit(ctx context.Context, retention time.Duration) (int64, error) {
	var total int64
	cutoff := time.Now().Add(-retention)
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events WHERE at < $1 LIMIT 10000)`, cutoff)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < 10000 || ctx.Err() != nil {
			return total, ctx.Err()
		}
	}
}

// PruneExpired removes expired sessions, one-time user tokens, SSO states and stale hub members.
func (s *Store) PruneExpired(ctx context.Context, idle time.Duration) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE expires_at < now() OR last_seen_at < now() - $1::interval",
		fmt.Sprintf("%d seconds", int(idle.Seconds()))); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, "DELETE FROM user_tokens WHERE expires_at < now()"); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, "DELETE FROM sso_states WHERE expires_at < now()"); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "DELETE FROM hub_members WHERE heartbeat_at < now() - interval '10 minutes'")
	return err
}

// ---- settings ----

// GetSetting decodes a setting into dst; returns false when unset.
func (s *Store) GetSetting(ctx context.Context, key string, dst any) (bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key=$1", key).Scan(&raw)
	if err != nil {
		if mapErr(err) == ErrNotFound {
			return false, nil
		}
		return false, err
	}
	return true, json.Unmarshal(raw, dst)
}

// PutSetting stores a setting.
func (s *Store) PutSetting(ctx context.Context, key string, value any) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1,$2)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, key, toJSON(value))
	return err
}

// PutSettingIfAbsent stores a setting only when the key is unset; returns true when stored.
// Used for values several replicas may try to initialize at once (e.g. the SAML SP key).
func (s *Store) PutSettingIfAbsent(ctx context.Context, key string, value any) (bool, error) {
	tag, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1,$2) ON CONFLICT (key) DO NOTHING`, key, toJSON(value))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ---- hub members ----

// HubMember is a live hub replica.
type HubMember struct {
	ID          string         `json:"id"`
	Addr        string         `json:"addr"`
	StartedAt   time.Time      `json:"started_at"`
	HeartbeatAt time.Time      `json:"heartbeat_at"`
	Stats       map[string]any `json:"stats"`
}

// HeartbeatHub upserts this hub's membership row.
func (s *Store) HeartbeatHub(ctx context.Context, id, addr string, stats map[string]any) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO hub_members (id, addr, stats) VALUES ($1,$2,$3)
		ON CONFLICT (id) DO UPDATE SET addr=EXCLUDED.addr, stats=EXCLUDED.stats, heartbeat_at=now()`, id, addr, toJSON(stats))
	return err
}

// LiveHubs returns hubs that heartbeated within fresh.
func (s *Store) LiveHubs(ctx context.Context, fresh time.Duration) ([]HubMember, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, addr, started_at, heartbeat_at, stats FROM hub_members
		WHERE heartbeat_at > now() - $1::interval ORDER BY id`, fmt.Sprintf("%d seconds", int(fresh.Seconds())))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HubMember
	for rows.Next() {
		var m HubMember
		var stats []byte
		if err := rows.Scan(&m.ID, &m.Addr, &m.StartedAt, &m.HeartbeatAt, &stats); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(stats, &m.Stats)
		out = append(out, m)
	}
	return out, rows.Err()
}

// LeaveHub removes this hub's membership (graceful shutdown).
func (s *Store) LeaveHub(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM hub_members WHERE id=$1", id)
	return err
}

// ---- leader lock ----

// Leader holds a session-level advisory lock on a dedicated connection.
type Leader struct {
	conn *pgxpool.Conn
	key  int64
}

// TryLeader tries to take advisory lock key. It returns nil (no error) when another replica holds it.
func (s *Store) TryLeader(ctx context.Context, key int64) (*Leader, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&ok); err != nil || !ok {
		conn.Release()
		return nil, err
	}
	return &Leader{conn: conn, key: key}, nil
}

// Alive reports whether the lock connection is still usable (and therefore the lock held).
func (l *Leader) Alive(ctx context.Context) bool {
	return l.conn.Ping(ctx) == nil
}

// Release unlocks and returns the connection.
func (l *Leader) Release() {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := l.conn.Exec(c, "SELECT pg_advisory_unlock($1)", l.key); err != nil {
		_ = l.conn.Conn().Close(c) // closing the session drops the lock
	}
	l.conn.Release()
}

// ---- secrets rotation ----

// RewrapSecrets re-encrypts every stored secret under the primary KEK. Returns rows changed.
func (s *Store) RewrapSecrets(ctx context.Context) (int, error) {
	changed := 0
	for _, table := range []string{"connections", "auth_providers"} {
		err := s.tx(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, "SELECT id, secret FROM "+table+" WHERE secret <> '' FOR UPDATE")
			if err != nil {
				return err
			}
			type item struct{ id, secret string }
			var items []item
			for rows.Next() {
				var it item
				if err := rows.Scan(&it.id, &it.secret); err != nil {
					rows.Close()
					return err
				}
				items = append(items, it)
			}
			rows.Close()
			for _, it := range items {
				nv, did, err := s.box.Rewrap(it.secret)
				if err != nil {
					return fmt.Errorf("%s %s: %w", table, it.id, err)
				}
				if !did {
					continue
				}
				if _, err := tx.Exec(ctx, "UPDATE "+table+" SET secret=$2 WHERE id=$1", it.id, nv); err != nil {
					return err
				}
				changed++
			}
			return nil
		})
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// Stats are counts for diagnostics and metrics.
type Stats struct {
	Users, Teams, Connections, Services, Sources, Agents, AgentsConnected int
}

// Stats returns object counts.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM users), (SELECT count(*) FROM teams), (SELECT count(*) FROM connections),
		(SELECT count(*) FROM services), (SELECT count(*) FROM sources), (SELECT count(*) FROM agents),
		(SELECT count(*) FROM agents WHERE connected)`).Scan(&st.Users, &st.Teams, &st.Connections, &st.Services, &st.Sources, &st.Agents, &st.AgentsConnected)
	return st, err
}
