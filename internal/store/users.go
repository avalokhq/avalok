package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/avalokhq/avalok/internal/model"
)

// ---- users ----

// userCols/userJoins select a user with its local sign-in state; alias users as u.
const userCols = `u.id, u.email, u.name, u.provider, u.provider_kind, u.subject, u.groups, u.role, u.role_from_idp, u.disabled, u.expires_at,
	u.created_by, u.created_at, u.last_login_at,
	coalesce(lc.username, ''), coalesce(lc.password_hash <> '', false), coalesce(lc.password_hash = '', false),
	CASE WHEN lc.locked_until > now() THEN lc.locked_until END, coalesce(m.enabled_at IS NOT NULL, false),
	ARRAY(SELECT i.provider FROM user_identities i WHERE i.user_id = u.id ORDER BY i.provider),
	coalesce(lc.must_change, false)`

const userJoins = ` LEFT JOIN local_credentials lc ON lc.user_id = u.id LEFT JOIN user_mfa m ON m.user_id = u.id`

const userFrom = ` FROM users u` + userJoins

func scanUser(row pgx.Row, extra ...any) (*model.User, error) {
	var u model.User
	dst := append([]any{&u.ID, &u.Email, &u.Name, &u.Provider, &u.ProviderKind, &u.Subject, &u.Groups, &u.Role, &u.RoleFromIdP,
		&u.Disabled, &u.ExpiresAt, &u.CreatedBy, &u.CreatedAt, &u.LastLoginAt,
		&u.Username, &u.HasPassword, &u.Pending, &u.LockedUntil, &u.MFAEnabled, &u.SSOProviders, &u.MustChangePassword}, extra...)
	if err := row.Scan(dst...); err != nil {
		return nil, mapErr(err)
	}
	if u.Groups == nil {
		u.Groups = []string{}
	}
	if u.SSOProviders == nil {
		u.SSOProviders = []string{}
	}
	u.IsAdmin = u.Role == model.GlobalAdmin
	return &u, nil
}

// GetUser returns a user by id.
func (s *Store) GetUser(ctx context.Context, id string) (*model.User, error) {
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userCols+userFrom+" WHERE u.id=$1", id))
}

// GetUserDetail returns a user with their linked sign-in identities.
func (s *Store) GetUserDetail(ctx context.Context, id string) (*model.User, error) {
	u, err := s.GetUser(ctx, id)
	if err != nil {
		return nil, err
	}
	if u.Identities, err = s.ListIdentities(ctx, id); err != nil {
		return nil, err
	}
	u.IdentityClaims, err = s.ListIdentityClaims(ctx, id)
	return u, err
}

// UsersByEmail returns the users with this email (case-insensitive).
func (s *Store) UsersByEmail(ctx context.Context, email string) ([]model.User, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+userCols+userFrom+" WHERE lower(u.email) = lower($1) ORDER BY u.created_at", strings.TrimSpace(email))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// UserLogin is the identity asserted by an IdP at login.
type UserLogin struct {
	Provider     string
	ProviderKind model.IdentityProviderKind
	Subject      string
	Email        string
	// EmailVerified: the IdP vouches for the email (OIDC email_verified, or the provider is set
	// to trust emails). Only verified emails link to existing accounts or match claims.
	EmailVerified bool
	Name          string
	Groups        []string
}

// ErrLinkBlocked is returned when an SSO login matches an existing user by email but may not
// be linked automatically: the email isn't verified, the account is an admin or auditor, has a
// password or two-factor, or several accounts share the email. The user links it from their
// profile after signing in another way, or an admin links it.
var ErrLinkBlocked = errors.New("matching account can't be linked automatically")

// LoginResult says how an SSO login was resolved.
type LoginResult struct {
	User    *model.User
	Created bool // a new user was created
	Linked  bool // the identity was linked to an existing user by email
}

// ResolveLogin finds the user of an SSO login, like GitLab does for LDAP:
//  1. a known identity (provider + subject) signs in its user;
//  2. otherwise, when linkByEmail is on and the IdP verified the email, an existing member or
//     guest with that email and no password or two-factor gets the identity linked. Never an
//     admin, auditor or an account with its own credentials: that would let whoever controls the
//     email at the IdP take it over. Any other match is ErrLinkBlocked (no duplicate account);
//  3. otherwise a new user is created as a member (when create is on), or ErrNotFound.
//
// Groups (and name/email for users created by this provider) are refreshed on every login.
func (s *Store) ResolveLogin(ctx context.Context, in UserLogin, linkByEmail, create bool) (*LoginResult, error) {
	if in.Groups == nil {
		in.Groups = []string{}
	}
	res := &LoginResult{}
	var userID string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE user_identities SET email=$3, last_login_at=now() WHERE provider=$1 AND subject=$2 RETURNING user_id`,
			in.Provider, in.Subject, in.Email).Scan(&userID)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE users SET groups=$2, last_login_at=now(),
					email = CASE WHEN provider=$3 AND $4 <> '' THEN $4 ELSE email END,
					name = CASE WHEN provider=$3 AND $5 <> '' THEN $5 ELSE name END
				WHERE id=$1`, userID, in.Groups, in.Provider, in.Email, in.Name)
			return err
		}
		if mapErr(err) != ErrNotFound {
			return err
		}
		// An admin said who this is (identity claim): link it, whatever the user's role. By email
		// only when the IdP verified it, so nobody can claim the link by setting that email.
		if in.Email != "" && in.EmailVerified {
			err := tx.QueryRow(ctx, `DELETE FROM identity_claims WHERE provider=$1 AND email=lower($2) RETURNING user_id`,
				in.Provider, in.Email).Scan(&userID)
			if err == nil {
				if _, err := tx.Exec(ctx, `INSERT INTO user_identities (provider, subject, user_id, provider_kind, email, last_login_at)
					VALUES ($1,$2,$3,$4,$5,now())`, in.Provider, in.Subject, userID, in.ProviderKind, in.Email); err != nil {
					return mapErr(err)
				}
				res.Linked = true
				_, err := tx.Exec(ctx, "UPDATE users SET groups=$2, last_login_at=now() WHERE id=$1", userID, in.Groups)
				return err
			}
			if mapErr(err) != ErrNotFound {
				return err
			}
		}
		if in.Email != "" {
			rows, err := tx.Query(ctx, `SELECT u.id, u.role, coalesce(lc.password_hash <> '', false) OR coalesce(m.enabled_at IS NOT NULL, false)
				FROM users u`+userJoins+` WHERE lower(u.email) = lower($1)`, in.Email)
			if err != nil {
				return err
			}
			type match struct {
				id, role string
				creds    bool // has a password or two-factor of its own
			}
			var ms []match
			for rows.Next() {
				var m match
				if err := rows.Scan(&m.id, &m.role, &m.creds); err != nil {
					rows.Close()
					return err
				}
				ms = append(ms, m)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			linkable := len(ms) == 1 && linkByEmail && in.EmailVerified && !ms[0].creds &&
				(ms[0].role == string(model.GlobalMember) || ms[0].role == string(model.GlobalGuest))
			switch {
			case len(ms) > 0 && !linkable:
				return ErrLinkBlocked
			case len(ms) == 1:
				userID = ms[0].id
				if _, err := tx.Exec(ctx, `INSERT INTO user_identities (provider, subject, user_id, provider_kind, email, last_login_at)
					VALUES ($1,$2,$3,$4,$5,now())`, in.Provider, in.Subject, userID, in.ProviderKind, in.Email); err != nil {
					return mapErr(err)
				}
				res.Linked = true
				_, err := tx.Exec(ctx, "UPDATE users SET groups=$2, last_login_at=now() WHERE id=$1", userID, in.Groups)
				return err
			}
		}
		if !create {
			return ErrNotFound
		}
		userID = NewID("usr")
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, provider, provider_kind, subject, groups, role, last_login_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'member',now())`, userID, in.Email, in.Name, in.Provider, in.ProviderKind, in.Subject, in.Groups); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_identities (provider, subject, user_id, provider_kind, email, last_login_at)
			VALUES ($1,$2,$3,$4,$5,now())`, in.Provider, in.Subject, userID, in.ProviderKind, in.Email); err != nil {
			return mapErr(err)
		}
		res.Created = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.User, err = s.GetUser(ctx, userID)
	return res, err
}

// LinkIdentity attaches an SSO identity to userID (the user linked it from their profile).
// It fails with ErrConflict when the identity already belongs to someone else.
func (s *Store) LinkIdentity(ctx context.Context, userID string, in UserLogin) error {
	var owner string
	err := s.pool.QueryRow(ctx, `INSERT INTO user_identities (provider, subject, user_id, provider_kind, email, last_login_at)
		VALUES ($1,$2,$3,$4,$5,now())
		ON CONFLICT (provider, subject) DO UPDATE SET last_login_at = now() RETURNING user_id`,
		in.Provider, in.Subject, userID, in.ProviderKind, in.Email).Scan(&owner)
	if err != nil {
		return mapErr(err)
	}
	if owner != userID {
		return fmt.Errorf("%w: this sign-in belongs to another user", ErrConflict)
	}
	return nil
}

// ListIdentities returns the SSO identities linked to a user.
func (s *Store) ListIdentities(ctx context.Context, userID string) ([]model.UserIdentity, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider, provider_kind, email, linked_at, last_login_at FROM user_identities
		WHERE user_id=$1 ORDER BY linked_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.UserIdentity{}
	for rows.Next() {
		var x model.UserIdentity
		if err := rows.Scan(&x.Provider, &x.ProviderKind, &x.Email, &x.LinkedAt, &x.LastLoginAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// UnlinkIdentity removes a user's identity for one provider.
func (s *Store) UnlinkIdentity(ctx context.Context, userID, provider string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM user_identities WHERE user_id=$1 AND provider=$2", userID, provider)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SetRoleFromIdP stores a role decided by the IdP (role_groups / admin_emails).
func (s *Store) SetRoleFromIdP(ctx context.Context, userID string, role model.GlobalRole, fromIdP bool) (*model.User, error) {
	if _, err := s.pool.Exec(ctx, "UPDATE users SET role=$2, role_from_idp=$3 WHERE id=$1", userID, role, fromIdP); err != nil {
		return nil, err
	}
	return s.GetUser(ctx, userID)
}

// UserFilter filters ListUsers.
type UserFilter struct {
	Q        string
	Role     model.GlobalRole
	Disabled *bool
	// Kind: "local" (has a local login), "sso" (no local login), "" (all).
	Kind string
	// Status: "pending" (invited), "locked", "" (all).
	Status string
}

// ListUsers lists users ordered by email.
func (s *Store) ListUsers(ctx context.Context, f UserFilter, p PageReq) (*model.Page[model.User], error) {
	b := &sqlBuilder{}
	searchFilter(b, "(lower(u.email) || ' ' || lower(u.name))", f.Q)
	if f.Role != "" {
		b.add("u.role = " + b.arg(string(f.Role)))
	}
	if f.Disabled != nil {
		b.add("u.disabled = " + b.arg(*f.Disabled))
	}
	hasSSO := "EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id)"
	switch f.Kind {
	case "local", "password": // can sign in with a password (or is invited to)
		b.add("lc.user_id IS NOT NULL")
	case "sso":
		b.add(hasSSO)
	case "password_only":
		b.add("lc.user_id IS NOT NULL AND NOT " + hasSSO)
	case "sso_only":
		b.add("lc.user_id IS NULL")
	}
	switch f.Status {
	case "pending":
		b.add("lc.password_hash = ''")
	case "locked":
		b.add("lc.locked_until > now()")
	}
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*)"+userFrom+b.clause(), b.args...).Scan(&total); err != nil {
		return nil, err
	}
	var afterEmail, afterID string
	if decodeCursor(p.Cursor, &afterEmail, &afterID) {
		b.add("(lower(u.email), u.id) > (" + b.arg(afterEmail) + ", " + b.arg(afterID) + ")")
	}
	rows, err := s.pool.Query(ctx, "SELECT "+userCols+userFrom+b.clause()+" ORDER BY lower(u.email), u.id LIMIT "+fmt.Sprint(p.limit()+1), b.args...)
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

// LookupUsers finds active users by name or email for pickers.
func (s *Store) LookupUsers(ctx context.Context, q string, limit int) ([]model.UserRef, error) {
	b := &sqlBuilder{}
	searchFilter(b, "(lower(email) || ' ' || lower(name))", q)
	b.add("NOT disabled")
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, "SELECT id, email, name, role, disabled FROM users"+b.clause()+" ORDER BY lower(email) LIMIT "+fmt.Sprint(limit), b.args...)
	if err != nil {
		return nil, err
	}
	return scanUserRefs(rows)
}

// UserRefs resolves user ids (unknown ids are skipped).
func (s *Store) UserRefs(ctx context.Context, ids []string) ([]model.UserRef, error) {
	if len(ids) == 0 {
		return []model.UserRef{}, nil
	}
	rows, err := s.pool.Query(ctx, "SELECT id, email, name, role, disabled FROM users WHERE id = ANY($1) ORDER BY lower(email)", ids)
	if err != nil {
		return nil, err
	}
	return scanUserRefs(rows)
}

func scanUserRefs(rows pgx.Rows) ([]model.UserRef, error) {
	defer rows.Close()
	out := []model.UserRef{}
	for rows.Next() {
		var r model.UserRef
		if err := rows.Scan(&r.ID, &r.Email, &r.Name, &r.Role, &r.Disabled); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UserUpdate changes a user. Nil fields are left alone.
type UserUpdate struct {
	Role     *model.GlobalRole
	Disabled *bool
	Name     *string
	Email    *string
	// SetExpiry changes the account expiry to ExpiresAt (nil clears it).
	SetExpiry bool
	ExpiresAt *time.Time
}

// UpdateUser applies changes. A role set here is the admin's choice and stops following the
// IdP. Disabling deletes the user's sessions and pending tokens.
func (s *Store) UpdateUser(ctx context.Context, id string, up UserUpdate) (*model.User, error) {
	err := s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE users SET
				role = coalesce($2, role),
				role_from_idp = CASE WHEN $2::text IS NOT NULL AND $2 <> role THEN false ELSE role_from_idp END,
				disabled = coalesce($3, disabled),
				name = coalesce($4, name),
				email = coalesce($5, email),
				expires_at = CASE WHEN $6 THEN $7 ELSE expires_at END
			WHERE id=$1`, id, up.Role, up.Disabled, up.Name, up.Email, up.SetExpiry, up.ExpiresAt)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if up.Disabled != nil && *up.Disabled {
			if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM user_tokens WHERE user_id=$1", id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetUser(ctx, id)
}

// DeleteUser removes a user and everything they own (sessions, tokens, credentials,
// identities, team memberships and product assignments).
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE teams SET members = array_remove(members, $1) WHERE $1 = ANY(members)", id); err != nil {
			return err
		}
		if err := dropFromGrants(ctx, tx, "user_ids", id); err != nil {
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
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE role='admin' AND NOT disabled").Scan(&n)
	return n, err
}

// SetTeamMembership makes userID a direct member of exactly the given teams.
func (s *Store) SetTeamMembership(ctx context.Context, userID string, teamIDs []string) error {
	if teamIDs == nil {
		teamIDs = []string{}
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE teams SET members = array_remove(members, $1), updated_at=now()
			WHERE $1 = ANY(members) AND NOT (id = ANY($2))`, userID, teamIDs); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE teams SET members = array_append(members, $1), updated_at=now()
			WHERE id = ANY($2) AND NOT ($1 = ANY(members))`, userID, teamIDs)
		return err
	})
}

// DirectTeams returns the ids of the teams userID is a direct member of.
func (s *Store) DirectTeams(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT id FROM teams WHERE $1 = ANY(members) ORDER BY name", userID)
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

// ExpireUsers disables accounts whose expiry date has passed, revokes their sessions, API
// tokens and pending links, and returns them (for the audit log).
func (s *Store) ExpireUsers(ctx context.Context) ([]model.UserRef, error) {
	var out []model.UserRef
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE users SET disabled = true
			WHERE expires_at IS NOT NULL AND expires_at <= now() AND NOT disabled
			RETURNING id, email, name, role, disabled`)
		if err != nil {
			return err
		}
		if out, err = scanUserRefs(rows); err != nil {
			return err
		}
		ids := make([]string, len(out))
		for i, u := range out {
			ids[i] = u.ID
		}
		if len(ids) == 0 {
			return nil
		}
		for _, q := range []string{"DELETE FROM sessions WHERE user_id = ANY($1)", "DELETE FROM api_tokens WHERE user_id = ANY($1)",
			"DELETE FROM user_tokens WHERE user_id = ANY($1)"} {
			if _, err := tx.Exec(ctx, q, ids); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// ---- local credentials ----

// LocalCredential is a username/password for the built-in local provider. An empty
// PasswordHash means the user was invited and has not chosen a password yet.
type LocalCredential struct {
	UserID         string
	Username       string
	PasswordHash   string
	MustChange     bool
	FailedAttempts int
	LockedUntil    *time.Time
}

const credCols = `lc.user_id, lc.username, lc.password_hash, lc.must_change, lc.failed_attempts, lc.locked_until`

func scanCred(row pgx.Row) (*LocalCredential, error) {
	var c LocalCredential
	if err := row.Scan(&c.UserID, &c.Username, &c.PasswordHash, &c.MustChange, &c.FailedAttempts, &c.LockedUntil); err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// GetLocalCredential looks up a local login by username.
func (s *Store) GetLocalCredential(ctx context.Context, username string) (*LocalCredential, error) {
	return scanCred(s.pool.QueryRow(ctx, "SELECT "+credCols+" FROM local_credentials lc WHERE lc.username=$1", username))
}

// FindLocalCredential looks up a local login by username or, failing that, by the email of a
// user with exactly one local login under that email.
func (s *Store) FindLocalCredential(ctx context.Context, login string) (*LocalCredential, error) {
	c, err := s.GetLocalCredential(ctx, login)
	if err == nil || !errors.Is(err, ErrNotFound) || !strings.Contains(login, "@") {
		return c, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+credCols+" FROM local_credentials lc JOIN users u ON u.id = lc.user_id WHERE lower(u.email) = lower($1) LIMIT 2", login)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []*LocalCredential
	for rows.Next() {
		c, err := scanCred(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(found) != 1 {
		return nil, ErrNotFound
	}
	return found[0], nil
}

// GetLocalCredentialByUser looks up a local login by user id.
func (s *Store) GetLocalCredentialByUser(ctx context.Context, userID string) (*LocalCredential, error) {
	return scanCred(s.pool.QueryRow(ctx, "SELECT "+credCols+" FROM local_credentials lc WHERE lc.user_id=$1", userID))
}

// NewLocalUser is a local account to create.
type NewLocalUser struct {
	Username     string
	Email        string
	Name         string
	Role         model.GlobalRole
	PasswordHash string // "" = invited, password chosen when the invite is accepted
	MustChange   bool
	CreatedBy    string
	// ExpiresAt disables the account once it passes (required for guests).
	ExpiresAt *time.Time
}

// CreateLocalUser creates a local user and its credential. ErrConflict when the username or
// email is taken by another local user.
func (s *Store) CreateLocalUser(ctx context.Context, in NewLocalUser) (*model.User, error) {
	id := NewID("usr")
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM local_credentials lc JOIN users u ON u.id = lc.user_id
			WHERE lower(u.email) = lower($1))`, in.Email).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return fmt.Errorf("%w: email", ErrConflict)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, provider, provider_kind, subject, role, created_by, expires_at)
			VALUES ($1,$2,$3,'local','local',$4,$5,$6,$7)`, id, in.Email, in.Name, in.Username, in.Role, in.CreatedBy, in.ExpiresAt); err != nil {
			return mapErr(err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO local_credentials (user_id, username, password_hash, must_change) VALUES ($1,$2,$3,$4)`,
			id, in.Username, in.PasswordHash, in.MustChange)
		return mapErr(err)
	})
	if err != nil {
		return nil, err
	}
	return s.GetUser(ctx, id)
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
		tag, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, provider, provider_kind, subject, role)
			VALUES ($1,$2,$3,'local','local',$3,'admin') ON CONFLICT (provider, subject) DO NOTHING`, id, email, username)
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

// MakeAdmin gives userID the admin role (break-glass recovery).
func (s *Store) MakeAdmin(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE users SET role='admin', role_from_idp=false, disabled=false WHERE id=$1", userID)
	return err
}

// SetPassword replaces a local password hash, clears lockout and revokes the user's API
// tokens: a token made by whoever knew the old password must not outlive it. With
// revokeSessions, every session ends too.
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
		if _, err := tx.Exec(ctx, "DELETE FROM api_tokens WHERE user_id=$1", userID); err != nil {
			return err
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

// ResetLoginFailures clears the failure counter and lockout.
func (s *Store) ResetLoginFailures(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE local_credentials SET failed_attempts=0, locked_until=NULL WHERE user_id=$1", userID)
	return err
}

// TouchLogin records the login time.
func (s *Store) TouchLogin(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE users SET last_login_at=now() WHERE id=$1", userID)
	return err
}

// ---- one-time tokens (invites, password resets, second-factor challenges) ----

// Token purposes.
const (
	TokenInvite   = "invite"
	TokenReset    = "reset"
	TokenMFA      = "mfa"
	TokenMFASetup = "mfa_setup" // signed in with a password, must set up a second factor first
)

// CreateUserToken stores a token hash for userID, replacing earlier tokens of the purpose.
func (s *Store) CreateUserToken(ctx context.Context, userID, purpose, hash string, ttl time.Duration, createdBy string) (time.Time, error) {
	exp := time.Now().Add(ttl)
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM user_tokens WHERE user_id=$1 AND purpose=$2", userID, purpose); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO user_tokens (id, user_id, purpose, token_hash, expires_at, created_by) VALUES ($1,$2,$3,$4,$5,$6)`,
			NewID("utk"), userID, purpose, hash, exp, createdBy)
		return err
	})
	return exp, err
}

// PeekUserToken returns the user of a live token without using it up.
func (s *Store) PeekUserToken(ctx context.Context, hash, purpose string) (string, time.Time, error) {
	var userID string
	var exp time.Time
	err := s.pool.QueryRow(ctx, "SELECT user_id, expires_at FROM user_tokens WHERE token_hash=$1 AND purpose=$2 AND expires_at > now()",
		hash, purpose).Scan(&userID, &exp)
	return userID, exp, mapErr(err)
}

// TakeUserToken consumes a live token (single use) and returns its user.
func (s *Store) TakeUserToken(ctx context.Context, hash, purpose string) (string, error) {
	var userID string
	err := s.pool.QueryRow(ctx, "DELETE FROM user_tokens WHERE token_hash=$1 AND purpose=$2 AND expires_at > now() RETURNING user_id",
		hash, purpose).Scan(&userID)
	return userID, mapErr(err)
}

// DeleteUserTokens revokes a user's tokens of one purpose.
func (s *Store) DeleteUserTokens(ctx context.Context, userID, purpose string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM user_tokens WHERE user_id=$1 AND purpose=$2", userID, purpose)
	return err
}

// UserTokenExpiry returns when the user's live token of the purpose expires (nil when none).
func (s *Store) UserTokenExpiry(ctx context.Context, userID, purpose string) (*time.Time, error) {
	var exp time.Time
	err := s.pool.QueryRow(ctx, "SELECT expires_at FROM user_tokens WHERE user_id=$1 AND purpose=$2 AND expires_at > now()", userID, purpose).Scan(&exp)
	if errors.Is(mapErr(err), ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &exp, nil
}

// ---- second factor (TOTP) ----

// MFA is a user's authenticator-app enrolment. Secret is encrypted by the caller.
type MFA struct {
	Secret    string
	EnabledAt *time.Time
	LastStep  int64
}

// GetMFA returns a user's enrolment (pending or enabled).
func (s *Store) GetMFA(ctx context.Context, userID string) (*MFA, error) {
	var m MFA
	err := s.pool.QueryRow(ctx, "SELECT secret, enabled_at, last_step FROM user_mfa WHERE user_id=$1", userID).Scan(&m.Secret, &m.EnabledAt, &m.LastStep)
	if err != nil {
		return nil, mapErr(err)
	}
	return &m, nil
}

// PutPendingMFA stores a new, not yet confirmed secret. It never replaces an enabled one.
func (s *Store) PutPendingMFA(ctx context.Context, userID, secret string) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO user_mfa (user_id, secret) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET secret=EXCLUDED.secret, last_step=0, created_at=now() WHERE user_mfa.enabled_at IS NULL`, userID, secret)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: two-factor authentication is already on", ErrConflict)
	}
	return err
}

// EnableMFA confirms the pending secret and stores the recovery code hashes.
func (s *Store) EnableMFA(ctx context.Context, userID string, step int64, codeHashes []string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE user_mfa SET enabled_at=now(), last_step=$2 WHERE user_id=$1 AND enabled_at IS NULL", userID, step)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return replaceRecoveryCodes(ctx, tx, userID, codeHashes)
	})
}

// UseMFAStep records a used time step; false when it (or a later one) was already used, which
// stops a code from being replayed.
func (s *Store) UseMFAStep(ctx context.Context, userID string, step int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE user_mfa SET last_step=$2 WHERE user_id=$1 AND enabled_at IS NOT NULL AND last_step < $2", userID, step)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// DeleteMFA turns the second factor off and removes the recovery codes.
func (s *Store) DeleteMFA(ctx context.Context, userID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM user_recovery_codes WHERE user_id=$1", userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM user_mfa WHERE user_id=$1", userID)
		return err
	})
}

// ReplaceRecoveryCodes stores a new set of recovery code hashes.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string) error {
	return s.tx(ctx, func(tx pgx.Tx) error { return replaceRecoveryCodes(ctx, tx, userID, codeHashes) })
}

func replaceRecoveryCodes(ctx context.Context, tx pgx.Tx, userID string, codeHashes []string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM user_recovery_codes WHERE user_id=$1", userID); err != nil {
		return err
	}
	for _, h := range codeHashes {
		if _, err := tx.Exec(ctx, "INSERT INTO user_recovery_codes (user_id, code_hash) VALUES ($1,$2)", userID, h); err != nil {
			return err
		}
	}
	return nil
}

// UseRecoveryCode marks an unused recovery code as used; false when there is none.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE user_recovery_codes SET used_at=now() WHERE user_id=$1 AND code_hash=$2 AND used_at IS NULL", userID, codeHash)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RecoveryCodesLeft counts unused recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM user_recovery_codes WHERE user_id=$1 AND used_at IS NULL", userID).Scan(&n)
	return n, err
}

// ---- sign-in methods (GitLab-style: one account, a password and any number of SSO identities) ----

// AddLocalCredential gives an existing user (for example an SSO user) a local sign-in with an
// empty password: they choose it from an invite link, or an admin sets a temporary one.
// ErrConflict when the user already has one or the username is taken.
func (s *Store) AddLocalCredential(ctx context.Context, userID, username string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO local_credentials (user_id, username, password_hash) VALUES ($1,$2,'')`, userID, username)
	return mapErr(err)
}

// RemoveLocalCredential removes a user's password sign-in, with its two-factor setup and pending
// invite or reset links. Their SSO sign-ins and sessions are untouched.
func (s *Store) RemoveLocalCredential(ctx context.Context, userID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM local_credentials WHERE user_id=$1", userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		for _, q := range []string{
			"DELETE FROM user_mfa WHERE user_id=$1",
			"DELETE FROM user_recovery_codes WHERE user_id=$1",
			"DELETE FROM user_tokens WHERE user_id=$1",
		} {
			if _, err := tx.Exec(ctx, q, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// IdentityOwner returns the user an SSO identity belongs to (ErrNotFound when unlinked).
func (s *Store) IdentityOwner(ctx context.Context, provider, subject string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, "SELECT user_id FROM user_identities WHERE provider=$1 AND subject=$2", provider, subject).Scan(&id)
	return id, mapErr(err)
}

// AddIdentityClaim records that userID is email at provider. ErrConflict when another user
// already claims or is linked with that email at the provider.
func (s *Store) AddIdentityClaim(ctx context.Context, userID, provider, email, createdBy string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	return s.tx(ctx, func(tx pgx.Tx) error {
		var other string
		err := tx.QueryRow(ctx, `SELECT user_id FROM user_identities WHERE provider=$1 AND lower(email)=$2 AND user_id <> $3 LIMIT 1`,
			provider, email, userID).Scan(&other)
		if err == nil {
			return fmt.Errorf("%w: another user signs in with this email at %s", ErrConflict, provider)
		} else if mapErr(err) != ErrNotFound {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO identity_claims (provider, email, user_id, created_by) VALUES ($1,$2,$3,$4)
			ON CONFLICT (provider, email) DO UPDATE SET created_by = EXCLUDED.created_by, created_at = now()
			WHERE identity_claims.user_id = EXCLUDED.user_id`, provider, email, userID, createdBy)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%w: another user is already waiting for this email at %s", ErrConflict, provider)
		}
		return nil
	})
}

// ListIdentityClaims returns the pending claims of a user.
func (s *Store) ListIdentityClaims(ctx context.Context, userID string) ([]model.IdentityClaim, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider, email, created_by, created_at FROM identity_claims WHERE user_id=$1 ORDER BY provider`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.IdentityClaim{}
	for rows.Next() {
		var c model.IdentityClaim
		if err := rows.Scan(&c.Provider, &c.Email, &c.CreatedBy, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteIdentityClaim drops a pending claim.
func (s *Store) DeleteIdentityClaim(ctx context.Context, userID, provider string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM identity_claims WHERE user_id=$1 AND provider=$2", userID, provider)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SignInCounts counts active users by how they can sign in. builtinAdmin (the break-glass
// username) is left out of PasswordOnly: turning off local sign-in is expected to affect it.
type SignInCounts struct {
	PasswordOnly int `json:"password_only"`
	SSOOnly      int `json:"sso_only"`
	Both         int `json:"both"`
}

func (s *Store) CountSignInMethods(ctx context.Context, builtinAdmin string) (SignInCounts, error) {
	var c SignInCounts
	err := s.pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE lc.user_id IS NOT NULL AND lc.username <> $1 AND NOT sso),
			count(*) FILTER (WHERE lc.user_id IS NULL AND sso),
			count(*) FILTER (WHERE lc.user_id IS NOT NULL AND sso)
		FROM (SELECT u.id, EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id) AS sso FROM users u WHERE NOT u.disabled) x
		LEFT JOIN local_credentials lc ON lc.user_id = x.id`, builtinAdmin).Scan(&c.PasswordOnly, &c.SSOOnly, &c.Both)
	return c, err
}

// CountOnlyThrough counts active users who can sign in only through these providers: no password
// and no identity at any other provider. Used to warn before disabling or deleting providers.
func (s *Store) CountOnlyThrough(ctx context.Context, providers []string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users u
		WHERE NOT u.disabled
		  AND NOT EXISTS (SELECT 1 FROM local_credentials lc WHERE lc.user_id = u.id)
		  AND EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id)
		  AND NOT EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id AND NOT (i.provider = ANY($1)))`, providers).Scan(&n)
	return n, err
}
