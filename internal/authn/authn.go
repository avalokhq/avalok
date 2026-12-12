// Package authn signs users in (local admin, OIDC, SAML 2.0), manages session cookies and API
// tokens, and keeps config-managed identity providers in sync with the database.
package authn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
)

// Token prefixes make leaked secrets easy to recognize (and to scan for).
const (
	APITokenPrefix = "avk_"
	sessionPrefix  = "avs_"
)

// LocalAdminUsername is the built-in break-glass account.
const LocalAdminUsername = "admin"

const (
	maxLoginFailures = 5
	lockoutDuration  = 15 * time.Minute
	ssoStateTTL      = 10 * time.Minute
	ssoCookie        = "avalok_sso"
)

var (
	ErrUnauthenticated  = errors.New("not signed in")
	ErrBadCredentials   = errors.New("wrong username or password")
	ErrLocked           = errors.New("too many failed attempts; try again later")
	ErrDisabled         = errors.New("this account is disabled")
	ErrLocalDisabled    = errors.New("local login is turned off")
	ErrProviderNotFound = errors.New("unknown sign-in provider")
)

// SSOError is a failed SSO login; Code is shown to the login page (/login?error=<code>).
type SSOError struct {
	Code    string // sso_failed | no_access | disabled | state_mismatch
	Message string
	Err     error
}

func (e *SSOError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *SSOError) Unwrap() error { return e.Err }

func ssoFail(code, msg string, err error) *SSOError {
	return &SSOError{Code: code, Message: msg, Err: err}
}

// Principal is an authenticated caller.
type Principal struct {
	User    *model.User
	Session *model.Session  // set for cookie auth
	Token   *model.APIToken // set for bearer auth
}

// ProviderOption is a sign-in button on the login page.
type ProviderOption struct {
	ID          string                     `json:"id"`
	Kind        model.IdentityProviderKind `json:"kind"`
	DisplayName string                     `json:"display_name"`
}

// Service implements authentication.
type Service struct {
	cfg       config.AuthConfig
	publicURL *url.URL
	secure    bool
	st        *store.Store
	box       *secrets.Box
	log       *slog.Logger
	http      *http.Client

	mu        sync.Mutex
	providers map[string]*cachedProvider
}

type cachedProvider struct {
	updatedAt time.Time
	builtAt   time.Time
	oidc      *oidcProvider
	saml      *samlProvider
	err       error
}

// New builds the service. publicURL may be empty (local login only; cookies not Secure).
func New(cfg *config.Config, st *store.Store, box *secrets.Box, log *slog.Logger) *Service {
	s := &Service{cfg: cfg.Auth, st: st, box: box, log: log,
		http:      &http.Client{Timeout: 15 * time.Second},
		providers: map[string]*cachedProvider{}}
	if u, err := url.Parse(strings.TrimRight(cfg.Server.PublicURL, "/")); err == nil && u.Host != "" {
		s.publicURL = u
		s.secure = u.Scheme == "https"
	}
	return s
}

// LocalEnabled reports whether the built-in admin login is on.
func (s *Service) LocalEnabled() bool { return s.cfg.Local }

// Secure reports whether cookies are marked Secure (public URL is https).
func (s *Service) Secure() bool { return s.secure }

// PublicURL returns the configured public base URL or nil.
func (s *Service) PublicURL() *url.URL { return s.publicURL }

// CookieName is the session cookie name (__Host- prefixed when served over https).
func (s *Service) CookieName() string {
	if s.secure {
		return "__Host-avalok_session"
	}
	return "avalok_session"
}

// ---- startup ----

// SyncManaged upserts providers declared in config/env (managed, read-only in the UI) and
// removes managed providers that were deleted from config.
func (s *Service) SyncManaged(ctx context.Context) error {
	keep := []string{}
	for _, p := range s.cfg.AllOIDC() {
		scopes := p.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		ap := &model.AuthProvider{ID: p.ID, Kind: model.IdPOIDC, DisplayName: orDefault(p.DisplayName, "Single sign-on"),
			Enabled: true, Managed: true,
			Config: map[string]any{"issuer": p.Issuer, "client_id": p.ClientID, "scopes": scopes,
				"groups_claim": p.GroupsClaim, "roles_claim": p.RolesClaim, "email_claim": p.EmailClaim},
			Secret: map[string]string{"client_secret": p.ClientSecret}}
		if err := s.st.UpsertAuthProvider(ctx, ap); err != nil {
			return fmt.Errorf("OIDC provider %q: %w", p.ID, err)
		}
		keep = append(keep, p.ID)
	}
	for _, p := range s.cfg.AllSAML() {
		ap := &model.AuthProvider{ID: p.ID, Kind: model.IdPSAML, DisplayName: orDefault(p.DisplayName, "Single sign-on (SAML)"),
			Enabled: true, Managed: true,
			Config: map[string]any{"metadata_url": p.MetadataURL, "metadata_xml": p.MetadataXML, "entity_id": p.EntityID,
				"groups_attribute": p.GroupsAttr, "roles_attribute": p.RolesAttr, "email_attribute": p.EmailAttr, "name_attribute": p.NameAttr,
				"sign_requests": p.SignRequests},
			Secret: map[string]string{"sp_certificate": p.SPCertificate, "sp_private_key": p.SPPrivateKey}}
		if err := s.st.UpsertAuthProvider(ctx, ap); err != nil {
			return fmt.Errorf("SAML provider %q: %w", p.ID, err)
		}
		keep = append(keep, p.ID)
	}
	return s.st.DeleteManagedProvidersExcept(ctx, keep)
}

// Bootstrap creates the local admin on first start. When no password is configured, a random
// one is generated and logged once (the admin must change it at first login).
func (s *Service) Bootstrap(ctx context.Context) error {
	if !s.cfg.Local {
		return nil
	}
	password, generated := s.cfg.BootstrapPassword, false
	if password == "" {
		password, generated = GeneratePassword(), true
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	created, err := s.st.EnsureLocalAdmin(ctx, LocalAdminUsername, "admin@local", hash, generated)
	if err != nil {
		return fmt.Errorf("create local admin: %w", err)
	}
	if created && generated {
		s.log.Warn("created the local admin account; sign in and change this password",
			"username", LocalAdminUsername, "password", password,
			"hint", "lost it? run: avalok admin reset-password")
	} else if created {
		s.log.Info("created the local admin account from AVALOK_AUTH_BOOTSTRAP_PASSWORD", "username", LocalAdminUsername)
	}
	return nil
}

// ResetLocalAdmin (re)creates the local admin and sets its password (generated when empty).
// It also signs the admin out everywhere. Used by `avalok admin reset-password`.
func (s *Service) ResetLocalAdmin(ctx context.Context, password string) (string, error) {
	generated := password == ""
	if generated {
		password = GeneratePassword()
	} else if err := ValidatePassword(password); err != nil {
		return "", err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	if _, err := s.st.EnsureLocalAdmin(ctx, LocalAdminUsername, "admin@local", hash, generated); err != nil {
		return "", err
	}
	cred, err := s.st.GetLocalCredential(ctx, LocalAdminUsername)
	if err != nil {
		return "", err
	}
	if err := s.st.SetPassword(ctx, cred.UserID, hash, generated, true); err != nil {
		return "", err
	}
	if u, err := s.st.GetUser(ctx, cred.UserID); err == nil && u.Disabled {
		if _, err := s.st.UpdateUser(ctx, u.ID, true, false); err != nil {
			return "", err
		}
	}
	return password, nil
}

// ---- local login ----

// LoginLocal checks the local admin password with lockout. mustChange is true when the
// password was generated and has to be replaced.
func (s *Service) LoginLocal(ctx context.Context, username, password string) (user *model.User, mustChange bool, err error) {
	if !s.cfg.Local {
		return nil, false, ErrLocalDisabled
	}
	cred, err := s.st.GetLocalCredential(ctx, strings.TrimSpace(username))
	if errors.Is(err, store.ErrNotFound) {
		// Spend comparable time so usernames can't be probed by timing.
		VerifyPassword(password, dummyHash)
		return nil, false, ErrBadCredentials
	} else if err != nil {
		return nil, false, err
	}
	if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now()) {
		return nil, false, ErrLocked
	}
	if !VerifyPassword(password, cred.PasswordHash) {
		if err := s.st.RecordLoginFailure(ctx, cred.UserID, maxLoginFailures, lockoutDuration); err != nil {
			s.log.Error("record login failure", "error", err)
		}
		return nil, false, ErrBadCredentials
	}
	u, err := s.st.GetUser(ctx, cred.UserID)
	if err != nil {
		return nil, false, err
	}
	if u.Disabled {
		return nil, false, ErrDisabled
	}
	_ = s.st.ResetLoginFailures(ctx, u.ID)
	_ = s.st.TouchLogin(ctx, u.ID)
	return u, cred.MustChange, nil
}

// MustChangePassword reports whether a local user still has a generated password.
func (s *Service) MustChangePassword(ctx context.Context, userID string) bool {
	cred, err := s.st.GetLocalCredentialByUser(ctx, userID)
	return err == nil && cred.MustChange
}

// ChangePassword replaces a local password after checking the current one. Other sessions
// of the user are revoked; keepSession stays signed in.
func (s *Service) ChangePassword(ctx context.Context, userID, current, next, keepSession string) error {
	cred, err := s.st.GetLocalCredentialByUser(ctx, userID)
	if err != nil {
		return err
	}
	if !VerifyPassword(current, cred.PasswordHash) {
		return ErrBadCredentials
	}
	if err := ValidatePassword(next); err != nil {
		return err
	}
	if current == next {
		return errors.New("the new password must differ from the current one")
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.st.SetPassword(ctx, userID, hash, false, false); err != nil {
		return err
	}
	sessions, err := s.st.ListSessions(ctx, userID)
	if err != nil {
		return err
	}
	for _, se := range sessions {
		if se.ID != keepSession {
			_ = s.st.DeleteSession(ctx, se.ID, userID)
		}
	}
	return nil
}

// dummyHash is verified against for unknown usernames.
var dummyHash, _ = HashPassword("avalok-timing-equalizer")

// ---- sessions & tokens ----

// StartSession creates a session for user and sets the cookie.
func (s *Service) StartSession(ctx context.Context, w http.ResponseWriter, user *model.User, ip, userAgent string) (*model.Session, error) {
	token, hash := NewToken(sessionPrefix)
	if len(userAgent) > 400 {
		userAgent = userAgent[:400]
	}
	sess := &model.Session{UserID: user.ID, ExpiresAt: time.Now().Add(s.cfg.SessionTTL), IP: ip, UserAgent: userAgent}
	if err := s.st.CreateSession(ctx, sess, hash); err != nil {
		return nil, err
	}
	http.SetCookie(w, &http.Cookie{Name: s.CookieName(), Value: token, Path: "/", HttpOnly: true, Secure: s.secure,
		SameSite: http.SameSiteLaxMode, Expires: sess.ExpiresAt})
	return sess, nil
}

// Logout deletes the caller's session and clears the cookie.
func (s *Service) Logout(ctx context.Context, w http.ResponseWriter, p *Principal) {
	if p != nil && p.Session != nil {
		_ = s.st.DeleteSession(ctx, p.Session.ID, "")
	}
	http.SetCookie(w, &http.Cookie{Name: s.CookieName(), Value: "", Path: "/", HttpOnly: true, Secure: s.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// Authenticate resolves the caller from a bearer API token or the session cookie.
func (s *Service) Authenticate(ctx context.Context, r *http.Request) (*Principal, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || !strings.HasPrefix(tok, APITokenPrefix) {
			return nil, ErrUnauthenticated
		}
		t, u, err := s.st.APITokenByHash(ctx, HashToken(tok))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, ErrUnauthenticated
			}
			return nil, err
		}
		if u.Disabled {
			return nil, ErrDisabled
		}
		return &Principal{User: u, Token: t}, nil
	}
	c, err := r.Cookie(s.CookieName())
	if err != nil || !strings.HasPrefix(c.Value, sessionPrefix) {
		return nil, ErrUnauthenticated
	}
	sess, u, err := s.st.SessionByToken(ctx, HashToken(c.Value), s.cfg.IdleTimeout)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnauthenticated
		}
		return nil, err
	}
	if u.Disabled {
		return nil, ErrDisabled
	}
	_ = s.st.TouchSession(ctx, sess.ID)
	return &Principal{User: u, Session: sess}, nil
}

// CreateAPIToken issues a token for userID; the plaintext is returned once.
func (s *Service) CreateAPIToken(ctx context.Context, userID, name string, expiresInDays int) (*model.APIToken, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, "", errors.New("token name is required")
	}
	plain, hash := NewToken(APITokenPrefix)
	t := &model.APIToken{UserID: userID, Name: name, Prefix: plain[:len(APITokenPrefix)+6], Hash: hash}
	if expiresInDays > 0 {
		exp := time.Now().Add(time.Duration(expiresInDays) * 24 * time.Hour)
		t.ExpiresAt = &exp
	}
	if err := s.st.CreateAPIToken(ctx, t); err != nil {
		return nil, "", err
	}
	return t, plain, nil
}

// ---- SSO ----

// Options lists the enabled sign-in providers for the login page.
func (s *Service) Options(ctx context.Context) ([]ProviderOption, error) {
	ps, err := s.st.ListAuthProviders(ctx, false)
	if err != nil {
		return nil, err
	}
	out := []ProviderOption{}
	for _, p := range ps {
		if p.Enabled {
			out = append(out, ProviderOption{ID: p.ID, Kind: p.Kind, DisplayName: p.DisplayName})
		}
	}
	return out, nil
}

// BeginSSO redirects the browser to the provider's login page.
func (s *Service) BeginSSO(w http.ResponseWriter, r *http.Request, providerID, returnTo string) error {
	ctx := r.Context()
	if s.publicURL == nil {
		return ssoFail("sso_failed", "AVALOK_PUBLIC_URL is not set, so the identity provider has nowhere to send you back", nil)
	}
	ap, cp, err := s.provider(ctx, providerID)
	if err != nil {
		return err
	}
	state, _ := NewToken("")
	data := map[string]string{"return_to": SafeReturnTo(returnTo)}
	var target string
	switch ap.Kind {
	case model.IdPOIDC:
		target, err = cp.oidc.begin(state, data)
	case model.IdPSAML:
		target, err = cp.saml.begin(state, data)
	default:
		err = ErrProviderNotFound
	}
	if err != nil {
		return ssoFail("sso_failed", "could not start sign-in", err)
	}
	if err := s.st.PutSSOState(ctx, state, providerID, data, ssoStateTTL); err != nil {
		return err
	}
	s.setStateCookie(w, state, ap.Kind)
	http.Redirect(w, r, target, http.StatusFound)
	return nil
}

// setStateCookie binds the login to this browser (prevents login CSRF). SAML posts back
// cross-site, so its cookie needs SameSite=None, which browsers only accept with Secure.
func (s *Service) setStateCookie(w http.ResponseWriter, state string, kind model.IdentityProviderKind) {
	c := &http.Cookie{Name: ssoCookie, Value: state, Path: "/auth/sso/", HttpOnly: true, Secure: s.secure,
		MaxAge: int(ssoStateTTL.Seconds()), SameSite: http.SameSiteLaxMode}
	if kind == model.IdPSAML && s.secure {
		c.SameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, c)
}

func (s *Service) takeState(w http.ResponseWriter, r *http.Request, providerID, state string, kind model.IdentityProviderKind) (map[string]string, error) {
	cookieOK := false
	if c, err := r.Cookie(ssoCookie); err == nil && c.Value == state {
		cookieOK = true
	}
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: "", Path: "/auth/sso/", MaxAge: -1, HttpOnly: true, Secure: s.secure})
	// Plain-http SAML can't carry a cross-site cookie; there the InResponseTo check is the binding.
	if !cookieOK && !(kind == model.IdPSAML && !s.secure) {
		return nil, ssoFail("state_mismatch", "this sign-in was started in another browser or has expired; please try again", nil)
	}
	pid, data, err := s.st.TakeSSOState(r.Context(), state)
	if err != nil || pid != providerID {
		return nil, ssoFail("state_mismatch", "this sign-in link has expired or was already used; please try again", err)
	}
	return data, nil
}

// FinishSSO completes an OIDC callback or SAML ACS post and returns the signed-in user and
// where to send them. The caller starts the session.
func (s *Service) FinishSSO(w http.ResponseWriter, r *http.Request, providerID string) (*model.User, string, error) {
	ctx := r.Context()
	ap, cp, err := s.provider(ctx, providerID)
	if err != nil {
		return nil, "", ssoFail("sso_failed", "unknown or disabled sign-in provider", err)
	}
	var id *identity
	var data map[string]string
	switch ap.Kind {
	case model.IdPOIDC:
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			return nil, "", ssoFail("sso_failed", "the identity provider refused the sign-in: "+orDefault(q.Get("error_description"), e), nil)
		}
		if data, err = s.takeState(w, r, providerID, q.Get("state"), ap.Kind); err != nil {
			return nil, "", err
		}
		id, err = cp.oidc.finish(ctx, q.Get("code"), data)
	case model.IdPSAML:
		if err := r.ParseForm(); err != nil {
			return nil, "", ssoFail("sso_failed", "malformed SAML response", err)
		}
		if data, err = s.takeState(w, r, providerID, r.PostForm.Get("RelayState"), ap.Kind); err != nil {
			return nil, "", err
		}
		id, err = cp.saml.finish(r, data)
	default:
		err = ErrProviderNotFound
	}
	if err != nil {
		var se *SSOError
		if errors.As(err, &se) {
			return nil, "", se
		}
		return nil, "", ssoFail("sso_failed", "sign-in could not be verified", err)
	}
	if id.Subject == "" {
		return nil, "", ssoFail("sso_failed", "the identity provider did not send a user identifier", nil)
	}
	// Roles count as groups: teams and admin_groups can map either.
	id.Groups = mergeUnique(id.Groups, id.Roles)
	if id.Details == nil {
		id.Details = &model.LoginDetails{Attributes: map[string][]string{}, Groups: id.Groups, Roles: []string{}}
	}
	id.Details.At, id.Details.Provider, id.Details.ProviderKind = time.Now().UTC(), providerID, ap.Kind
	user, err := s.st.UpsertLoginUser(ctx, store.UserLogin{Provider: providerID, ProviderKind: ap.Kind, Subject: id.Subject,
		Email: strings.ToLower(id.Email), Name: id.Name, Groups: id.Groups, IdPAdmin: s.isIdPAdmin(id), Details: id.Details},
		s.cfg.AutoCreateUsers)
	if errors.Is(err, store.ErrNotFound) {
		s.logNoAccess(providerID, id, "user not created (auto_create_users is off)")
		return nil, "", ssoFail("no_access", "your account has not been added to Avalok yet; ask an administrator", nil)
	} else if err != nil {
		return nil, "", err
	}
	if user.Disabled {
		return nil, "", ssoFail("disabled", "your Avalok account is disabled", nil)
	}
	if !user.IsAdmin {
		sub, err := s.st.SubjectFor(ctx, user)
		if err != nil {
			return nil, "", err
		}
		if len(sub.Grants) == 0 {
			s.logNoAccess(providerID, id, "no team matches")
			return nil, "", ssoFail("no_access", "you signed in, but no team gives you access yet; ask an administrator to map one of your groups or roles."+
				accessSummary(id.Details), nil)
		}
	}
	return user, data["return_to"], nil
}

// logNoAccess logs what the IdP sent for a refused sign-in, so admins can map the right groups.
func (s *Service) logNoAccess(providerID string, id *identity, reason string) {
	attrs := make([]string, 0, len(id.Details.Attributes))
	for k := range id.Details.Attributes {
		attrs = append(attrs, k)
	}
	sort.Strings(attrs)
	s.log.Info("SSO sign-in has no access", "provider", providerID, "email", id.Email, "reason", reason,
		"groups", id.Details.Groups, "roles", id.Details.Roles, "attributes", attrs, "warnings", id.Details.Warnings)
}

func (s *Service) isIdPAdmin(id *identity) bool {
	for _, e := range s.cfg.AdminEmails {
		if strings.EqualFold(strings.TrimSpace(e), id.Email) && id.Email != "" {
			return true
		}
	}
	for _, g := range s.cfg.AdminGroups {
		for _, have := range id.Groups {
			if g == have {
				return true
			}
		}
	}
	return false
}

// SAMLMetadata returns the SP metadata XML for a SAML provider (give this URL to the IdP).
func (s *Service) SAMLMetadata(ctx context.Context, providerID string) ([]byte, error) {
	// Served without fetching IdP metadata so admins can register the SP before the IdP is ready.
	ap, err := s.st.GetAuthProvider(ctx, providerID, true)
	if err != nil || ap.Kind != model.IdPSAML {
		return nil, ErrProviderNotFound
	}
	sp, err := s.baseSP(ctx, ap)
	if err != nil {
		return nil, err
	}
	return spMetadata(sp)
}

// identity is what an IdP asserted about the user.
type identity struct {
	Subject string
	Email   string
	Name    string
	Groups  []string
	Roles   []string // app roles; matched against teams and admin groups like groups
	Details *model.LoginDetails
}

// provider returns the provider row and its built client, rebuilding when the row changed
// or a previous build failed more than 30s ago (IdP outages heal without a restart).
func (s *Service) provider(ctx context.Context, id string) (*model.AuthProvider, *cachedProvider, error) {
	ap, err := s.st.GetAuthProvider(ctx, id, true)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, ErrProviderNotFound
		}
		return nil, nil, err
	}
	if !ap.Enabled {
		return nil, nil, ErrProviderNotFound
	}
	s.mu.Lock()
	cp := s.providers[id]
	s.mu.Unlock()
	if cp != nil && cp.updatedAt.Equal(ap.UpdatedAt) && (cp.err == nil || time.Since(cp.builtAt) < 30*time.Second) {
		return ap, cp, cp.err
	}
	cp = &cachedProvider{updatedAt: ap.UpdatedAt, builtAt: time.Now()}
	switch ap.Kind {
	case model.IdPOIDC:
		cp.oidc, cp.err = s.buildOIDC(ctx, ap)
	case model.IdPSAML:
		cp.saml, cp.err = s.buildSAML(ctx, ap)
	default:
		cp.err = fmt.Errorf("unsupported provider kind %q", ap.Kind)
	}
	if cp.err != nil {
		cp.err = ssoFail("sso_failed", "the identity provider is not reachable or misconfigured", cp.err)
		s.log.Warn("auth provider unavailable", "provider", id, "error", cp.err)
	}
	s.mu.Lock()
	s.providers[id] = cp
	s.mu.Unlock()
	return ap, cp, cp.err
}

// Test checks a provider's configuration (discovery / metadata) without saving it.
func (s *Service) Test(ctx context.Context, ap *model.AuthProvider) []TestStep {
	steps := []TestStep{}
	if s.publicURL == nil {
		steps = append(steps, TestStep{Name: "Public URL", OK: false, Message: "AVALOK_PUBLIC_URL is not set",
			Hint: "Set AVALOK_PUBLIC_URL (Helm: publicUrl) to the address users open, e.g. https://avalok.example.com"})
		return steps
	}
	steps = append(steps, TestStep{Name: "Public URL", OK: true, Message: s.publicURL.String()})
	switch ap.Kind {
	case model.IdPOIDC:
		p, err := s.buildOIDC(ctx, ap)
		if err != nil {
			return append(steps, TestStep{Name: "OpenID discovery", Message: err.Error(),
				Hint: "Check the issuer URL. Avalok fetches <issuer>/.well-known/openid-configuration; the server must reach it over HTTPS."})
		}
		steps = append(steps, TestStep{Name: "OpenID discovery", OK: true, Message: "found " + p.provider.Endpoint().AuthURL})
		steps = append(steps, TestStep{Name: "Redirect URI", OK: true, Warning: true, Message: p.oauth.RedirectURL,
			Hint: "Register this exact redirect URI in your identity provider."})
	case model.IdPSAML:
		p, err := s.buildSAML(ctx, ap)
		if err != nil {
			return append(steps, TestStep{Name: "IdP metadata", Message: err.Error(),
				Hint: "Check the metadata URL (or pasted XML). It must be the IdP's SAML 2.0 federation metadata."})
		}
		steps = append(steps, TestStep{Name: "IdP metadata", OK: true, Message: "IdP " + p.sp.IDPMetadata.EntityID})
		if loc := p.sp.GetSSOBindingLocation(redirectBinding); loc == "" {
			steps = append(steps, TestStep{Name: "SSO endpoint", Message: "the IdP has no HTTP-Redirect SSO endpoint",
				Hint: "Enable the HTTP-Redirect binding for this application in your IdP."})
		} else {
			steps = append(steps, TestStep{Name: "SSO endpoint", OK: true, Message: loc})
		}
		steps = append(steps, TestStep{Name: "Service provider", OK: true, Warning: true,
			Message: "ACS " + p.sp.AcsURL.String() + " · Entity ID " + p.sp.EntityID,
			Hint:    "Give your IdP the SP metadata URL " + p.sp.MetadataURL.String()})
	}
	return steps
}

// TestStep mirrors connector.TestStep for provider checks.
type TestStep struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Warning bool   `json:"warning,omitempty"`
	Message string `json:"message,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// SafeReturnTo keeps post-login redirects on this site (relative paths only).
func SafeReturnTo(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || strings.ContainsAny(p, "\r\n") {
		return "/"
	}
	return p
}

func (s *Service) callbackURL(providerID, suffix string) url.URL {
	u := *s.publicURL
	u.Path = strings.TrimRight(u.Path, "/") + "/auth/sso/" + url.PathEscape(providerID) + "/" + suffix
	return u
}

func orDefault(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func cfgString(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func cfgBool(m map[string]any, k string) bool {
	v, _ := m[k].(bool)
	return v
}

func cfgStrings(m map[string]any, k string) []string {
	switch v := m[k].(type) {
	case []string:
		return v
	case []any:
		out := []string{}
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		return strings.Fields(strings.ReplaceAll(v, ",", " "))
	}
	return nil
}
