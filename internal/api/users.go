package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/authn"
	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// ---- users: list, detail, lookup, roles ----

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	q := r.URL.Query()
	f := store.UserFilter{Q: q.Get("q"), Role: model.GlobalRole(q.Get("role")), Disabled: queryBool(r, "disabled"),
		Kind: q.Get("kind"), Status: q.Get("status")}
	if a := queryBool(r, "admin"); a != nil && *a {
		f.Role = model.GlobalAdmin
	}
	if f.Role != "" && !model.ValidGlobalRole(f.Role) {
		return errInvalid("role", "Unknown role.")
	}
	page, err := s.Store.ListUsers(r.Context(), f, pageReq(r))
	if err != nil {
		return err
	}
	if err := s.Store.MarkNoAccess(r.Context(), page.Items); err != nil {
		return err
	}
	return ok(w, page)
}

// userDetail is GET /users/{id}: the user, how they sign in, and what they're assigned to.
type userDetail struct {
	*model.User
	InviteExpiresAt *time.Time `json:"invite_expires_at,omitempty"`
	TeamIDs         []string   `json:"team_ids"`
	// Products are the products the user can access and their level (empty for admins and
	// auditors, who cover every product).
	Products    []userProduct `json:"products"`
	MFARequired bool          `json:"mfa_required"`
}

func (s *Server) userDetailOf(ctx context.Context, id string) (*userDetail, error) {
	u, err := s.Store.GetUserDetail(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("User")
	} else if err != nil {
		return nil, err
	}
	d := &userDetail{User: u, MFARequired: s.Auth.Security(ctx).MFARequired(u.Role)}
	if u.Pending {
		if d.InviteExpiresAt, err = s.Store.UserTokenExpiry(ctx, u.ID, store.TokenInvite); err != nil {
			return nil, err
		}
	}
	if d.TeamIDs, err = s.Store.DirectTeams(ctx, u.ID); err != nil {
		return nil, err
	}
	sub, err := s.Store.SubjectFor(ctx, u)
	if err != nil {
		return nil, err
	}
	names, err := s.productNames(ctx)
	if err != nil {
		return nil, err
	}
	d.Products = []userProduct{}
	for id, level := range sub.Products {
		d.Products = append(d.Products, userProduct{ID: id, Name: names[id], Level: level, Owner: level == model.LevelOwner})
	}
	sort.Slice(d.Products, func(i, j int) bool { return d.Products[i].Name < d.Products[j].Name })
	return d, nil
}

func (s *Server) getUser(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	d, err := s.userDetailOf(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return ok(w, d)
}

func (s *Server) lookupUsers(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	list, err := s.Store.LookupUsers(r.Context(), r.URL.Query().Get("q"), 20)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list})
}

// userProduct is a product a user can access, with their level on it.
type userProduct struct {
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Level model.AccessLevel `json:"level"`
	Owner bool              `json:"owner"`
}

// roleInfo describes an account type for the UI.
type roleInfo struct {
	ID          model.GlobalRole   `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	SourceCap   model.Role         `json:"source_cap"`
	Permissions []authz.Permission `json:"permissions"`
	MFARequired bool               `json:"mfa_required"`
}

var roleText = map[model.GlobalRole][2]string{
	model.GlobalAdmin:   {"Admin", "Full access to everything: every product, the Fleet, the Catalog, users, teams, access, sign-in and settings."},
	model.GlobalAuditor: {"Auditor", "Reads every product's logs, the Fleet, the Catalog, the audit log, users, teams and settings, without changing anything."},
	model.GlobalMember:  {"Member", "Gets only what access grants give them, as owner or viewer of products. With no grants they have no access yet."},
	model.GlobalGuest:   {"Guest", "A third party with an expiry date. Tails, reads and searches the logs of the products granted to them, without downloads."},
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	sec := s.Auth.Security(r.Context())
	out := make([]roleInfo, 0, len(model.GlobalRoles))
	for _, role := range model.GlobalRoles {
		t := roleText[role]
		out = append(out, roleInfo{ID: role, Name: t[0], Description: t[1], SourceCap: authz.SourceRole(role),
			Permissions: authz.RolePermissions(role), MFARequired: sec.MFARequired(role)})
	}
	return ok(w, map[string]any{"items": out, "admin_registration": sec.AdminRegistration})
}

// ---- create (invite / temporary password) ----

type newUserBody struct {
	Email    string           `json:"email"`
	Name     string           `json:"name"`
	Username string           `json:"username"`
	Role     model.GlobalRole `json:"role"`
	// Teams and Products accept ids or names (bulk import uses names). Products become a
	// viewer grant for the new user.
	Teams    []string `json:"teams"`
	Products []string `json:"products"`
	// ExpiresAt disables the account once it passes (required for guests).
	ExpiresAt *time.Time `json:"expires_at"`
	// Mode: "invite" (copy a link, the user picks a password) or "password" (temporary
	// password they must change).
	Mode string `json:"mode"`
}

type newUserResult struct {
	User      *model.User `json:"user,omitempty"`
	InviteURL string      `json:"invite_url,omitempty"`
	Password  string      `json:"password,omitempty"`
	ExpiresAt *time.Time  `json:"expires_at,omitempty"`
}

var usernameOK = func(u string) bool {
	if len(u) < 2 || len(u) > 100 {
		return false
	}
	for _, c := range u {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("._-@+", c)) {
			return false
		}
	}
	return true
}

// lookups resolves team and product names/ids for user creation.
type lookups struct {
	teams    map[string]string // id or lower(name) -> id
	products map[string]string
}

// checkTeamMembers verifies every direct member is an existing user (and drops duplicates).
func (s *Server) checkTeamMembers(ctx context.Context, t *model.Team) error {
	seen := map[string]bool{}
	out := t.Members[:0]
	for _, id := range t.Members {
		if id = strings.TrimSpace(id); id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if _, err := s.Store.GetUser(ctx, id); errors.Is(err, store.ErrNotFound) {
			return errInvalid("members", fmt.Sprintf("There is no user %q. Add people who already have an account.", id))
		} else if err != nil {
			return err
		}
		out = append(out, id)
	}
	t.Members = out
	return nil
}

func (s *Server) loadLookups(ctx context.Context) (*lookups, error) {
	l := &lookups{teams: map[string]string{}, products: map[string]string{}}
	teams, err := s.Store.ListTeams(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range teams {
		l.teams[t.ID], l.teams[strings.ToLower(t.Name)] = t.ID, t.ID
	}
	ps, err := s.Store.ListProducts(ctx, store.ProductFilter{Vis: store.Visibility{All: true}})
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		l.products[p.ID], l.products[strings.ToLower(p.Name)] = p.ID, p.ID
		if p.DisplayName != "" {
			l.products[strings.ToLower(p.DisplayName)] = p.ID
		}
	}
	return l, nil
}

func resolveRefs(field string, in []string, known map[string]string, what string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range in {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		id, ok := known[x]
		if !ok {
			id, ok = known[strings.ToLower(x)]
		}
		if !ok {
			return nil, errInvalid(field, fmt.Sprintf("There is no %s called %q.", what, x))
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body newUserBody
	if err := decode(r, &body); err != nil {
		return err
	}
	l, err := s.loadLookups(r.Context())
	if err != nil {
		return err
	}
	res, err := s.createOne(r, rc, body, l)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, res)
}

// createOne validates and creates one local user, assigns teams and products, and returns
// the invite link or temporary password.
func (s *Server) createOne(r *http.Request, rc *reqCtx, b newUserBody, l *lookups) (*newUserResult, error) {
	ctx := r.Context()
	if !s.Auth.LocalEnabled() {
		return nil, newErr(http.StatusConflict, "conflict", "Local sign-in is turned off, so local users couldn't sign in.").
			withHint("Turn on local sign-in (Helm: auth.local.enabled, env AVALOK_AUTH_LOCAL=true).")
	}
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	b.Name = strings.TrimSpace(b.Name)
	b.Username = strings.ToLower(strings.TrimSpace(b.Username))
	if b.Mode == "" {
		b.Mode = "invite"
	}
	if b.Role == "" {
		b.Role = model.GlobalMember
	}
	if a, err := mail.ParseAddress(b.Email); err != nil || a.Address != b.Email {
		return nil, errInvalid("email", "Enter a valid email address.")
	}
	if len(b.Name) > 200 {
		return nil, errInvalid("name", "Keep the name under 200 characters.")
	}
	if b.Username == "" {
		b.Username = b.Email
	}
	if !usernameOK(b.Username) {
		return nil, errInvalid("username", "Use 2–100 lowercase letters, digits and . _ - @ +")
	}
	if b.Mode != "invite" && b.Mode != "password" {
		return nil, errInvalid("mode", "Choose invite or password.")
	}
	if !model.ValidGlobalRole(b.Role) {
		return nil, errInvalid("role", "Choose Admin, Auditor, Member or Guest.")
	}
	if err := checkExpiry(b.Role, b.ExpiresAt); err != nil {
		return nil, err
	}
	sec := s.Auth.Security(ctx)
	if b.Role == model.GlobalAdmin && sec.AdminRegistrationBlocked() {
		return nil, errInvalid("role", "New users can't start out as Admin.").
			withHint("Add them with another role and promote them once they have signed in, or allow admin registration in Admin → Settings.")
	}
	teams, err := resolveRefs("teams", b.Teams, l.teams, "team")
	if err != nil {
		return nil, err
	}
	products, err := resolveRefs("products", b.Products, l.products, "product")
	if err != nil {
		return nil, err
	}
	if existing, err := s.Store.UsersByEmail(ctx, b.Email); err != nil {
		return nil, err
	} else if len(existing) > 0 {
		e := errInvalid("email", "Someone with this email already has an Avalok account.")
		if existing[0].Username == "" {
			e = e.withHint("They sign in with single sign-on. To let them use a password too, open their account and choose Set a password.")
		}
		return nil, e
	}
	if _, err := s.Store.GetLocalCredential(ctx, b.Username); err == nil {
		return nil, errInvalid("username", "This username is taken.")
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	_, actor := rc.actor()
	nu := store.NewLocalUser{Username: b.Username, Email: b.Email, Name: b.Name, Role: b.Role, CreatedBy: actor, ExpiresAt: b.ExpiresAt}
	res := &newUserResult{}
	if b.Mode == "password" {
		res.Password = authn.GeneratePassword()
		if nu.PasswordHash, err = authn.HashPassword(res.Password); err != nil {
			return nil, err
		}
		nu.MustChange = true
	}
	u, err := s.Store.CreateLocalUser(ctx, nu)
	if errors.Is(err, store.ErrConflict) {
		return nil, errInvalid("email", "Someone with this email or username already has an Avalok account.")
	} else if err != nil {
		return nil, err
	}
	if len(teams) > 0 {
		if err := s.Store.SetTeamMembership(ctx, u.ID, teams); err != nil {
			return nil, err
		}
	}
	if len(products) > 0 {
		g := &model.AccessGrant{Level: model.LevelViewer, Scope: model.ScopeProducts, ProductIDs: products,
			UserIDs: []string{u.ID}, CreatedBy: actor, Note: "Added when the account was created"}
		if err := s.Store.CreateAccessGrant(ctx, g); err != nil {
			return nil, err
		}
	}
	if b.Mode == "invite" {
		tok, exp, err := s.Auth.IssueUserToken(ctx, u.ID, store.TokenInvite, actor)
		if err != nil {
			return nil, err
		}
		res.InviteURL, res.ExpiresAt = s.serverURL(r)+"/invite/"+tok, &exp
	}
	res.User = u
	s.audit(r, rc, model.AuditUserInvite, "user", u.ID, u.Email, "success",
		map[string]any{"role": b.Role, "mode": b.Mode, "teams": teams, "products": products})
	if len(teams) > 0 || len(products) > 0 {
		s.policyChanged()
	}
	return res, nil
}

const maxBulkUsers = 500

func (s *Server) bulkCreateUsers(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body struct {
		Mode  string        `json:"mode"`
		Users []newUserBody `json:"users"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if len(body.Users) == 0 {
		return errInvalid("users", "Add at least one person.")
	}
	if len(body.Users) > maxBulkUsers {
		return errInvalid("users", fmt.Sprintf("Import at most %d people at a time.", maxBulkUsers))
	}
	l, err := s.loadLookups(r.Context())
	if err != nil {
		return err
	}
	type row struct {
		Email string `json:"email"`
		*newUserResult
		Error string `json:"error,omitempty"`
	}
	out := make([]row, 0, len(body.Users))
	created := 0
	for _, u := range body.Users {
		if u.Mode == "" {
			u.Mode = body.Mode
		}
		res, err := s.createOne(r, rc, u, l)
		x := row{Email: strings.ToLower(strings.TrimSpace(u.Email)), newUserResult: res}
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				x.Error = ae.Detail
			} else {
				s.Log.Error("bulk user create failed", "email", u.Email, "error", err)
				x.Error = "Something went wrong on the server."
			}
		} else {
			created++
		}
		out = append(out, x)
	}
	return ok(w, map[string]any{"created": created, "failed": len(out) - created, "results": out})
}

// ---- change ----

func (s *Server) patchUser(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	u, err := s.userByID(ctx, r.PathValue("id"))
	if err != nil {
		return err
	}
	var body struct {
		Role     *model.GlobalRole `json:"role"`
		IsAdmin  *bool             `json:"is_admin"` // older clients
		Disabled *bool             `json:"disabled"`
		Name     *string           `json:"name"`
		Email    *string           `json:"email"`
		TeamIDs  *[]string         `json:"team_ids"`
		// ExpiresAt: a timestamp sets the account expiry, null clears it.
		ExpiresAt json.RawMessage `json:"expires_at"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Role == nil && body.IsAdmin != nil {
		role := model.GlobalMember
		if *body.IsAdmin {
			role = model.GlobalAdmin
		} else if !u.IsAdmin {
			role = u.Role
		}
		body.Role = &role
	}
	self := u.ID == rc.P.User.ID
	up := store.UserUpdate{Disabled: body.Disabled}
	changes := map[string]any{}
	if body.Role != nil && *body.Role != u.Role {
		if !model.ValidGlobalRole(*body.Role) {
			return errInvalid("role", "Choose Admin, Auditor, Member or Guest.")
		}
		if self {
			return errForbidden("You cannot change your own role.").withHint("Ask another administrator to do it.")
		}
		if u.IsAdmin {
			if err := s.keepAnAdmin(ctx, u); err != nil {
				return err
			}
		}
		if *body.Role == model.GlobalAdmin {
			if err := s.checkPromotion(ctx, u); err != nil {
				return err
			}
		}
		up.Role = body.Role
		changes["role"] = *body.Role
	}
	if body.Disabled != nil && *body.Disabled != u.Disabled {
		if self && *body.Disabled {
			return errForbidden("You cannot disable your own account.").withHint("Ask another administrator to do it.")
		}
		if *body.Disabled && u.IsAdmin {
			if err := s.keepAnAdmin(ctx, u); err != nil {
				return err
			}
		}
		changes["disabled"] = *body.Disabled
	}
	if len(body.ExpiresAt) > 0 {
		var exp *time.Time
		if string(body.ExpiresAt) != "null" {
			var t time.Time
			if err := json.Unmarshal(body.ExpiresAt, &t); err != nil {
				return errInvalid("expires_at", "Use a date and time, e.g. 2027-03-31T00:00:00Z, or null to remove the expiry.")
			}
			if !t.After(time.Now()) {
				return errInvalid("expires_at", "Pick an expiry date in the future.")
			}
			exp = &t
		}
		if self && exp != nil {
			return errForbidden("You cannot set an expiry date on your own account.")
		}
		up.SetExpiry, up.ExpiresAt = true, exp
		changes["expires_at"] = exp
	}
	{
		role, exp := u.Role, u.ExpiresAt
		if up.Role != nil {
			role = *up.Role
		}
		if up.SetExpiry {
			exp = up.ExpiresAt
		}
		if role == model.GlobalGuest && exp == nil {
			return errInvalid("expires_at", "Guest accounts need an expiry date.")
		}
	}
	local := u.Username != ""
	if body.Name != nil && strings.TrimSpace(*body.Name) != u.Name {
		if !local {
			return errInvalid("name", "This user's name comes from single sign-on.")
		}
		n := strings.TrimSpace(*body.Name)
		if len(n) > 200 {
			return errInvalid("name", "Keep the name under 200 characters.")
		}
		up.Name = &n
		changes["name"] = n
	}
	if body.Email != nil && !strings.EqualFold(strings.TrimSpace(*body.Email), u.Email) {
		if !local {
			return errInvalid("email", "This user's email comes from single sign-on.")
		}
		e := strings.ToLower(strings.TrimSpace(*body.Email))
		if a, err := mail.ParseAddress(e); err != nil || a.Address != e {
			return errInvalid("email", "Enter a valid email address.")
		}
		others, err := s.Store.UsersByEmail(ctx, e)
		if err != nil {
			return err
		}
		if len(others) > 0 {
			return errInvalid("email", "Someone else already uses this email.")
		}
		up.Email = &e
		changes["email"] = e
	}
	var teamIDs []string
	if body.TeamIDs != nil {
		l, err := s.loadLookups(ctx)
		if err != nil {
			return err
		}
		if teamIDs, err = resolveRefs("team_ids", *body.TeamIDs, l.teams, "team"); err != nil {
			return err
		}
	}
	if _, err := s.Store.UpdateUser(ctx, u.ID, up); err != nil {
		return err
	}
	if body.TeamIDs != nil {
		ids := teamIDs
		if err := s.Store.SetTeamMembership(ctx, u.ID, ids); err != nil {
			return err
		}
		changes["teams"] = ids
		s.policyChanged()
	}
	if len(changes) > 0 {
		s.audit(r, rc, model.AuditUpdate, "user", u.ID, u.Email, "success", changes)
	}
	s.userChanged(u.ID)
	d, err := s.userDetailOf(ctx, u.ID)
	if err != nil {
		return err
	}
	return ok(w, d)
}

// checkPromotion enforces the admin registration policy: when blocked, only an active user
// who has already signed in (and set up 2FA where Admins need it) can become an admin.
func (s *Server) checkPromotion(ctx context.Context, u *model.User) error {
	sec := s.Auth.Security(ctx)
	if !sec.AdminRegistrationBlocked() {
		return nil
	}
	switch {
	case u.Disabled:
		return errInvalid("role", "Enable the account before making it an admin.")
	case u.Pending || u.LastLoginAt == nil:
		return errInvalid("role", "Only people who have signed in can become admins.").
			withHint("Admin registration is blocked: ask them to accept their invite and sign in first.")
	case sec.MFARequired(model.GlobalAdmin) && u.HasPassword && !u.MFAEnabled:
		return errInvalid("role", "Admins must use two-factor authentication. Ask them to turn it on in their profile first.")
	}
	return nil
}

// ---- invites, passwords, second factor ----

func (s *Server) localUser(ctx context.Context, id string) (*model.User, error) {
	u, err := s.userByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u.Username == "" {
		return nil, newErr(http.StatusConflict, "conflict", "This user signs in with single sign-on and has no local password.")
	}
	return u, nil
}

func (s *Server) reinviteUser(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.localUser(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if !u.Pending {
		return newErr(http.StatusConflict, "conflict", "This user has already accepted their invite.").
			withHint("Use Reset password instead.")
	}
	if u.Disabled {
		return newErr(http.StatusConflict, "conflict", "Enable the account first.")
	}
	_, actor := rc.actor()
	tok, exp, err := s.Auth.IssueUserToken(r.Context(), u.ID, store.TokenInvite, actor)
	if err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUserInvite, "user", u.ID, u.Email, "success", map[string]any{"reissued": true})
	return ok(w, newUserResult{InviteURL: s.serverURL(r) + "/invite/" + tok, ExpiresAt: &exp})
}

func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.localUser(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.Store.DeleteUserTokens(r.Context(), u.ID, store.TokenInvite); err != nil {
		return err
	}
	// An SSO user who never chose the password goes back to SSO only.
	if u.Pending && len(u.SSOProviders) > 0 {
		if err := s.Store.RemoveLocalCredential(r.Context(), u.ID); err != nil {
			return err
		}
	}
	s.audit(r, rc, model.AuditUpdate, "user", u.ID, u.Email, "success", map[string]any{"invite": "revoked"})
	return noContent(w)
}

func (s *Server) resetUserPassword(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.localUser(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.ID == rc.P.User.ID {
		return errForbidden("Change your own password in your profile.")
	}
	if u.Pending {
		return newErr(http.StatusConflict, "conflict", "This user hasn't accepted their invite yet.").withHint("Copy a new invite link instead.")
	}
	var body struct {
		Mode string `json:"mode"` // link | temporary
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	res := newUserResult{}
	_, actor := rc.actor()
	switch body.Mode {
	case "", "link":
		body.Mode = "link"
		tok, exp, err := s.Auth.IssueUserToken(r.Context(), u.ID, store.TokenReset, actor)
		if err != nil {
			return err
		}
		res.InviteURL, res.ExpiresAt = s.serverURL(r)+"/reset/"+tok, &exp
	case "temporary":
		if res.Password, err = s.Auth.SetTemporaryPassword(r.Context(), u.ID); err != nil {
			return err
		}
		s.streams.recheckAll() // their sessions ended
	default:
		return errInvalid("mode", "Choose link or temporary.")
	}
	s.audit(r, rc, model.AuditPasswordReset, "user", u.ID, u.Email, "success", map[string]any{"mode": body.Mode})
	return ok(w, res)
}

func (s *Server) unlockUser(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.localUser(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.Store.ResetLoginFailures(r.Context(), u.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", u.ID, u.Email, "success", map[string]any{"unlocked": true})
	return s.writeUser(w, r, u.ID)
}

func (s *Server) resetUserMFA(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.localUser(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.ID == rc.P.User.ID {
		return errForbidden("Manage your own two-factor authentication in your profile.")
	}
	if !u.MFAEnabled {
		return authn.ErrMFANotEnabled
	}
	if err := s.Auth.DisableMFA(r.Context(), u.ID); err != nil {
		return err
	}
	// Sessions that were opened with the old device end too.
	if err := s.Store.DeleteUserSessions(r.Context(), u.ID); err != nil {
		return err
	}
	s.streams.recheckAll()
	s.audit(r, rc, model.AuditMFADisable, "user", u.ID, u.Email, "success", map[string]any{"by_admin": true})
	return s.writeUser(w, r, u.ID)
}

func (s *Server) unlinkUserIdentity(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.userByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.unlinkIdentity(r, u.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", u.ID, u.Email, "success", map[string]any{"unlinked": r.PathValue("provider")})
	return s.writeUser(w, r, u.ID)
}

func (s *Server) writeUser(w http.ResponseWriter, r *http.Request, id string) error {
	d, err := s.userDetailOf(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, d)
}

// ---- security settings ----

func (s *Server) getSecuritySettings(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	return ok(w, s.securityView(r.Context()))
}

func (s *Server) securityView(ctx context.Context) map[string]any {
	sec := s.Auth.Security(ctx)
	if sec.RequireMFARoles == nil {
		sec.RequireMFARoles = []model.GlobalRole{}
	}
	return map[string]any{
		"admin_registration": map[bool]string{true: "blocked", false: "allowed"}[sec.AdminRegistrationBlocked()],
		"require_mfa_roles":  sec.RequireMFARoles,
		"link_by_email":      sec.LinkByEmailEnabled(),
	}
}

func (s *Server) putSecuritySettings(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body struct {
		AdminRegistration *string             `json:"admin_registration"`
		RequireMFARoles   *[]model.GlobalRole `json:"require_mfa_roles"`
		LinkByEmail       *bool               `json:"link_by_email"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	sec := s.Auth.Security(r.Context())
	if body.AdminRegistration != nil {
		if *body.AdminRegistration != "blocked" && *body.AdminRegistration != "allowed" {
			return errInvalid("admin_registration", "Choose blocked or allowed.")
		}
		sec.AdminRegistration = *body.AdminRegistration
	}
	if body.RequireMFARoles != nil {
		roles := []model.GlobalRole{}
		seen := map[model.GlobalRole]bool{}
		for _, role := range *body.RequireMFARoles {
			if !model.ValidGlobalRole(role) {
				return errInvalid("require_mfa_roles", "Unknown role "+string(role)+".")
			}
			if !seen[role] {
				seen[role] = true
				roles = append(roles, role)
			}
		}
		sec.RequireMFARoles = roles
	}
	if body.LinkByEmail != nil {
		sec.LinkByEmail = body.LinkByEmail
	}
	if err := s.Store.PutSetting(r.Context(), authn.SecuritySettingsKey, sec); err != nil {
		return err
	}
	view := s.securityView(r.Context())
	s.audit(r, rc, model.AuditUpdate, "settings", "security", "", "success", view)
	return ok(w, view)
}

// ---- sign-in methods on any account (GitLab-style) ----

// addUserPassword gives a user without a password (typically an SSO user) a password sign-in on
// the same account: an invite link to choose it, or a temporary password.
func (s *Server) addUserPassword(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	u, err := s.userByID(ctx, r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.Username != "" {
		return newErr(http.StatusConflict, "conflict", "This user already has a password sign-in.").
			withHint("Use Reset password, or copy a new invite link if they haven't chosen one yet.")
	}
	if u.Disabled {
		return newErr(http.StatusConflict, "conflict", "Enable the account first.")
	}
	if !s.Auth.LocalEnabled() {
		return newErr(http.StatusConflict, "conflict", "Local sign-in is turned off, so a password couldn't be used.").
			withHint("Turn on local sign-in (Helm: auth.local.enabled, env AVALOK_AUTH_LOCAL=true).")
	}
	var body struct {
		Mode     string `json:"mode"` // invite | temporary
		Username string `json:"username"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	username := strings.ToLower(strings.TrimSpace(body.Username))
	if username == "" {
		username = strings.ToLower(u.Email)
	}
	if !usernameOK(username) {
		return errInvalid("username", "Use 2–100 lowercase letters, digits and . _ - @ +")
	}
	if body.Mode == "" {
		body.Mode = "invite"
	}
	if body.Mode != "invite" && body.Mode != "temporary" {
		return errInvalid("mode", "Choose invite or temporary.")
	}
	if err := s.Store.AddLocalCredential(ctx, u.ID, username); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("username", "This username is taken.")
		}
		return err
	}
	res := newUserResult{}
	_, actor := rc.actor()
	if body.Mode == "invite" {
		tok, exp, err := s.Auth.IssueUserToken(ctx, u.ID, store.TokenInvite, actor)
		if err != nil {
			return err
		}
		res.InviteURL, res.ExpiresAt = s.serverURL(r)+"/invite/"+tok, &exp
	} else {
		if res.Password, err = s.Auth.SetTemporaryPassword(ctx, u.ID); err != nil {
			return err
		}
		s.streams.recheckAll() // their sessions ended
	}
	s.audit(r, rc, model.AuditPasswordAdd, "user", u.ID, u.Email, "success", map[string]any{"mode": body.Mode, "username": username})
	if res.User, err = s.Store.GetUser(ctx, u.ID); err != nil {
		return err
	}
	return ok(w, res)
}

// removeUserPassword takes away a user's password sign-in; they keep signing in with SSO.
func (s *Server) removeUserPassword(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	u, err := s.localUser(ctx, r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.ID == rc.P.User.ID {
		return errForbidden("You cannot remove your own password.").withHint("Ask another administrator to do it.")
	}
	if u.Username == authn.LocalAdminUsername {
		return errForbidden("The built-in admin keeps its password: it's the way back in when single sign-on breaks.").
			withHint("Turn off local sign-in instead; `avalok admin reset-password` still works from the server.")
	}
	if len(u.SSOProviders) == 0 {
		return newErr(http.StatusConflict, "conflict", "This is their only way to sign in.").
			withHint("Link a single sign-on account first (Add sign-in), or disable the user instead.")
	}
	if err := s.Store.RemoveLocalCredential(ctx, u.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditPasswordRemove, "user", u.ID, u.Email, "success", nil)
	return s.writeUser(w, r, u.ID)
}

// addUserIdentity links an SSO sign-in to a user by hand: by the IdP's user ID (linked now), or
// by their email at the IdP (linked at their next sign-in with it).
func (s *Server) addUserIdentity(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	u, err := s.userByID(ctx, r.PathValue("id"))
	if err != nil {
		return err
	}
	var body struct {
		Provider string `json:"provider"`
		Email    string `json:"email"`
		Subject  string `json:"subject"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	p, err := s.Store.GetAuthProvider(ctx, body.Provider, false)
	if errors.Is(err, store.ErrNotFound) {
		return errInvalid("provider", "Choose a single sign-on provider.")
	} else if err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	subject := strings.TrimSpace(body.Subject)
	_, actor := rc.actor()
	switch {
	case subject != "":
		if owner, err := s.Store.IdentityOwner(ctx, p.ID, subject); err == nil && owner != u.ID {
			who := owner
			if o, err := s.Store.GetUser(ctx, owner); err == nil {
				who = o.Email
			}
			return errInvalid("subject", "This sign-in already belongs to "+who+".").
				withHint("Unlink it from that account first. If it's a duplicate created by single sign-on, delete it.")
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := s.Store.LinkIdentity(ctx, u.ID, store.UserLogin{Provider: p.ID, ProviderKind: p.Kind, Subject: subject, Email: email}); err != nil {
			return err
		}
		s.audit(r, rc, model.AuditIdentityLink, "user", u.ID, u.Email, "success", map[string]any{"provider": p.ID, "by": "admin"})
	case email != "":
		if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
			return errInvalid("email", "Enter a valid email address.")
		}
		if err := s.Store.AddIdentityClaim(ctx, u.ID, p.ID, email, actor); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errInvalid("email", strings.TrimPrefix(err.Error(), store.ErrConflict.Error()+": "))
			}
			return err
		}
		s.audit(r, rc, model.AuditIdentityClaim, "user", u.ID, u.Email, "success", map[string]any{"provider": p.ID, "email": email})
	default:
		return errInvalid("email", "Enter their email at the identity provider, or their user ID there.")
	}
	return s.writeUser(w, r, u.ID)
}

func (s *Server) deleteIdentityClaim(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.userByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.Store.DeleteIdentityClaim(r.Context(), u.ID, r.PathValue("provider")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Pending sign-in")
		}
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", u.ID, u.Email, "success", map[string]any{"identity_claim_removed": r.PathValue("provider")})
	return s.writeUser(w, r, u.ID)
}

// signInSummary counts who can sign in how, and (?without=p1,p2) how many people sign in only
// through those providers. The UI uses it to warn before turning a sign-in method off.
func (s *Server) signInSummary(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	ctx := r.Context()
	c, err := s.Store.CountSignInMethods(ctx, authn.LocalAdminUsername)
	if err != nil {
		return err
	}
	out := map[string]any{"password_only": c.PasswordOnly, "sso_only": c.SSOOnly, "both": c.Both}
	if raw := strings.TrimSpace(r.URL.Query().Get("without")); raw != "" {
		n, err := s.Store.CountOnlyThrough(ctx, strings.Split(raw, ","))
		if err != nil {
			return err
		}
		out["only_through"] = n
	}
	return ok(w, out)
}

// checkExpiry validates an account expiry for a new account of type role: guests need one, and
// it must be in the future.
func checkExpiry(role model.GlobalRole, exp *time.Time) error {
	if exp == nil {
		if role == model.GlobalGuest {
			return errInvalid("expires_at", "Guest accounts need an expiry date.")
		}
		return nil
	}
	if !exp.After(time.Now()) {
		return errInvalid("expires_at", "Pick an expiry date in the future.")
	}
	return nil
}
