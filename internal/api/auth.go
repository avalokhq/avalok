package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/avalokhq/avalok/internal/agent/install"
	"github.com/avalokhq/avalok/internal/authn"
	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/version"
)

// permissions is the /me Permissions object driving UI affordances.
type permissions struct {
	Admin bool             `json:"admin"`
	Role  model.GlobalRole `json:"role"`
	// Perms are the account type's permissions, plus the owner ones for product owners.
	Perms []authz.Permission `json:"perms"`
	// HasAccess is false for someone with nothing granted yet (they see an empty page).
	HasAccess bool `json:"has_access"`
	// OwnsProducts: the caller owns at least one product (manages viewer access to it).
	OwnsProducts bool `json:"owns_products"`
	CanDownload  bool `json:"can_download"`
	// Fleet and Catalog: admins change them, auditors read them, nobody else sees them.
	CanViewFleet     bool       `json:"can_view_fleet"`
	CanManageFleet   bool       `json:"can_manage_fleet"`
	CanViewCatalog   bool       `json:"can_view_catalog"`
	CanManageCatalog bool       `json:"can_manage_catalog"`
	MaxRole          model.Role `json:"max_role"`
}

func permissionsFor(sub *authz.Subject) permissions {
	role := sub.Role
	if sub.Admin {
		role = model.GlobalAdmin
	}
	return permissions{Admin: sub.Admin, Role: role, Perms: sub.Permissions(), HasAccess: sub.HasAccess(),
		OwnsProducts: sub.OwnsAny(), CanDownload: sub.CanDownload(),
		CanViewFleet: sub.Has(authz.PermFleetRead), CanManageFleet: sub.Has(authz.PermFleetManage),
		CanViewCatalog: sub.Has(authz.PermCatalogRead), CanManageCatalog: sub.Has(authz.PermCatalogManage),
		MaxRole: sub.MaxRole()}
}

func (s *Server) authOptions(w http.ResponseWriter, r *http.Request) error {
	providers, err := s.Auth.Options(r.Context())
	if err != nil {
		return err
	}
	st := s.loadSettings(r.Context())
	return ok(w, map[string]any{
		"local":     s.Auth.LocalEnabled(),
		"providers": providers,
		"banner":    st.LoginBanner,
		"org_name":  st.OrgName,
		"sso_ready": s.Auth.PublicURL() != nil,
	})
}

func (s *Server) localLogin(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if strings.TrimSpace(body.Username) == "" || body.Password == "" {
		e := errInvalid("", "Enter your username and password.")
		e.Fields = map[string]string{}
		if strings.TrimSpace(body.Username) == "" {
			e.Fields["username"] = "Username is required."
		}
		if body.Password == "" {
			e.Fields["password"] = "Password is required."
		}
		return e
	}
	if err := s.checkLoginOrigin(r); err != nil {
		return err
	}
	ip := s.clientIP(r)
	u, mustChange, err := s.Auth.LoginLocal(r.Context(), body.Username, body.Password)
	if err != nil {
		if s.Audit != nil && !errors.Is(err, authn.ErrLocalDisabled) {
			s.Audit.Record(model.AuditEvent{Action: model.AuditLoginFailed, TargetType: "user", TargetName: body.Username,
				IP: ip, Outcome: "denied", Details: map[string]any{"reason": err.Error(), "provider": "local"}})
		}
		return err
	}
	return s.afterPassword(w, r, u, mustChange, map[string]any{"provider": "local"})
}

// afterPassword continues a local sign-in once the password is right: ask for the second
// factor, require setting one up, or start the session.
func (s *Server) afterPassword(w http.ResponseWriter, r *http.Request, u *model.User, mustChange bool, details map[string]any) error {
	step, tok, err := s.Auth.NextStep(r.Context(), u)
	if err != nil {
		return err
	}
	if step != authn.StepDone {
		return ok(w, map[string]any{"step": step, "mfa_token": tok, "must_change_password": mustChange})
	}
	return s.finishLocalLogin(w, r, u, mustChange, details, nil)
}

// finishLocalLogin starts the session of a fully authenticated local user.
func (s *Server) finishLocalLogin(w http.ResponseWriter, r *http.Request, u *model.User, mustChange bool, details, extra map[string]any) error {
	s.Auth.CompleteLogin(r.Context(), u.ID)
	if _, err := s.Auth.StartSession(r.Context(), w, u, s.clientIP(r), r.UserAgent()); err != nil {
		return err
	}
	if s.Audit != nil {
		s.Audit.Record(model.AuditEvent{ActorID: u.ID, ActorEmail: u.Email, Action: model.AuditLogin, TargetType: "user",
			TargetID: u.ID, TargetName: u.Email, IP: s.clientIP(r), Details: details})
	}
	out := map[string]any{"step": authn.StepDone, "user": u, "must_change_password": mustChange || s.Auth.MustChangePassword(r.Context(), u.ID)}
	for k, v := range extra {
		out[k] = v
	}
	return ok(w, out)
}

// checkLoginOrigin blocks cross-site login (login CSRF) when the browser sends Origin.
func (s *Server) checkLoginOrigin(r *http.Request) error {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil {
		return errForbidden("Invalid Origin header.")
	}
	if pub := s.Auth.PublicURL(); pub != nil && strings.EqualFold(u.Host, pub.Host) {
		return nil
	}
	if strings.EqualFold(u.Host, r.Host) || strings.EqualFold(u.Host, r.Header.Get("X-Forwarded-Host")) {
		return nil
	}
	return errForbidden("Cross-site sign-in blocked. If Avalok is behind a proxy, set AVALOK_PUBLIC_URL to the address users open.")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	s.Auth.Logout(r.Context(), w, rc.P)
	s.audit(r, rc, model.AuditLogout, "user", rc.P.User.ID, rc.P.User.Email, "success", nil)
	return noContent(w)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	mustChange := false
	if rc.P.User.HasPassword {
		mustChange = s.Auth.MustChangePassword(r.Context(), rc.P.User.ID)
	}
	st := s.loadSettings(r.Context())
	return ok(w, map[string]any{
		"user":                 rc.P.User,
		"teams":                s.teamRefs(r.Context(), rc.Sub.Teams),
		"permissions":          permissionsFor(rc.Sub),
		"must_change_password": mustChange,
		"org_name":             st.OrgName,
		"default_tail_lines":   st.DefaultTailLines,
		"version":              version.Get().Version,
	})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if !rc.P.User.HasPassword {
		return errForbidden("Your password is managed by your single sign-on provider.")
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := authn.ValidatePassword(body.New); err != nil {
		return errInvalid("new", "Use at least 12 characters.")
	}
	keep := ""
	if rc.P.Session != nil {
		keep = rc.P.Session.ID
	}
	if err := s.Auth.ChangePassword(r.Context(), rc.P.User.ID, body.Current, body.New, keep); err != nil {
		if errors.Is(err, authn.ErrBadCredentials) {
			return errInvalid("current", "Current password is wrong.")
		}
		if strings.Contains(err.Error(), "must differ") {
			return errInvalid("new", "Choose a password different from the current one.")
		}
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", rc.P.User.ID, rc.P.User.Email, "success", map[string]any{"field": "password"})
	return noContent(w)
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	toks, err := s.Store.ListAPITokens(r.Context(), rc.P.User.ID)
	if err != nil {
		return err
	}
	if toks == nil {
		toks = []model.APIToken{}
	}
	return ok(w, toks)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body struct {
		Name          string `json:"name"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		return errInvalid("name", "Give the token a name so you can recognise it later, e.g. \"CI pipeline\".")
	}
	if len(body.Name) > 100 {
		return errInvalid("name", "Keep the name under 100 characters.")
	}
	if body.ExpiresInDays < 0 || body.ExpiresInDays > 3650 {
		return errInvalid("expires_in_days", "Choose between 1 and 3650 days, or 0 for no expiry.")
	}
	tok, plain, err := s.Auth.CreateAPIToken(r.Context(), rc.P.User.ID, body.Name, body.ExpiresInDays)
	if err != nil {
		return err
	}
	s.audit(r, rc, model.AuditTokenCreate, "api_token", tok.ID, tok.Name, "success", nil)
	return writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "plaintext": plain})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id := r.PathValue("id")
	if err := s.Store.DeleteAPIToken(r.Context(), id, rc.P.User.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditTokenRevoke, "api_token", id, "", "success", nil)
	return noContent(w)
}

// ---- SSO ----

func (s *Server) ssoLogin(w http.ResponseWriter, r *http.Request) error {
	err := s.Auth.BeginSSO(w, r, r.PathValue("provider"), r.URL.Query().Get("return_to"))
	if err != nil {
		s.Log.Warn("sso login could not start", "provider", r.PathValue("provider"), "error", err)
		s.loginRedirect(w, r, err)
	}
	return nil
}

func (s *Server) ssoFinish(w http.ResponseWriter, r *http.Request) error {
	provider := r.PathValue("provider")
	ip := s.clientIP(r)
	res, err := s.Auth.FinishSSO(w, r, provider)
	if err != nil {
		s.Log.Warn("sso login failed", "provider", provider, "ip", ip, "error", err)
		if s.Audit != nil {
			s.Audit.Record(model.AuditEvent{Action: model.AuditLoginFailed, TargetType: "auth_provider", TargetID: provider,
				IP: ip, Outcome: "denied", Details: map[string]any{"reason": err.Error()}})
		}
		s.loginRedirect(w, r, err)
		return nil
	}
	u := res.User
	if res.Linked || res.LinkedOnly {
		s.userChanged(u.ID)
		if s.Audit != nil {
			how := "email match"
			if res.LinkedOnly {
				how = "linked from profile"
			}
			s.Audit.Record(model.AuditEvent{ActorID: u.ID, ActorEmail: u.Email, Action: model.AuditIdentityLink, TargetType: "user",
				TargetID: u.ID, TargetName: u.Email, IP: ip, Details: map[string]any{"provider": provider, "how": how}})
		}
	}
	if res.LinkedOnly {
		http.Redirect(w, r, authn.SafeReturnTo(res.ReturnTo), http.StatusFound)
		return nil
	}
	if _, err := s.Auth.StartSession(r.Context(), w, u, ip, r.UserAgent()); err != nil {
		return err
	}
	if s.Audit != nil {
		s.Audit.Record(model.AuditEvent{ActorID: u.ID, ActorEmail: u.Email, Action: model.AuditLogin, TargetType: "user",
			TargetID: u.ID, TargetName: u.Email, IP: ip, Details: map[string]any{"provider": provider, "created": res.Created}})
	}
	http.Redirect(w, r, authn.SafeReturnTo(res.ReturnTo), http.StatusFound)
	return nil
}

// loginRedirect sends the browser back to the login page with an error code it can explain.
func (s *Server) loginRedirect(w http.ResponseWriter, r *http.Request, err error) {
	code := "sso_failed"
	var se *authn.SSOError
	switch {
	case errors.As(err, &se):
		code = se.Code
	case errors.Is(err, authn.ErrProviderNotFound):
		code = "unknown_provider"
	case errors.Is(err, authn.ErrDisabled):
		code = "disabled"
	}
	http.Redirect(w, r, "/login?error="+url.QueryEscape(code), http.StatusFound)
}

func (s *Server) samlMetadata(w http.ResponseWriter, r *http.Request) error {
	xml, err := s.Auth.SAMLMetadata(r.Context(), r.PathValue("provider"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, err = w.Write(xml)
	return err
}

// ---- agent install scripts ----

func (s *Server) installScript(name string) func(w http.ResponseWriter, r *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		body, err := install.Script(name, s.serverURL(r), version.Get().Version)
		if err != nil {
			return errBadRequest(err.Error()).withHint("Set AVALOK_PUBLIC_URL to the address agents should connect to.")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, err = w.Write(body)
		return err
	}
}

// serverURL is the address agents and install commands should use: the public URL, or the
// address of this request when none is configured.
func (s *Server) serverURL(r *http.Request) string {
	if pub := s.Auth.PublicURL(); pub != nil {
		return pub.String()
	}
	scheme := "http"
	if r.TLS != nil || (s.isTrusted(remoteIP(r)) && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	host := r.Host
	if s.isTrusted(remoteIP(r)) && r.Header.Get("X-Forwarded-Host") != "" {
		host = r.Header.Get("X-Forwarded-Host")
	}
	return scheme + "://" + host
}
