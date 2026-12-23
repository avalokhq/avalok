package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/authn"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// ---- second step of a local sign-in ----

type mfaLoginBody struct {
	Token string `json:"mfa_token"`
	Code  string `json:"code"`
}

// localMFA finishes a sign-in with an authenticator or recovery code.
func (s *Server) localMFA(w http.ResponseWriter, r *http.Request) error {
	if err := s.checkLoginOrigin(r); err != nil {
		return err
	}
	var body mfaLoginBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if strings.TrimSpace(body.Code) == "" {
		return errInvalid("code", "Enter the 6-digit code from your authenticator app, or a recovery code.")
	}
	u, recovery, err := s.Auth.VerifyMFALogin(r.Context(), body.Token, body.Code)
	if err != nil {
		if u != nil && s.Audit != nil {
			s.Audit.Record(model.AuditEvent{Action: model.AuditMFAFailed, TargetType: "user", TargetID: u.ID, TargetName: u.Email,
				IP: s.clientIP(r), Outcome: "denied", Details: map[string]any{"reason": err.Error()}})
		}
		return err
	}
	method := "totp"
	extra := map[string]any{}
	if recovery {
		method = "recovery_code"
		left, _ := s.Auth.RecoveryCodesLeft(r.Context(), u.ID)
		extra["recovery_codes_left"] = left
	}
	return s.finishLocalLogin(w, r, u, false, map[string]any{"provider": "local", "mfa": method}, extra)
}

// loginMFASetupStart begins the authenticator setup a role requires before the first sign-in.
func (s *Server) loginMFASetupStart(w http.ResponseWriter, r *http.Request) error {
	if err := s.checkLoginOrigin(r); err != nil {
		return err
	}
	var body mfaLoginBody
	if err := decode(r, &body); err != nil {
		return err
	}
	u, err := s.Auth.SetupTokenUser(r.Context(), body.Token)
	if err != nil {
		return err
	}
	setup, err := s.Auth.StartMFASetup(r.Context(), u)
	if err != nil {
		return err
	}
	return ok(w, setup)
}

// loginMFASetupConfirm turns 2FA on and signs the user in.
func (s *Server) loginMFASetupConfirm(w http.ResponseWriter, r *http.Request) error {
	if err := s.checkLoginOrigin(r); err != nil {
		return err
	}
	var body mfaLoginBody
	if err := decode(r, &body); err != nil {
		return err
	}
	u, err := s.Auth.SetupTokenUser(r.Context(), body.Token)
	if err != nil {
		return err
	}
	codes, err := s.Auth.ConfirmMFASetup(r.Context(), u.ID, body.Code)
	if err != nil {
		return err
	}
	if err := s.Auth.FinishSetupToken(r.Context(), body.Token); err != nil {
		return err
	}
	s.recordFor(r, u, model.AuditMFAEnable, nil)
	if u, err = s.Store.GetUser(r.Context(), u.ID); err != nil {
		return err
	}
	return s.finishLocalLogin(w, r, u, false, map[string]any{"provider": "local", "mfa": "setup"},
		map[string]any{"recovery_codes": codes})
}

// recordFor audits an action a user did on their own account outside a session.
func (s *Server) recordFor(r *http.Request, u *model.User, action string, details map[string]any) {
	if s.Audit == nil {
		return
	}
	s.Audit.Record(model.AuditEvent{ActorID: u.ID, ActorEmail: u.Email, Action: action, TargetType: "user",
		TargetID: u.ID, TargetName: u.Email, IP: s.clientIP(r), Outcome: "success", Details: details})
}

// ---- invite and password reset links ----

func linkPurpose(token string) string {
	if strings.HasPrefix(token, "avr_") {
		return store.TokenReset
	}
	return store.TokenInvite
}

// peekPasswordLink tells the set-password page who the link is for.
func (s *Server) peekPasswordLink(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	purpose := linkPurpose(token)
	u, exp, err := s.Auth.PeekPasswordToken(r.Context(), purpose, token)
	if err != nil {
		return err
	}
	st := s.loadSettings(r.Context())
	return ok(w, map[string]any{
		"purpose":       purpose,
		"email":         u.Email,
		"name":          u.Name,
		"username":      u.Username,
		"expires_at":    exp,
		"mfa_required":  s.Auth.Security(r.Context()).MFARequired(u.Role) && !u.MFAEnabled,
		"local_enabled": s.Auth.LocalEnabled(),
		"has_sso":       len(u.SSOProviders) > 0,
		"org_name":      st.OrgName,
	})
}

// usePasswordLink sets the password from an invite or reset link and continues the sign-in.
func (s *Server) usePasswordLink(w http.ResponseWriter, r *http.Request) error {
	if err := s.checkLoginOrigin(r); err != nil {
		return err
	}
	if !s.Auth.LocalEnabled() {
		return authn.ErrLocalDisabled
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := authn.ValidatePassword(body.Password); err != nil {
		return errInvalid("password", "Use at least 12 characters.")
	}
	token := r.PathValue("token")
	purpose := linkPurpose(token)
	u, err := s.Auth.CompletePasswordToken(r.Context(), purpose, token, body.Password)
	if err != nil {
		return err
	}
	action := model.AuditUserActivate
	if purpose == store.TokenReset {
		action = model.AuditPasswordReset
	}
	s.recordFor(r, u, action, map[string]any{"via": "link"})
	s.userChanged(u.ID)
	return s.afterPassword(w, r, u, false, map[string]any{"provider": "local", "via": purpose})
}

// ---- my security (profile) ----

func (s *Server) mySecurity(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	u, err := s.Store.GetUserDetail(r.Context(), rc.P.User.ID)
	if err != nil {
		return err
	}
	left := 0
	if u.MFAEnabled {
		if left, err = s.Auth.RecoveryCodesLeft(r.Context(), u.ID); err != nil {
			return err
		}
	}
	providers, err := s.Auth.Options(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{
		"has_password":        u.HasPassword,
		"mfa_enabled":         u.MFAEnabled,
		"mfa_required":        s.Auth.Security(r.Context()).MFARequired(u.Role),
		"recovery_codes_left": left,
		"identities":          u.Identities,
		"providers":           providers,
		"sso_ready":           s.Auth.PublicURL() != nil,
	})
}

func (s *Server) myMFASetup(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if !rc.P.User.HasPassword {
		return errForbidden("Two-factor authentication here is for local passwords. Your single sign-on provider handles it for your account.")
	}
	setup, err := s.Auth.StartMFASetup(r.Context(), rc.P.User)
	if err != nil {
		return err
	}
	return ok(w, setup)
}

func (s *Server) myMFAConfirm(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body struct {
		Code string `json:"code"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	codes, err := s.Auth.ConfirmMFASetup(r.Context(), rc.P.User.ID, body.Code)
	if err != nil {
		return err
	}
	s.audit(r, rc, model.AuditMFAEnable, "user", rc.P.User.ID, rc.P.User.Email, "success", nil)
	s.userChanged(rc.P.User.ID)
	return ok(w, map[string]any{"recovery_codes": codes})
}

type reauthBody struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// recentSignIn is how fresh a session must be to stand in for a password and code.
const recentSignIn = 10 * time.Minute

// reauth re-confirms the signed-in user for a sensitive change: their password (local users)
// and their second factor (when on). Users with neither (single sign-on only) must have
// signed in within recentSignIn, so a stolen old session can't be used.
func (s *Server) reauth(r *http.Request, rc *reqCtx, b reauthBody) error {
	u := rc.P.User
	if !u.HasPassword && !u.MFAEnabled {
		if rc.P.Session == nil || time.Since(rc.P.Session.CreatedAt) > recentSignIn {
			return newErr(http.StatusForbidden, "reauth_required", "Sign out and sign in again to confirm it's you, then retry within 10 minutes.")
		}
		return nil
	}
	if u.HasPassword {
		if err := s.Auth.VerifyCurrentPassword(r.Context(), u.ID, b.Password); err != nil {
			if errors.Is(err, authn.ErrBadCredentials) {
				return errInvalid("password", "Your password is wrong.")
			}
			return err
		}
	}
	if u.MFAEnabled {
		if strings.TrimSpace(b.Code) == "" {
			return errInvalid("code", "Enter a code from your authenticator app.")
		}
		if err := s.Auth.VerifySecondFactor(r.Context(), u.ID, b.Code); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) myMFADisable(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body reauthBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if !rc.P.User.MFAEnabled {
		return authn.ErrMFANotEnabled
	}
	if s.Auth.Security(r.Context()).MFARequired(rc.P.User.Role) {
		return errForbidden("Your role requires two-factor authentication, so it can't be turned off.").
			withHint("Lost your device? Use a recovery code, or ask an administrator to reset it.")
	}
	if err := s.reauth(r, rc, body); err != nil {
		return err
	}
	if err := s.Auth.DisableMFA(r.Context(), rc.P.User.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditMFADisable, "user", rc.P.User.ID, rc.P.User.Email, "success", nil)
	s.userChanged(rc.P.User.ID)
	return noContent(w)
}

func (s *Server) myRecoveryCodes(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body reauthBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if !rc.P.User.MFAEnabled {
		return authn.ErrMFANotEnabled
	}
	if err := s.reauth(r, rc, body); err != nil {
		return err
	}
	codes, err := s.Auth.RegenerateRecoveryCodes(r.Context(), rc.P.User.ID)
	if err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", rc.P.User.ID, rc.P.User.Email, "success", map[string]any{"field": "recovery_codes"})
	return ok(w, map[string]any{"recovery_codes": codes})
}

// myIdentityLink starts linking a single sign-on account to the signed-in user. The browser
// goes to the returned URL and comes back to the profile.
func (s *Server) myIdentityLink(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if rc.P.Session == nil {
		return errForbidden("Link single sign-on from the Avalok UI, not with an API token.")
	}
	var body struct {
		reauthBody
		Provider string `json:"provider"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := s.reauth(r, rc, body.reauthBody); err != nil {
		return err
	}
	target, err := s.Auth.BeginLink(r.Context(), w, body.Provider, rc.P.User.ID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"redirect": target})
}

func (s *Server) myIdentityUnlink(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.unlinkIdentity(r, rc.P.User.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "user", rc.P.User.ID, rc.P.User.Email, "success",
		map[string]any{"unlinked": r.PathValue("provider")})
	return noContent(w)
}

// unlinkIdentity removes one SSO sign-in, keeping at least one way to sign in.
func (s *Server) unlinkIdentity(r *http.Request, userID string) error {
	u, err := s.Store.GetUserDetail(r.Context(), userID)
	if err != nil {
		return err
	}
	provider := r.PathValue("provider")
	others := 0
	found := false
	for _, id := range u.Identities {
		if id.Provider == provider {
			found = true
		} else {
			others++
		}
	}
	if !found {
		return errNotFound("Linked sign-in")
	}
	if others == 0 && u.Username == "" {
		return newErr(http.StatusConflict, "conflict", "This is the only way this account signs in.").
			withHint("Link another single sign-on account first.")
	}
	if err := s.Store.UnlinkIdentity(r.Context(), userID, provider); err != nil {
		return err
	}
	s.userChanged(userID)
	return nil
}
