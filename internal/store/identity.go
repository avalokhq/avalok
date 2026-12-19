package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
)

// ---- users ----

const userCols = `id, email, name, provider, provider_kind, subject, groups, is_admin, disabled, created_at, last_login_at`

func scanUser(row pgx.Row) (*model.User, error) {
	var u model.User
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Provider, &u.ProviderKind, &u.Subject, &u.Groups, &u.IsAdmin, &u.Disabled, &u.CreatedAt, &u.LastLoginAt); err != nil {
		return nil, mapErr(err)
	}
	if u.Groups == nil {
		u.Groups = []string{}
	}
	return &u, nil
}

// GetUser returns a user by id.
func (s *Store) GetUser(ctx context.Context, id string) (*model.User, error) {
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id=$1", id))
}

// UserLogin is the identity asserted by an IdP at login.
type UserLogin struct {
	Provider     string
	ProviderKind model.IdentityProviderKind
	Subject      string
	Email        string
	Name         string
	Groups       []string
	// IdPAdmin is true when admin_groups/admin_emails match. Admin granted this way is
	// re-evaluated at every login; admin set in the UI is kept.
	IdPAdmin bool
}

// UpsertLoginUser creates or refreshes the user for an IdP login. create=false refuses
// unknown users (auto_create_users off) with ErrNotFound.
func (s *Store) UpsertLoginUser(ctx context.Context, in UserLogin, create bool) (*model.User, error) {
	if in.Groups == nil {
		in.Groups = []string{}
	}
	u, err := scanUser(s.pool.QueryRow(ctx, `UPDATE users SET email=$3, name=$4, groups=$5,
			is_admin = CASE WHEN $6 THEN true WHEN admin_from_idp THEN false ELSE is_admin END,
			admin_from_idp = CASE WHEN $6 THEN true WHEN admin_from_idp THEN false ELSE admin_from_idp END,
			last_login_at = now()
		WHERE provider=$1 AND subject=$2 RETURNING `+userCols, in.Provider, in.Subject, in.Email, in.Name, in.Groups, in.IdPAdmin))
	if err == nil || !errors.Is(err, ErrNotFound) {
		return u, err
	}
	if !create {
		return nil, ErrNotFound
	}
	return scanUser(s.pool.QueryRow(ctx, `INSERT INTO users (id, email, name, provider, provider_kind, subject, groups, is_admin, admin_from_idp, last_login_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8,now())
		ON CONFLICT (provider, subject) DO UPDATE SET last_login_at = now()
		RETURNING `+userCols, NewID("usr"), in.Email, in.Name, in.Provider, in.ProviderKind, in.Subject, in.Groups, in.IdPAdmin))
}

// UserFilter filters ListUsers.
type UserFilter struct {
	Q        string
	Admin    *bool
	Disabled *bool
}

// ListUsers lists users ordered by email.
func (s *Store) ListUsers(ctx context.Context, f UserFilter, p PageReq) (*model.Page[model.User], error) {
	b := &sqlBuilder{}
	searchFilter(b, "(lower(email) || ' ' || lower(name))", f.Q)
	if f.Admin != nil {
		b.add("is_admin = " + b.arg(*f.Admin))
	}
	if f.Disabled != nil {
		b.add("disabled = " + b.arg(*f.Disabled))
	}
	total, err := s.count(ctx, "users", b)
	if err != nil {
		return nil, err
	}
	var afterEmail, afterID string
	if decodeCursor(p.Cursor, &afterEmail, &afterID) {
		b.add("(lower(email), id) > (" + b.arg(afterEmail) + ", " + b.arg(afterID) + ")")
	}
	rows, err := s.pool.Query(ctx, "SELECT "+userCols+" FROM users"+b.clause()+" ORDER BY lower(email), id LIMIT "+fmt.Sprint(p.limit()+1), b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &model.Page[model.User]{Items: []model.User{}, Total: total}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		page.Items = append(page.Items, *u)
	}
	if len(page.Items) > p.limit() {
		page.Items = page.Items[:p.limit()]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = encodeCursor(strings.ToLower(last.Email), last.ID)
	}
	return page, rows.Err()
}

// UpdateUser sets admin/disabled flags. Disabling deletes the user's sessions and tokens.
func (s *Store) UpdateUser(ctx context.Context, id string, isAdmin, disabled bool) (*model.User, error) {
	var u *model.User
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE users SET is_admin=$2, admin_from_idp = admin_from_idp AND $2, disabled=$3 WHERE id=$1 RETURNING `+userCols, id, isAdmin, disabled))
		if err != nil {
			return err
		}
		if disabled {
			if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
				return err
			}
		}
		return nil
	})
	return u, err
}

// DeleteUser removes a user and everything they own (sessions, tokens, local credentials).
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE teams SET members = array_remove(members, $1) WHERE $1 = ANY(members)", id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM users WHERE id=$1", id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
}

// CountAdmins counts enabled admins (to refuse removing the last one).
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE is_admin AND NOT disabled").Scan(&n)
	return n, err
}

// ---- local credentials ----

// LocalCredential is a username/password for the built-in local provider.
type LocalCredential struct {
	UserID         string
	Username       string
	PasswordHash   string
	MustChange     bool
	FailedAttempts int
	LockedUntil    *time.Time
}

// GetLocalCredential looks up a local login by username.
func (s *Store) GetLocalCredential(ctx context.Context, username string) (*LocalCredential, error) {
	var c LocalCredential
	err := s.pool.QueryRow(ctx, `SELECT user_id, username, password_hash, must_change, failed_attempts, locked_until
		FROM local_credentials WHERE username=$1`, username).Scan(&c.UserID, &c.Username, &c.PasswordHash, &c.MustChange, &c.FailedAttempts, &c.LockedUntil)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// GetLocalCredentialByUser looks up a local login by user id.
func (s *Store) GetLocalCredentialByUser(ctx context.Context, userID string) (*LocalCredential, error) {
	var c LocalCredential
	err := s.pool.QueryRow(ctx, `SELECT user_id, username, password_hash, must_change, failed_attempts, locked_until
		FROM local_credentials WHERE user_id=$1`, userID).Scan(&c.UserID, &c.Username, &c.PasswordHash, &c.MustChange, &c.FailedAttempts, &c.LockedUntil)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// EnsureLocalAdmin creates the local admin user + credential if the username doesn't exist.
// Returns created=true when it was created.
func (s *Store) EnsureLocalAdmin(ctx context.Context, username, email, hash string, mustChange bool) (bool, error) {
	if _, err := s.GetLocalCredential(ctx, username); err == nil {
		return false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	created := false
	err := s.tx(ctx, func(tx pgx.Tx) error {
		id := NewID("usr")
		tag, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, provider, provider_kind, subject, is_admin)
			VALUES ($1,$2,$3,'local','local',$3,true) ON CONFLICT (provider, subject) DO NOTHING`, id, email, username)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if err := tx.QueryRow(ctx, "SELECT id FROM users WHERE provider='local' AND subject=$1", username).Scan(&id); err != nil {
				return err
			}
		}
		tag, err = tx.Exec(ctx, `INSERT INTO local_credentials (user_id, username, password_hash, must_change) VALUES ($1,$2,$3,$4)
			ON CONFLICT DO NOTHING`, id, username, hash, mustChange)
		created = err == nil && tag.RowsAffected() > 0
		return err
	})
	return created, err
}

// SetPassword replaces a local password hash, clears lockout, and (optionally) revokes sessions.
func (s *Store) SetPassword(ctx context.Context, userID, hash string, mustChange, revokeSessions bool) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE local_credentials SET password_hash=$2, must_change=$3, failed_attempts=0, locked_until=NULL, updated_at=now()
			WHERE user_id=$1`, userID, hash, mustChange)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if revokeSessions {
			_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", userID)
		}
		return err
	})
}

// RecordLoginFailure increments failures and locks the account for lockFor after max attempts.
func (s *Store) RecordLoginFailure(ctx context.Context, userID string, max int, lockFor time.Duration) error {
	_, err := s.pool.Exec(ctx, `UPDATE local_credentials SET failed_attempts = failed_attempts + 1,
		locked_until = CASE WHEN failed_attempts + 1 >= $2 THEN now() + $3::interval ELSE locked_until END
		WHERE user_id=$1`, userID, max, fmt.Sprintf("%d seconds", int(lockFor.Seconds())))
	return err
}

// ResetLoginFailures clears the failure counter after a successful login.
func (s *Store) ResetLoginFailures(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE local_credentials SET failed_attempts=0, locked_until=NULL WHERE user_id=$1", userID)
	return err
}

// TouchLogin records the login time.
func (s *Store) TouchLogin(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE users SET last_login_at=now() WHERE id=$1", userID)
	return err
}

// ---- sessions ----

// CreateSession stores a session by token hash.
func (s *Store) CreateSession(ctx context.Context, sess *model.Session, tokenHash string) error {
	if sess.ID == "" {
		sess.ID = NewID("ses")
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO sessions (id, token_hash, user_id, expires_at, ip, user_agent) VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING created_at, last_seen_at`, sess.ID, tokenHash, sess.UserID, sess.ExpiresAt, sess.IP, sess.UserAgent).Scan(&sess.CreatedAt, &sess.LastSeenAt)
	return mapErr(err)
}

// SessionByToken returns a live (not expired, not idle) session and its user.
func (s *Store) SessionByToken(ctx context.Context, tokenHash string, idle time.Duration) (*model.Session, *model.User, error) {
	var sess model.Session
	row := s.pool.QueryRow(ctx, `SELECT se.id, se.user_id, se.created_at, se.expires_at, se.last_seen_at, se.ip, se.user_agent,
			u.id, u.email, u.name, u.provider, u.provider_kind, u.subject, u.groups, u.is_admin, u.disabled, u.created_at, u.last_login_at
		FROM sessions se JOIN users u ON u.id = se.user_id
		WHERE se.token_hash=$1 AND se.expires_at > now() AND se.last_seen_at > now() - $2::interval`, tokenHash, fmt.Sprintf("%d seconds", int(idle.Seconds())))
	var u model.User
	if err := row.Scan(&sess.ID, &sess.UserID, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt, &sess.IP, &sess.UserAgent,
		&u.ID, &u.Email, &u.Name, &u.Provider, &u.ProviderKind, &u.Subject, &u.Groups, &u.IsAdmin, &u.Disabled, &u.CreatedAt, &u.LastLoginAt); err != nil {
		return nil, nil, mapErr(err)
	}
	return &sess, &u, nil
}

// TouchSession bumps last_seen_at at most once a minute (to limit write load).
func (s *Store) TouchSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, "UPDATE sessions SET last_seen_at=now() WHERE id=$1 AND last_seen_at < now() - interval '1 minute'", id)
	return err
}

// DeleteSession revokes one session (optionally restricted to a user).
func (s *Store) DeleteSession(ctx context.Context, id, userID string) error {
	q, args := "DELETE FROM sessions WHERE id=$1", []any{id}
	if userID != "" {
		q, args = q+" AND user_id=$2", append(args, userID)
	}
	tag, err := s.pool.Exec(ctx, q, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteUserSessions revokes all sessions of a user.
func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", userID)
	return err
}

// SessionWithUser is a session row for the admin sessions view.
type SessionWithUser struct {
	model.Session
	Email string `json:"email"`
	Name  string `json:"name"`
}

// ListSessions lists live sessions (optionally for one user), newest first.
func (s *Store) ListSessions(ctx context.Context, userID string) ([]SessionWithUser, error) {
	b := &sqlBuilder{}
	b.add("se.expires_at > now()")
	if userID != "" {
		b.add("se.user_id = " + b.arg(userID))
	}
	rows, err := s.pool.Query(ctx, `SELECT se.id, se.user_id, se.created_at, se.expires_at, se.last_seen_at, se.ip, se.user_agent, u.email, u.name
		FROM sessions se JOIN users u ON u.id = se.user_id`+b.clause()+` ORDER BY se.last_seen_at DESC LIMIT 1000`, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionWithUser{}
	for rows.Next() {
		var x SessionWithUser
		if err := rows.Scan(&x.ID, &x.UserID, &x.CreatedAt, &x.ExpiresAt, &x.LastSeenAt, &x.IP, &x.UserAgent, &x.Email, &x.Name); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- API tokens ----

// CreateAPIToken stores a token by hash.
func (s *Store) CreateAPIToken(ctx context.Context, t *model.APIToken) error {
	if t.ID == "" {
		t.ID = NewID("tok")
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO api_tokens (id, user_id, name, prefix, hash, expires_at) VALUES ($1,$2,$3,$4,$5,$6) RETURNING created_at`,
		t.ID, t.UserID, t.Name, t.Prefix, t.Hash, t.ExpiresAt).Scan(&t.CreatedAt)
	return mapErr(err)
}

// ListAPITokens lists a user's tokens.
func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]model.APIToken, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, name, prefix, expires_at, last_used_at, created_at FROM api_tokens WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.APIToken{}
	for rows.Next() {
		var t model.APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// APITokenByHash resolves a token to its user (rejects expired tokens and disabled users).
func (s *Store) APITokenByHash(ctx context.Context, hash string) (*model.APIToken, *model.User, error) {
	var t model.APIToken
	var u model.User
	err := s.pool.QueryRow(ctx, `SELECT t.id, t.user_id, t.name, t.prefix, t.expires_at, t.last_used_at, t.created_at,
			u.id, u.email, u.name, u.provider, u.provider_kind, u.subject, u.groups, u.is_admin, u.disabled, u.created_at, u.last_login_at
		FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.hash=$1 AND (t.expires_at IS NULL OR t.expires_at > now())`, hash).Scan(
		&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt,
		&u.ID, &u.Email, &u.Name, &u.Provider, &u.ProviderKind, &u.Subject, &u.Groups, &u.IsAdmin, &u.Disabled, &u.CreatedAt, &u.LastLoginAt)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	_, _ = s.pool.Exec(ctx, "UPDATE api_tokens SET last_used_at=now() WHERE id=$1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')", t.ID)
	return &t, &u, nil
}

// DeleteAPIToken revokes a token owned by userID ("" = any owner, admin use).
func (s *Store) DeleteAPIToken(ctx context.Context, id, userID string) error {
	q, args := "DELETE FROM api_tokens WHERE id=$1", []any{id}
	if userID != "" {
		q, args = q+" AND user_id=$2", append(args, userID)
	}
	tag, err := s.pool.Exec(ctx, q, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ---- teams & policies ----

func (s *Store) loadPolicies(ctx context.Context, q querier, teamIDs []string) (map[string][]model.Policy, error) {
	rows, err := q.Query(ctx, `SELECT ap.id, ap.team_id, ap.role, ap.selector, coalesce(ap.product_id, ''), coalesce(p.name, ''), ap.description
		FROM access_policies ap LEFT JOIN products p ON p.id = ap.product_id
		WHERE ap.team_id = ANY($1) ORDER BY ap.team_id, ap.position`, teamIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]model.Policy{}
	for rows.Next() {
		var p model.Policy
		var sel []byte
		if err := rows.Scan(&p.ID, &p.TeamID, &p.Role, &sel, &p.ProductID, &p.ProductName, &p.Description); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sel, &p.Selector)
		out[p.TeamID] = append(out[p.TeamID], p)
	}
	return out, rows.Err()
}

const teamCols = `id, name, description, idp_groups, members, created_at, updated_at`

func scanTeam(row pgx.Row) (*model.Team, error) {
	var t model.Team
	if err := row.Scan(&t.ID, &t.Name, &t.Description, &t.IdPGroups, &t.Members, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	if t.IdPGroups == nil {
		t.IdPGroups = []string{}
	}
	t.Policies = []model.Policy{}
	return &t, nil
}

// ListTeams returns all teams with policies, ordered by name.
func (s *Store) ListTeams(ctx context.Context) ([]model.Team, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+teamCols+" FROM teams ORDER BY name")
	if err != nil {
		return nil, err
	}
	var teams []model.Team
	var ids []string
	for rows.Next() {
		t, err := scanTeam(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		teams = append(teams, *t)
		ids = append(ids, t.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	pols, err := s.loadPolicies(ctx, s.pool, ids)
	if err != nil {
		return nil, err
	}
	for i := range teams {
		if p := pols[teams[i].ID]; p != nil {
			teams[i].Policies = p
		}
	}
	if teams == nil {
		teams = []model.Team{}
	}
	return teams, nil
}

// GetTeam returns one team with policies.
func (s *Store) GetTeam(ctx context.Context, id string) (*model.Team, error) {
	t, err := scanTeam(s.pool.QueryRow(ctx, "SELECT "+teamCols+" FROM teams WHERE id=$1", id))
	if err != nil {
		return nil, err
	}
	pols, err := s.loadPolicies(ctx, s.pool, []string{id})
	if err != nil {
		return nil, err
	}
	if p := pols[id]; p != nil {
		t.Policies = p
	}
	return t, nil
}

// SaveTeam creates (empty ID) or replaces a team and its policies atomically.
func (s *Store) SaveTeam(ctx context.Context, t *model.Team) error {
	create := t.ID == ""
	if create {
		t.ID = NewID("team")
	}
	if t.IdPGroups == nil {
		t.IdPGroups = []string{}
	}
	if t.Members == nil {
		t.Members = []string{}
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if create {
			err = tx.QueryRow(ctx, `INSERT INTO teams (id, name, description, idp_groups, members) VALUES ($1,$2,$3,$4,$5) RETURNING created_at, updated_at`,
				t.ID, t.Name, t.Description, t.IdPGroups, t.Members).Scan(&t.CreatedAt, &t.UpdatedAt)
		} else {
			err = tx.QueryRow(ctx, `UPDATE teams SET name=$2, description=$3, idp_groups=$4, members=$5, updated_at=now() WHERE id=$1 RETURNING created_at, updated_at`,
				t.ID, t.Name, t.Description, t.IdPGroups, t.Members).Scan(&t.CreatedAt, &t.UpdatedAt)
		}
		if err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM access_policies WHERE team_id=$1", t.ID); err != nil {
			return err
		}
		for i := range t.Policies {
			p := &t.Policies[i]
			p.ID = NewID("pol")
			p.TeamID = t.ID
			if p.ProductID != "" {
				p.Selector = model.Selector{} // a product policy matches through the product only
			}
			if _, err := tx.Exec(ctx, "INSERT INTO access_policies (id, team_id, position, role, selector, product_id, description) VALUES ($1,$2,$3,$4,$5,$6,$7)",
				p.ID, t.ID, i, p.Role, toJSON(p.Selector), nullable(p.ProductID), p.Description); err != nil {
				return mapErr(err)
			}
		}
		if t.Policies == nil {
			t.Policies = []model.Policy{}
		}
		return nil
	})
}

// DeleteTeam deletes a team (policies cascade).
func (s *Store) DeleteTeam(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM teams WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// GrantsFor returns the policy grants that apply to a user: teams whose idp_groups overlap the
// user's groups, or that list the user as a direct member.
func (s *Store) GrantsFor(ctx context.Context, userID string, groups []string) ([]authz.Grant, error) {
	if groups == nil {
		groups = []string{}
	}
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.name, p.role, p.selector, coalesce(p.product_id, '') FROM teams t
		JOIN access_policies p ON p.team_id = t.id
		WHERE t.idp_groups && $1::text[] OR $2 = ANY(t.members)
		ORDER BY t.name, p.position`, groups, userID)
	if err != nil {
		return nil, err
	}
	type productGrant struct {
		g         authz.Grant
		productID string
	}
	var out []authz.Grant
	var viaProduct []productGrant
	var productIDs []string
	for rows.Next() {
		var g authz.Grant
		var sel []byte
		var productID string
		if err := rows.Scan(&g.TeamID, &g.TeamName, &g.Role, &sel, &productID); err != nil {
			rows.Close()
			return nil, err
		}
		if productID != "" {
			viaProduct = append(viaProduct, productGrant{g, productID})
			productIDs = append(productIDs, productID)
			continue
		}
		if err := json.Unmarshal(sel, &g.Selector); err != nil {
			continue // corrupted selector: skip (fail closed)
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(viaProduct) == 0 {
		return out, nil
	}
	// A product policy becomes one grant per product rule; a product without rules grants nothing.
	sels, err := s.ProductSelectors(ctx, productIDs)
	if err != nil {
		return nil, err
	}
	for _, pg := range viaProduct {
		for _, sel := range sels[pg.productID] {
			g := pg.g
			g.Selector = sel
			g.ProductID = pg.productID
			out = append(out, g)
		}
	}
	return out, nil
}

// TeamsOf returns the ids of the teams a user belongs to (by IdP group or direct membership).
func (s *Store) TeamsOf(ctx context.Context, userID string, groups []string) ([]string, error) {
	if groups == nil {
		groups = []string{}
	}
	rows, err := s.pool.Query(ctx, "SELECT id FROM teams WHERE idp_groups && $1::text[] OR $2 = ANY(members) ORDER BY name", groups, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SubjectFor builds the authorization subject for a user.
func (s *Store) SubjectFor(ctx context.Context, u *model.User) (*authz.Subject, error) {
	sub := &authz.Subject{UserID: u.ID, Email: u.Email, Admin: u.IsAdmin}
	teams, err := s.TeamsOf(ctx, u.ID, u.Groups)
	if err != nil {
		return nil, err
	}
	sub.Teams = teams
	if u.IsAdmin {
		return sub, nil
	}
	g, err := s.GrantsFor(ctx, u.ID, u.Groups)
	if err != nil {
		return nil, err
	}
	sub.Grants = g
	return sub, nil
}

// ---- auth providers ----

const providerCols = `id, kind, display_name, enabled, managed, config, secret, secret_keys, created_at, updated_at`

func (s *Store) scanProvider(row pgx.Row, withSecret bool) (*model.AuthProvider, error) {
	var p model.AuthProvider
	var cfg []byte
	var secret string
	if err := row.Scan(&p.ID, &p.Kind, &p.DisplayName, &p.Enabled, &p.Managed, &cfg, &secret, &p.SecretKeys, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(cfg, &p.Config)
	if p.Config == nil {
		p.Config = map[string]any{}
	}
	if withSecret {
		m, err := s.box.DecryptMap(secret, "auth_provider:"+p.ID)
		if err != nil {
			return nil, fmt.Errorf("auth provider %s: %w", p.ID, err)
		}
		p.Secret = m
	}
	return &p, nil
}

// ListAuthProviders returns all providers (with secrets when withSecret).
func (s *Store) ListAuthProviders(ctx context.Context, withSecret bool) ([]model.AuthProvider, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+providerCols+" FROM auth_providers ORDER BY display_name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AuthProvider{}
	for rows.Next() {
		p, err := s.scanProvider(rows, withSecret)
		if err != nil {
			s.log.Error("skipping unreadable auth provider", "error", err)
			continue
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// GetAuthProvider returns one provider.
func (s *Store) GetAuthProvider(ctx context.Context, id string, withSecret bool) (*model.AuthProvider, error) {
	return s.scanProvider(s.pool.QueryRow(ctx, "SELECT "+providerCols+" FROM auth_providers WHERE id=$1", id), withSecret)
}

// UpsertAuthProvider creates or replaces a provider.
func (s *Store) UpsertAuthProvider(ctx context.Context, p *model.AuthProvider) error {
	enc, keys, err := s.sealSecret(p.Secret, "auth_provider:"+p.ID)
	if err != nil {
		return err
	}
	p.SecretKeys = keys
	err = s.pool.QueryRow(ctx, `INSERT INTO auth_providers (id, kind, display_name, enabled, managed, config, secret, secret_keys)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (id) DO UPDATE SET kind=EXCLUDED.kind, display_name=EXCLUDED.display_name, enabled=EXCLUDED.enabled,
			managed=EXCLUDED.managed, config=EXCLUDED.config, secret=EXCLUDED.secret, secret_keys=EXCLUDED.secret_keys, updated_at=now()
		RETURNING created_at, updated_at`, p.ID, p.Kind, p.DisplayName, p.Enabled, p.Managed, toJSON(p.Config), enc, keys).Scan(&p.CreatedAt, &p.UpdatedAt)
	return mapErr(err)
}

// DeleteAuthProvider deletes a provider.
func (s *Store) DeleteAuthProvider(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM auth_providers WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteManagedProvidersExcept removes managed providers no longer present in config.
func (s *Store) DeleteManagedProvidersExcept(ctx context.Context, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	_, err := s.pool.Exec(ctx, "DELETE FROM auth_providers WHERE managed AND NOT (id = ANY($1))", keep)
	return err
}

// ---- SSO state ----

// PutSSOState stores login state (nonce, PKCE verifier, return path) for ttl.
func (s *Store) PutSSOState(ctx context.Context, state, providerID string, data map[string]string, ttl time.Duration) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO sso_states (state, provider_id, data, expires_at) VALUES ($1,$2,$3,$4)",
		state, providerID, toJSON(data), time.Now().Add(ttl))
	return mapErr(err)
}

// TakeSSOState consumes state (single use).
func (s *Store) TakeSSOState(ctx context.Context, state string) (string, map[string]string, error) {
	var provider string
	var raw []byte
	err := s.pool.QueryRow(ctx, "DELETE FROM sso_states WHERE state=$1 AND expires_at > now() RETURNING provider_id, data", state).Scan(&provider, &raw)
	if err != nil {
		return "", nil, mapErr(err)
	}
	data := map[string]string{}
	_ = json.Unmarshal(raw, &data)
	return provider, data, nil
}

// ---- agents ----

const agentCols = `id, name, mode, hostname, os, arch, version, labels, facts, allowed, hub_id, connected, last_seen_at, enrolled_at, revoked, status`

func scanAgent(row pgx.Row, extra ...any) (*model.Agent, error) {
	var a model.Agent
	var labels, facts, status []byte
	dst := append([]any{&a.ID, &a.Name, &a.Mode, &a.Hostname, &a.OS, &a.Arch, &a.Version, &labels, &facts, &a.Allowed, &a.HubID,
		&a.Connected, &a.LastSeenAt, &a.EnrolledAt, &a.Revoked, &status}, extra...)
	if err := row.Scan(dst...); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(labels, &a.Labels)
	_ = json.Unmarshal(facts, &a.Facts)
	_ = json.Unmarshal(status, &a.Status)
	if a.Labels == nil {
		a.Labels = model.Labels{}
	}
	return &a, nil
}

// AgentFilter filters ListAgents.
type AgentFilter struct {
	Q         string
	Mode      string
	Connected *bool
}

// ListAgents lists agents by name.
func (s *Store) ListAgents(ctx context.Context, f AgentFilter, p PageReq) (*model.Page[model.Agent], error) {
	b := &sqlBuilder{}
	searchFilter(b, "(lower(name) || ' ' || lower(hostname))", f.Q)
	if f.Mode != "" {
		b.add("mode = " + b.arg(f.Mode))
	}
	if f.Connected != nil {
		b.add("connected = " + b.arg(*f.Connected))
	}
	total, err := s.count(ctx, "agents", b)
	if err != nil {
		return nil, err
	}
	var afterName, afterID string
	if decodeCursor(p.Cursor, &afterName, &afterID) {
		b.add("(name, id) > (" + b.arg(afterName) + ", " + b.arg(afterID) + ")")
	}
	rows, err := s.pool.Query(ctx, "SELECT "+agentCols+" FROM agents"+b.clause()+" ORDER BY name, id LIMIT "+fmt.Sprint(p.limit()+1), b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &model.Page[model.Agent]{Items: []model.Agent{}, Total: total}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		page.Items = append(page.Items, *a)
	}
	if len(page.Items) > p.limit() {
		page.Items = page.Items[:p.limit()]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = encodeCursor(last.Name, last.ID)
	}
	return page, rows.Err()
}

// GetAgent returns one agent.
func (s *Store) GetAgent(ctx context.Context, id string) (*model.Agent, error) {
	return scanAgent(s.pool.QueryRow(ctx, "SELECT "+agentCols+" FROM agents WHERE id=$1", id))
}

// AgentAuth returns the agent and its secret hash for connection auth.
func (s *Store) AgentAuth(ctx context.Context, id string) (*model.Agent, string, error) {
	var hash string
	a, err := scanAgent(s.pool.QueryRow(ctx, "SELECT "+agentCols+", secret_hash FROM agents WHERE id=$1", id), &hash)
	return a, hash, err
}

// EnrollAgent consumes an enrollment token (by hash) and creates the agent atomically.
// Token labels are merged under the agent's own labels.
func (s *Store) EnrollAgent(ctx context.Context, tokenHash string, a *model.Agent, secretHash string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var tokLabels []byte
		var tokID string
		err := tx.QueryRow(ctx, `UPDATE enrollment_tokens SET uses = uses + 1
			WHERE hash=$1 AND (expires_at IS NULL OR expires_at > now()) AND (max_uses = 0 OR uses < max_uses)
			RETURNING id, labels`, tokenHash).Scan(&tokID, &tokLabels)
		if err != nil {
			return mapErr(err)
		}
		merged := model.Labels{}
		_ = json.Unmarshal(tokLabels, &merged)
		for k, v := range a.Labels {
			merged[k] = v
		}
		a.Labels = merged
		if a.ID == "" {
			a.ID = NewID("agt")
		}
		if a.Allowed == nil {
			a.Allowed = []string{}
		}
		return mapErr(tx.QueryRow(ctx, `INSERT INTO agents (id, name, mode, hostname, os, arch, version, labels, facts, allowed, secret_hash)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING enrolled_at`,
			a.ID, a.Name, a.Mode, a.Hostname, a.OS, a.Arch, a.Version, toJSON(a.Labels), toJSON(a.Facts), a.Allowed, secretHash).Scan(&a.EnrolledAt))
	})
}

// AgentHello records what the agent reported on connect and marks it connected to hubID.
func (s *Store) AgentHello(ctx context.Context, a *model.Agent, hubID string) error {
	if a.Allowed == nil {
		a.Allowed = []string{}
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents SET hostname=$2, os=$3, arch=$4, version=$5, facts=$6, allowed=$7, mode=$8,
				hub_id=$9, connected=true, last_seen_at=now(), status=$10 WHERE id=$1`,
			a.ID, a.Hostname, a.OS, a.Arch, a.Version, toJSON(a.Facts), a.Allowed, a.Mode, hubID,
			toJSON(model.Status{Health: model.HealthOK, Message: "connected", CheckedAt: ptrNow()})); err != nil {
			return err
		}
		return nil
	})
}

// AgentDisconnected marks an agent offline if still attached to hubID.
func (s *Store) AgentDisconnected(ctx context.Context, id, hubID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE agents SET connected=false, last_seen_at=now(), status=$3 WHERE id=$1 AND hub_id=$2`,
		id, hubID, toJSON(model.Status{Health: model.HealthDown, Message: "agent disconnected", CheckedAt: ptrNow()}))
	return err
}

// AgentSeen bumps last_seen_at (heartbeat; throttled).
func (s *Store) AgentSeen(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, "UPDATE agents SET last_seen_at=now() WHERE id=$1 AND (last_seen_at IS NULL OR last_seen_at < now() - interval '30 seconds')", id)
	return err
}

// MarkStaleAgentsOffline flips agents whose hub stopped heartbeating to disconnected.
func (s *Store) MarkStaleAgentsOffline(ctx context.Context, stale time.Duration) (int, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE agents SET connected=false, status=$2
		WHERE connected AND (last_seen_at IS NULL OR last_seen_at < now() - $1::interval)`,
		fmt.Sprintf("%d seconds", int(stale.Seconds())),
		toJSON(model.Status{Health: model.HealthDown, Message: "no heartbeat from agent", CheckedAt: ptrNow()}))
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// UpdateAgent sets name and labels and refreshes source labels.
func (s *Store) UpdateAgent(ctx context.Context, id, name string, labels model.Labels) (*model.Agent, error) {
	var a *model.Agent
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		a, err = scanAgent(tx.QueryRow(ctx, "UPDATE agents SET name=$2, labels=$3 WHERE id=$1 RETURNING "+agentCols, id, name, toJSON(labels)))
		if err != nil {
			return err
		}
		return refreshEffectiveLabels(ctx, tx, "s.agent_id = $1", id)
	})
	return a, err
}

// RevokeAgent marks an agent revoked (it is disconnected by the hub and can't reconnect).
func (s *Store) RevokeAgent(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "UPDATE agents SET revoked=true, connected=false WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteAgent deletes an agent and its sources.
func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM agents WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ---- enrollment tokens ----

// CreateEnrollmentToken stores a token by hash.
func (s *Store) CreateEnrollmentToken(ctx context.Context, t *model.EnrollmentToken) error {
	if t.ID == "" {
		t.ID = NewID("enr")
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO enrollment_tokens (id, name, prefix, hash, labels, max_uses, expires_at, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at`, t.ID, t.Name, t.Prefix, t.Hash, toJSON(t.Labels), t.MaxUses, t.ExpiresAt, t.CreatedBy).Scan(&t.CreatedAt)
	return mapErr(err)
}

// ListEnrollmentTokens lists tokens newest first.
func (s *Store) ListEnrollmentTokens(ctx context.Context) ([]model.EnrollmentToken, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, prefix, labels, max_uses, uses, expires_at, created_by, created_at FROM enrollment_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.EnrollmentToken{}
	for rows.Next() {
		var t model.EnrollmentToken
		var labels []byte
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &labels, &t.MaxUses, &t.Uses, &t.ExpiresAt, &t.CreatedBy, &t.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(labels, &t.Labels)
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteEnrollmentToken revokes a token (already-enrolled agents are unaffected).
func (s *Store) DeleteEnrollmentToken(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM enrollment_tokens WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func ptrNow() *time.Time { t := time.Now().UTC(); return &t }

// SetAgentStatus records an agent health value.
func (s *Store) SetAgentStatus(ctx context.Context, id string, st model.Status) error {
	if st.CheckedAt == nil {
		st.CheckedAt = ptrNow()
	}
	_, err := s.pool.Exec(ctx, "UPDATE agents SET status=$2 WHERE id=$1", id, toJSON(st))
	return err
}

// CredentialAlive reports whether the session or API token behind a long-lived connection
// (a live-tail WebSocket) is still valid and its user still enabled.
func (s *Store) CredentialAlive(ctx context.Context, sessionID, tokenID string) (bool, error) {
	var q, id string
	switch {
	case sessionID != "":
		q, id = `SELECT EXISTS (SELECT 1 FROM sessions s JOIN users u ON u.id = s.user_id
			WHERE s.id=$1 AND s.expires_at > now() AND NOT u.disabled)`, sessionID
	case tokenID != "":
		q, id = `SELECT EXISTS (SELECT 1 FROM api_tokens t JOIN users u ON u.id = t.user_id
			WHERE t.id=$1 AND (t.expires_at IS NULL OR t.expires_at > now()) AND NOT u.disabled)`, tokenID
	default:
		return false, nil
	}
	var alive bool
	err := s.pool.QueryRow(ctx, q, id).Scan(&alive)
	return alive, err
}
