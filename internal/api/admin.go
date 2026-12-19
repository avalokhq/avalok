package api

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/importv1"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
	"github.com/avalokhq/avalok/internal/version"
)

// ---- users ----

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	page, err := s.Store.ListUsers(r.Context(), store.UserFilter{Q: r.URL.Query().Get("q"), Admin: queryBool(r, "admin"),
		Disabled: queryBool(r, "disabled")}, pageReq(r))
	if err != nil {
		return err
	}
	return ok(w, page)
}

func (s *Server) userByID(ctx context.Context, id string) (*model.User, error) {
	u, err := s.Store.GetUser(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("User")
	}
	return u, err
}

// keepAnAdmin refuses changes that would leave no enabled administrator.
func (s *Server) keepAnAdmin(ctx context.Context, u *model.User) error {
	if !u.IsAdmin || u.Disabled {
		return nil
	}
	n, err := s.Store.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if n <= 1 {
		return newErr(http.StatusConflict, "conflict", "This is the last administrator.").
			withHint("Make another user an administrator first.")
	}
	return nil
}

func (s *Server) userChanged(id string) {
	s.subjects.clear()
	s.streams.recheckAll()
	if s.Broker != nil {
		_ = s.Broker.Publish(broker.EventUserChanged, []byte(`{"id":"`+id+`"}`))
	}
}

func (s *Server) patchUser(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.userByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	var body struct {
		Disabled *bool `json:"disabled"`
		IsAdmin  *bool `json:"is_admin"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	isAdmin, disabled := u.IsAdmin, u.Disabled
	if body.IsAdmin != nil {
		isAdmin = *body.IsAdmin
	}
	if body.Disabled != nil {
		disabled = *body.Disabled
	}
	if u.ID == rc.P.User.ID && (disabled || !isAdmin) {
		return errForbidden("You cannot disable yourself or remove your own administrator role.").
			withHint("Ask another administrator to do it.")
	}
	if (!isAdmin || disabled) && u.IsAdmin {
		if err := s.keepAnAdmin(r.Context(), u); err != nil {
			return err
		}
	}
	out, err := s.Store.UpdateUser(r.Context(), u.ID, isAdmin, disabled)
	if err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", u.ID, u.Email, "success", map[string]any{"is_admin": isAdmin, "disabled": disabled})
	s.userChanged(u.ID)
	return ok(w, out)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.userByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.ID == rc.P.User.ID {
		return errForbidden("You cannot delete your own account.")
	}
	if err := s.keepAnAdmin(r.Context(), u); err != nil {
		return err
	}
	if err := s.Store.DeleteUser(r.Context(), u.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditDelete, "user", u.ID, u.Email, "success", nil)
	s.userChanged(u.ID)
	return noContent(w)
}

func (s *Server) userAccess(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	u, err := s.userByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	sub, err := s.Store.SubjectFor(r.Context(), u)
	if err != nil {
		return err
	}
	type policyView struct {
		TeamID      string         `json:"team_id"`
		TeamName    string         `json:"team_name"`
		Role        model.Role     `json:"role"`
		Selector    model.Selector `json:"selector"`
		ProductID   string         `json:"product_id,omitempty"`
		ProductName string         `json:"product_name,omitempty"`
	}
	policies := []policyView{}
	seen := map[string]bool{} // a product policy is one grant per rule: show it once
	names := map[string]string{}
	for _, g := range sub.Grants {
		if g.ProductID == "" {
			policies = append(policies, policyView{TeamID: g.TeamID, TeamName: g.TeamName, Role: g.Role, Selector: g.Selector})
			continue
		}
		k := g.TeamID + "|" + string(g.Role) + "|" + g.ProductID
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := names[g.ProductID]; !ok {
			if p, err := s.Store.GetProduct(r.Context(), g.ProductID); err == nil {
				names[g.ProductID] = productTitleOf(p)
			}
		}
		policies = append(policies, policyView{TeamID: g.TeamID, TeamName: g.TeamName, Role: g.Role, Selector: model.Selector{},
			ProductID: g.ProductID, ProductName: names[g.ProductID]})
	}
	count, sample, err := s.Store.CountVisible(r.Context(), store.VisibleTo(sub, model.RoleViewer), 10)
	if err != nil {
		return err
	}
	if sample == nil {
		sample = []model.Source{}
	}
	return ok(w, map[string]any{"admin": sub.Admin, "teams": sub.TeamsSummary(), "policies": policies,
		"source_count": count, "sample": sample})
}

func (s *Server) userSessions(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	list, err := s.Store.ListSessions(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if list == nil {
		list = []store.SessionWithUser{}
	}
	return ok(w, list)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id := r.PathValue("id")
	if err := s.Store.DeleteSession(r.Context(), id, ""); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditSessionRevoke, "session", id, "", "success", nil)
	return noContent(w)
}

// ---- teams ----

func (s *Server) listTeams(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	teams, err := s.Store.ListTeams(r.Context())
	if err != nil {
		return err
	}
	if teams == nil {
		teams = []model.Team{}
	}
	return ok(w, teams)
}

func (s *Server) getTeam(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	t, err := s.Store.GetTeam(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Team")
		}
		return err
	}
	w.Header().Set("ETag", etag(t.UpdatedAt))
	return ok(w, t)
}

var teamNameRe = regexp.MustCompile(`^[\pL\pN][\pL\pN ._-]{0,62}$`)

func validateTeam(t *model.Team) error {
	t.Name = strings.TrimSpace(t.Name)
	if !teamNameRe.MatchString(t.Name) {
		return errInvalid("name", "Use 1-63 letters, digits, spaces, '.', '_' or '-' for the team name.")
	}
	clean := t.IdPGroups[:0]
	for _, g := range t.IdPGroups {
		if g = strings.TrimSpace(g); g != "" {
			clean = append(clean, g)
		}
	}
	t.IdPGroups = clean
	if len(t.Policies) > 100 {
		return errInvalid("policies", "Use at most 100 policies per team.")
	}
	for i, p := range t.Policies {
		field := fmt.Sprintf("policies.%d", i)
		if p.Role == model.RoleAdmin || !authz.ValidRole(p.Role) {
			return errInvalid(field+".role", "Role must be viewer, operator or editor. Administrators are set on the user instead.")
		}
		if p.ProductID != "" {
			t.Policies[i].Selector = model.Selector{}
			continue
		}
		if err := authz.ValidateSelector(p.Selector); err != nil {
			return errInvalid(field+".selector", err.Error())
		}
	}
	return nil
}

// checkPolicyProducts verifies the products referenced by product policies exist.
func (s *Server) checkPolicyProducts(ctx context.Context, t *model.Team) error {
	for i, p := range t.Policies {
		if p.ProductID == "" {
			continue
		}
		if _, err := s.Store.GetProduct(ctx, p.ProductID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errInvalid(fmt.Sprintf("policies.%d.product_id", i), "That product no longer exists.")
			}
			return err
		}
	}
	return nil
}

func (s *Server) saveTeam(w http.ResponseWriter, r *http.Request, rc *reqCtx, id string) error {
	var t model.Team
	if err := decode(r, &t); err != nil {
		return err
	}
	if t.IdPGroups == nil {
		t.IdPGroups = []string{}
	}
	t.ID = id
	if err := validateTeam(&t); err != nil {
		return err
	}
	if err := s.checkPolicyProducts(r.Context(), &t); err != nil {
		return err
	}
	if id != "" {
		cur, err := s.Store.GetTeam(r.Context(), id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errNotFound("Team")
			}
			return err
		}
		if err := checkIfMatch(r, cur.UpdatedAt); err != nil {
			return err
		}
	}
	if err := s.Store.SaveTeam(r.Context(), &t); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A team named \""+t.Name+"\" already exists.")
		}
		return err
	}
	action, status := model.AuditUpdate, http.StatusOK
	if id == "" {
		action, status = model.AuditCreate, http.StatusCreated
	}
	s.audit(r, rc, action, "team", t.ID, t.Name, "success", map[string]any{"policies": len(t.Policies), "idp_groups": t.IdPGroups})
	s.policyChanged()
	w.Header().Set("ETag", etag(t.UpdatedAt))
	return writeJSON(w, status, t)
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.saveTeam(w, r, rc, "")
}

func (s *Server) putTeam(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.saveTeam(w, r, rc, r.PathValue("id"))
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	t, err := s.Store.GetTeam(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Team")
		}
		return err
	}
	if err := s.Store.DeleteTeam(r.Context(), t.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditDelete, "team", t.ID, t.Name, "success", nil)
	s.policyChanged()
	return noContent(w)
}

func (s *Server) accessPreview(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	var body struct {
		Selector  model.Selector `json:"selector"`
		ProductID string         `json:"product_id"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	vis := store.Visibility{Selectors: []model.Selector{body.Selector}}
	if body.ProductID != "" {
		sels, err := s.Store.ProductSelectors(r.Context(), []string{body.ProductID})
		if err != nil {
			return err
		}
		vis = store.Visibility{Selectors: sels[body.ProductID]}
	} else if err := authz.ValidateSelector(body.Selector); err != nil {
		return errInvalid("selector", err.Error())
	}
	count, sample, err := s.Store.CountVisible(r.Context(), vis, 20)
	if err != nil {
		return err
	}
	if sample == nil {
		sample = []model.Source{}
	}
	return ok(w, map[string]any{"count": count, "sample": sample})
}

// ---- auth providers ----

var providerIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

type providerBody struct {
	ID          *string           `json:"id"`
	Kind        *string           `json:"kind"`
	DisplayName *string           `json:"display_name"`
	Enabled     *bool             `json:"enabled"`
	Config      *map[string]any   `json:"config"`
	Secret      map[string]string `json:"secret"`
}

func (b *providerBody) apply(p *model.AuthProvider) {
	if b.DisplayName != nil {
		p.DisplayName = strings.TrimSpace(*b.DisplayName)
	}
	if b.Enabled != nil {
		p.Enabled = *b.Enabled
	}
	if b.Config != nil {
		p.Config = *b.Config
	}
	p.Secret = secrets.MergeSecret(p.Secret, b.Secret)
}

func validateProvider(p *model.AuthProvider) error {
	if p.DisplayName == "" {
		return errInvalid("display_name", "Enter the button label users see, e.g. \"Okta\" or \"Microsoft Entra ID\".")
	}
	str := func(k string) string {
		v, _ := p.Config[k].(string)
		return strings.TrimSpace(v)
	}
	switch p.Kind {
	case model.IdPOIDC:
		if str("issuer") == "" {
			return errInvalid("config.issuer", "Enter the issuer URL, e.g. https://login.microsoftonline.com/<tenant>/v2.0.")
		}
		if !strings.HasPrefix(str("issuer"), "https://") && !strings.HasPrefix(str("issuer"), "http://") {
			return errInvalid("config.issuer", "The issuer must be a URL starting with https://.")
		}
		if str("client_id") == "" {
			return errInvalid("config.client_id", "Enter the client (application) ID from your identity provider.")
		}
		if p.Secret["client_secret"] == "" {
			return errInvalid("secret.client_secret", "Enter the client secret from your identity provider.")
		}
	case model.IdPSAML:
		if str("metadata_url") == "" && str("metadata_xml") == "" {
			return errInvalid("config.metadata_url", "Enter the IdP metadata URL, or paste the metadata XML.")
		}
	default:
		return errInvalid("kind", "Kind must be oidc or saml.")
	}
	return nil
}

func secretKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	list, err := s.Store.ListAuthProviders(r.Context(), false)
	if err != nil {
		return err
	}
	if list == nil {
		list = []model.AuthProvider{}
	}
	return ok(w, map[string]any{"items": list, "public_url": s.publicURLString(),
		"callback_template": s.publicURLString() + "/auth/sso/{id}/callback",
		"acs_template":      s.publicURLString() + "/auth/sso/{id}/acs",
		"metadata_template": s.publicURLString() + "/auth/sso/{id}/metadata"})
}

func (s *Server) publicURLString() string {
	if u := s.Auth.PublicURL(); u != nil {
		return u.String()
	}
	return ""
}

func (s *Server) providerByID(ctx context.Context, id string, withSecret bool) (*model.AuthProvider, error) {
	p, err := s.Store.GetAuthProvider(ctx, id, withSecret)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("Sign-in provider")
	}
	return p, err
}

func (s *Server) getProvider(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	p, err := s.providerByID(r.Context(), r.PathValue("id"), false)
	if err != nil {
		return err
	}
	return ok(w, p)
}

func (s *Server) createProvider(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body providerBody
	if err := decode(r, &body); err != nil {
		return err
	}
	p := &model.AuthProvider{Enabled: true, Config: map[string]any{}}
	if body.ID != nil {
		p.ID = strings.TrimSpace(*body.ID)
	}
	if body.Kind != nil {
		p.Kind = model.IdentityProviderKind(strings.TrimSpace(*body.Kind))
	}
	if !providerIDRe.MatchString(p.ID) || p.ID == "local" {
		return errInvalid("id", "Use 1-40 lowercase letters, digits or '-' (e.g. okta). It appears in the callback URL.")
	}
	body.apply(p)
	if err := validateProvider(p); err != nil {
		return err
	}
	if _, err := s.Store.GetAuthProvider(r.Context(), p.ID, false); err == nil {
		return errInvalid("id", "A provider with ID \""+p.ID+"\" already exists.")
	}
	if err := s.Store.UpsertAuthProvider(r.Context(), p); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditCreate, "auth_provider", p.ID, p.DisplayName, "success", map[string]any{"kind": p.Kind})
	p.Secret, p.SecretKeys = nil, secretKeys(p.Secret)
	return writeJSON(w, http.StatusCreated, p)
}

func (s *Server) patchProvider(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	p, err := s.providerByID(r.Context(), r.PathValue("id"), true)
	if err != nil {
		return err
	}
	if p.Managed {
		return errForbidden("This provider is managed by the server configuration (Helm values or environment).").
			withHint("Change it in your values file and redeploy.")
	}
	var body providerBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Kind != nil && model.IdentityProviderKind(*body.Kind) != p.Kind {
		return errInvalid("kind", "The kind of a provider cannot change; create a new provider instead.")
	}
	body.apply(p)
	if err := validateProvider(p); err != nil {
		return err
	}
	if err := s.Store.UpsertAuthProvider(r.Context(), p); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "auth_provider", p.ID, p.DisplayName, "success", nil)
	out, err := s.providerByID(r.Context(), p.ID, false)
	if err != nil {
		return err
	}
	return ok(w, out)
}

func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	p, err := s.providerByID(r.Context(), r.PathValue("id"), false)
	if err != nil {
		return err
	}
	if p.Managed {
		return errForbidden("This provider is managed by the server configuration; remove it there.")
	}
	if err := s.Store.DeleteAuthProvider(r.Context(), p.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditDelete, "auth_provider", p.ID, p.DisplayName, "success", nil)
	return noContent(w)
}

func (s *Server) testProvider(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	p, err := s.providerByID(r.Context(), r.PathValue("id"), true)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	return ok(w, map[string]any{"steps": s.Auth.Test(ctx, p)})
}

// ---- audit ----

func auditFilter(r *http.Request) (store.AuditFilter, error) {
	q := r.URL.Query()
	f := store.AuditFilter{Action: q.Get("action"), TargetID: q.Get("target_id"), Outcome: q.Get("outcome"), Q: q.Get("q")}
	if a := q.Get("actor"); a != "" {
		if strings.HasPrefix(a, "usr_") {
			f.ActorID = a
		} else {
			f.Q = a
		}
	}
	parse := func(key string) (*time.Time, error) {
		v := q.Get(key)
		if v == "" {
			return nil, nil
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			if d, err2 := time.Parse("2006-01-02", v); err2 == nil {
				return &d, nil
			}
			return nil, errInvalid(key, "Use a date like 2026-01-31 or an RFC 3339 time like 2026-01-31T12:00:00Z.")
		}
		return &t, nil
	}
	var err error
	if f.Since, err = parse("from"); err != nil {
		return f, err
	}
	if f.Until, err = parse("to"); err != nil {
		return f, err
	}
	return f, nil
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	f, err := auditFilter(r)
	if err != nil {
		return err
	}
	page, err := s.Store.ListAudit(r.Context(), f, pageReq(r))
	if err != nil {
		return err
	}
	return ok(w, page)
}

const auditExportMax = 1_000_000

func (s *Server) exportAudit(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	f, err := auditFilter(r)
	if err != nil {
		return err
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "jsonl" {
		return errInvalid("format", "Format must be csv or jsonl.")
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	w.Header().Set("Content-Disposition", `attachment; filename="avalok-audit-`+stamp+`.`+format+`"`)
	w.Header().Set("Cache-Control", "no-store")
	s.audit(r, rc, "audit.export", "audit", "", "", "success", map[string]any{"format": format})
	if format == "jsonl" {
		w.Header().Set("Content-Type", "application/x-ndjson")
		enc := json.NewEncoder(w)
		return s.Store.ExportAudit(r.Context(), f, auditExportMax, func(ev model.AuditEvent) error { return enc.Encode(ev) })
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "at", "actor_id", "actor_email", "action", "target_type", "target_id", "target_name", "ip", "outcome", "details"})
	err = s.Store.ExportAudit(r.Context(), f, auditExportMax, func(ev model.AuditEvent) error {
		details := ""
		if len(ev.Details) > 0 {
			b, _ := json.Marshal(ev.Details)
			details = string(b)
		}
		return cw.Write([]string{strconv.FormatInt(ev.ID, 10), ev.At.UTC().Format(time.RFC3339), ev.ActorID, csvSafe(ev.ActorEmail),
			ev.Action, ev.TargetType, ev.TargetID, csvSafe(ev.TargetName), ev.IP, ev.Outcome, csvSafe(details)})
	})
	cw.Flush()
	return err
}

// csvSafe defuses spreadsheet formula injection.
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// ---- settings ----

const settingsKey = "settings"

// orgSettings are the UI-editable settings stored in the database.
type orgSettings struct {
	OrgName          string `json:"org_name"`
	LoginBanner      string `json:"login_banner"`
	DefaultTailLines int    `json:"default_tail_lines"`
}

func (s *Server) loadSettings(ctx context.Context) orgSettings {
	st := orgSettings{DefaultTailLines: 500}
	if _, err := s.Store.GetSetting(ctx, settingsKey, &st); err != nil {
		s.Log.Debug("reading settings failed; using defaults", "error", err)
	}
	if st.DefaultTailLines <= 0 {
		st.DefaultTailLines = 500
	}
	return st
}

func (s *Server) settingsView(ctx context.Context) map[string]any {
	st := s.loadSettings(ctx)
	return map[string]any{
		"org_name":             st.OrgName,
		"login_banner":         st.LoginBanner,
		"default_tail_lines":   st.DefaultTailLines,
		"session_ttl_hours":    int(s.cfg.Auth.SessionTTL.Hours()),
		"idle_timeout_minutes": int(s.cfg.Auth.IdleTimeout.Minutes()),
		"local_login_enabled":  s.Auth.LocalEnabled(),
		"public_url":           s.publicURLString(),
		// Read-only here: these come from server configuration (env/Helm).
		"managed_fields": []string{"session_ttl_hours", "idle_timeout_minutes", "local_login_enabled", "public_url"},
	}
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	return ok(w, s.settingsView(r.Context()))
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body struct {
		OrgName          *string `json:"org_name"`
		LoginBanner      *string `json:"login_banner"`
		DefaultTailLines *int    `json:"default_tail_lines"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	st := s.loadSettings(r.Context())
	if body.OrgName != nil {
		st.OrgName = strings.TrimSpace(*body.OrgName)
		if len(st.OrgName) > 100 {
			return errInvalid("org_name", "Keep the organization name under 100 characters.")
		}
	}
	if body.LoginBanner != nil {
		st.LoginBanner = strings.TrimSpace(*body.LoginBanner)
		if len(st.LoginBanner) > 2000 {
			return errInvalid("login_banner", "Keep the login banner under 2000 characters.")
		}
	}
	if body.DefaultTailLines != nil {
		if *body.DefaultTailLines < 10 || *body.DefaultTailLines > 5000 {
			return errInvalid("default_tail_lines", "Choose between 10 and 5000 lines.")
		}
		st.DefaultTailLines = *body.DefaultTailLines
	}
	if err := s.Store.PutSetting(r.Context(), settingsKey, st); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "settings", "", "", "success", nil)
	return ok(w, s.settingsView(r.Context()))
}

// ---- diagnostics ----

type diagCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Warning bool   `json:"warning,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

type diagHub struct {
	ID            string    `json:"id"`
	Addr          string    `json:"addr"`
	Upstreams     any       `json:"upstreams"`
	Subscribers   any       `json:"subscribers"`
	Agents        any       `json:"agents"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
}

func (s *Server) buildDiagnostics(ctx context.Context) map[string]any {
	checks := []diagCheck{}
	add := func(c diagCheck) { checks = append(checks, c) }

	start := time.Now()
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := s.Store.Ping(pctx)
	cancel()
	if err != nil {
		add(diagCheck{Name: "Database", Message: err.Error(),
			Hint: "Check that PostgreSQL is running and AVALOK_DATABASE_* settings are right. Run `avalok doctor` for details."})
	} else {
		ver, _ := s.Store.ServerVersion(ctx)
		add(diagCheck{Name: "Database", OK: true, Message: fmt.Sprintf("%s, %d ms", firstNonEmpty(ver, "PostgreSQL"), time.Since(start).Milliseconds())})
	}
	if cur, latest, err := s.Store.MigrationStatus(ctx); err != nil {
		add(diagCheck{Name: "Migrations", Message: err.Error()})
	} else if cur < latest {
		add(diagCheck{Name: "Migrations", Message: fmt.Sprintf("version %d of %d", cur, latest), Hint: "Run `avalok migrate` (the Helm chart does this automatically)."})
	} else {
		add(diagCheck{Name: "Migrations", OK: true, Message: fmt.Sprintf("version %d", cur)})
	}
	if s.Broker != nil {
		bctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.Broker.Ping(bctx)
		cancel()
		mode := firstNonEmpty(s.cfg.Broker.Mode, "memory")
		if err != nil {
			add(diagCheck{Name: "Broker", Message: mode + ": " + err.Error(), Hint: "Check that NATS is running and AVALOK_BROKER_NATS_URL is right."})
		} else {
			add(diagCheck{Name: "Broker", OK: true, Message: mode})
		}
	}
	if s.Box != nil {
		add(diagCheck{Name: "Encryption key", OK: true, Message: "set (key " + s.Box.KeyID() + ")"})
	}
	if s.Auth.PublicURL() == nil {
		add(diagCheck{Name: "Public URL", Warning: true, Message: "not set",
			Hint: "Set AVALOK_PUBLIC_URL to the address users open, so SSO redirects and agent install commands work."})
	} else {
		add(diagCheck{Name: "Public URL", OK: true, Message: s.publicURLString()})
	}
	if provs, err := s.Store.ListAuthProviders(ctx, false); err == nil {
		enabled := 0
		for _, p := range provs {
			if p.Enabled {
				enabled++
			}
		}
		c := diagCheck{Name: "Single sign-on", OK: true, Message: plural(enabled, "provider") + " enabled"}
		if enabled == 0 {
			c.Warning, c.Hint = true, "Add an OIDC or SAML provider under Admin > SSO settings so users can log in with your company account."
		}
		add(c)
	}
	if s.Auth.LocalEnabled() {
		add(diagCheck{Name: "Local admin login", OK: true, Warning: true, Message: "enabled",
			Hint: "Turn it off (AVALOK_AUTH_LOCAL=false) once SSO works. `avalok admin reset-password` still works in emergencies."})
	}
	if s.Worker != nil {
		if s.Worker.IsLeader() {
			msg := "leader"
			for job, t := range s.Worker.LastRun() {
				msg += fmt.Sprintf(", %s %s ago", job, time.Since(t).Round(time.Second))
			}
			add(diagCheck{Name: "Background worker", OK: true, Message: msg})
		} else {
			add(diagCheck{Name: "Background worker", OK: true, Message: "standby (another replica is the leader)"})
		}
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		add(diagCheck{Name: "Kubernetes", OK: true, Message: "running in a cluster; in-cluster discovery available"})
	}
	if s.Audit != nil && s.Audit.Dropped.Load() > 0 {
		add(diagCheck{Name: "Audit log", Warning: true, Message: fmt.Sprintf("%d events could not be queued and were written to the server log only", s.Audit.Dropped.Load()),
			Hint: "This happens when the database is slow or down for a long time."})
	}

	hubs := []diagHub{}
	if members, err := s.Store.LiveHubs(ctx, 2*time.Minute); err == nil {
		for _, m := range members {
			hubs = append(hubs, diagHub{ID: m.ID, Addr: m.Addr, Upstreams: m.Stats["upstreams"], Subscribers: m.Stats["subscribers"],
				Agents: m.Stats["agents"], LastHeartbeat: m.HeartbeatAt})
		}
	}
	stats := map[string]int{}
	if st, err := s.Store.Stats(ctx); err == nil {
		stats = map[string]int{"users": st.Users, "teams": st.Teams, "connections": st.Connections, "services": st.Services,
			"sources": st.Sources, "agents": st.Agents, "agents_connected": st.AgentsConnected}
	}
	stats["websocket_clients"] = s.streams.count()
	return map[string]any{
		"version":        version.Get().Version,
		"commit":         version.Get().Commit,
		"role":           s.cfg.Role,
		"uptime_seconds": int(time.Since(s.Started).Seconds()),
		"checks":         checks,
		"hubs":           hubs,
		"stats":          stats,
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	return ok(w, s.buildDiagnostics(r.Context()))
}

// redactedConfig returns the configuration with every secret replaced.
func (s *Server) redactedConfig() any {
	c := *s.cfg
	const red = "<redacted>"
	if c.Database.Password != "" {
		c.Database.Password = red
	}
	if c.Database.URL != "" {
		c.Database.URL = c.RedactedDatabaseURL()
	}
	if c.Secrets.KEK != "" {
		c.Secrets.KEK = red
	}
	if len(c.Secrets.PreviousKEKs) > 0 {
		c.Secrets.PreviousKEKs = []string{red}
	}
	if c.Auth.BootstrapPassword != "" {
		c.Auth.BootstrapPassword = red
	}
	c.Auth.OIDC = append(c.Auth.OIDC[:0:0], c.Auth.OIDC...)
	for i := range c.Auth.OIDC {
		if c.Auth.OIDC[i].ClientSecret != "" {
			c.Auth.OIDC[i].ClientSecret = red
		}
	}
	c.Auth.SAML = append(c.Auth.SAML[:0:0], c.Auth.SAML...)
	for i := range c.Auth.SAML {
		if c.Auth.SAML[i].SPPrivateKey != "" {
			c.Auth.SAML[i].SPPrivateKey = red
		}
	}
	return c
}

func (s *Server) supportBundle(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	s.audit(r, rc, model.AuditSupportBundle, "system", "", "", "success", nil)
	stamp := time.Now().UTC().Format("20060102-150405")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="avalok-support-`+stamp+`.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	zw := zip.NewWriter(w)
	put := func(name string, fn func(io.Writer) error) {
		f, err := zw.Create(name)
		if err == nil {
			err = fn(f)
		}
		if err != nil {
			s.Log.Warn("support bundle entry failed", "file", name, "error", err)
		}
	}
	jsonTo := func(v any) func(io.Writer) error {
		return func(wr io.Writer) error {
			enc := json.NewEncoder(wr)
			enc.SetIndent("", "  ")
			return enc.Encode(v)
		}
	}
	put("README.txt", func(wr io.Writer) error {
		_, err := io.WriteString(wr, "Avalok support bundle\n\nSecrets (passwords, keys, tokens) are redacted. Review the files before sharing.\n")
		return err
	})
	put("version.json", jsonTo(version.Get()))
	put("diagnostics.json", jsonTo(s.buildDiagnostics(r.Context())))
	put("config.redacted.yaml", func(wr io.Writer) error { return yaml.NewEncoder(wr).Encode(s.redactedConfig()) })
	if members, err := s.Store.LiveHubs(r.Context(), 10*time.Minute); err == nil {
		put("hubs.json", jsonTo(members))
	}
	if s.Logs != nil {
		put("server.log", func(wr io.Writer) error {
			for _, l := range s.Logs.Recent() {
				if _, err := io.WriteString(wr, redactLine(l)+"\n"); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return zw.Close()
}

var tokenRe = regexp.MustCompile(`\b(av[skue]_)[A-Za-z0-9_-]{8,}`)

func redactLine(l string) string { return tokenRe.ReplaceAllString(l, "${1}<redacted>") }

// ---- import / export ----

func (s *Server) importV1(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return errBadRequest("Upload the v1 config as multipart form field \"file\" (max 8 MB).")
	}
	var files []importv1.File
	for _, fh := range r.MultipartForm.File["file"] {
		f, err := fh.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, 8<<20))
		f.Close()
		if err != nil {
			return err
		}
		files = append(files, importv1.File{Name: fh.Filename, Data: data})
	}
	if len(files) == 0 {
		return errInvalid("file", "Choose your v1 avalok.yaml (and/or server export) to import.")
	}
	apply := r.URL.Query().Get("apply") == "true"
	res, err := importv1.Run(r.Context(), s.Store, files, apply)
	if err != nil {
		var pe *importv1.ParseError
		if errors.As(err, &pe) {
			return errInvalid("file", pe.Error())
		}
		return err
	}
	if apply {
		s.audit(r, rc, model.AuditCreate, "import", "", "v1", "success",
			map[string]any{"connections": res.Connections, "services": res.Services, "sources": res.Sources})
		s.policyChanged()
	}
	return ok(w, res)
}

func (s *Server) export(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	doc := map[string]any{"version": "avalok/v2", "exported_at": time.Now().UTC().Format(time.RFC3339)}
	conns, err := s.Store.AllConnections(ctx)
	if err != nil {
		return err
	}
	type exportConn struct {
		Name        string               `json:"name"`
		Kind        model.ConnectionKind `json:"kind"`
		Description string               `json:"description,omitempty"`
		Config      map[string]any       `json:"config"`
		Labels      model.Labels         `json:"labels,omitempty"`
		SecretKeys  []string             `json:"secret_keys_not_exported,omitempty"`
	}
	ec := []exportConn{}
	connNames := map[string]string{}
	for _, c := range conns {
		connNames[c.ID] = c.Name
		ec = append(ec, exportConn{c.Name, c.Kind, c.Description, c.Config, c.Labels, c.SecretKeys})
	}
	doc["connections"] = ec

	svcNames := map[string]string{}
	svcs := []map[string]any{}
	cursor := ""
	for {
		page, err := s.Store.ListServices(ctx, store.ServiceFilter{Vis: store.Visibility{All: true}}, store.PageReq{Limit: 500, Cursor: cursor})
		if err != nil {
			return err
		}
		for _, sv := range page.Items {
			svcNames[sv.ID] = sv.Name
			if sv.Origin == model.OriginDiscovered {
				continue
			}
			m := map[string]any{"name": sv.Name, "labels": sv.Labels}
			if sv.DisplayName != "" {
				m["display_name"] = sv.DisplayName
			}
			if sv.Description != "" {
				m["description"] = sv.Description
			}
			svcs = append(svcs, m)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	doc["services"] = svcs

	agentNames := map[string]string{}
	srcs := []map[string]any{}
	err = s.Store.AllSources(ctx, func(src *model.Source) error {
		if src.Origin == model.OriginDiscovered {
			return nil
		}
		m := map[string]any{"name": src.Name, "kind": src.Kind, "config": src.Config, "labels": src.Labels}
		if src.ConnectionID != "" {
			m["connection"] = connNames[src.ConnectionID]
		}
		if src.AgentID != "" {
			name, ok := agentNames[src.AgentID]
			if !ok {
				if a, err := s.Store.GetAgent(ctx, src.AgentID); err == nil {
					name = a.Name
				}
				agentNames[src.AgentID] = name
			}
			m["agent"] = name
		}
		if src.ServiceID != "" {
			m["service"] = svcNames[src.ServiceID]
		}
		srcs = append(srcs, m)
		return nil
	})
	if err != nil {
		return err
	}
	doc["sources"] = srcs
	teams, err := s.Store.ListTeams(ctx)
	if err != nil {
		return err
	}
	doc["teams"] = teams

	// round-trip through JSON so YAML keys match the API's snake_case names
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return err
	}
	s.audit(r, rc, "config.export", "system", "", "", "success", nil)
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", `attachment; filename="avalok-export.yaml"`)
	w.Header().Set("Cache-Control", "no-store")
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	return enc.Encode(generic)
}
