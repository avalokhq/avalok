package authn

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/avalokhq/avalok/internal/model"
)

type oidcProvider struct {
	provider    *oidc.Provider
	verifier    *oidc.IDTokenVerifier
	oauth       oauth2.Config
	groupsClaim string
	rolesClaim  string // "" tries defaultOIDCRoleAttrs
	emailClaim  string
	svc         *Service
}

func (s *Service) buildOIDC(ctx context.Context, ap *model.AuthProvider) (*oidcProvider, error) {
	issuer, clientID := cfgString(ap.Config, "issuer"), cfgString(ap.Config, "client_id")
	if issuer == "" || clientID == "" {
		return nil, errors.New("issuer and client_id are required")
	}
	if s.publicURL == nil {
		return nil, errors.New("AVALOK_PUBLIC_URL is not set")
	}
	ctx = oidc.ClientContext(ctx, s.http)
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("discovery at %s failed: %w", issuer, err)
	}
	scopes := []string{oidc.ScopeOpenID, "email", "profile"}
	for _, sc := range cfgStrings(ap.Config, "scopes") {
		if sc != oidc.ScopeOpenID && sc != "email" && sc != "profile" {
			scopes = append(scopes, sc)
		}
	}
	cb := s.callbackURL(ap.ID, "callback")
	return &oidcProvider{
		provider: p,
		verifier: p.Verifier(&oidc.Config{ClientID: clientID}),
		oauth: oauth2.Config{ClientID: clientID, ClientSecret: ap.Secret["client_secret"], Endpoint: p.Endpoint(),
			RedirectURL: cb.String(), Scopes: scopes},
		groupsClaim: orDefault(cfgString(ap.Config, "groups_claim"), "groups"),
		rolesClaim:  cfgString(ap.Config, "roles_claim"),
		emailClaim:  orDefault(cfgString(ap.Config, "email_claim"), "email"),
		svc:         s,
	}, nil
}

// begin returns the IdP authorization URL; PKCE verifier and nonce go into the state data.
func (p *oidcProvider) begin(state string, data map[string]string) (string, error) {
	verifier := oauth2.GenerateVerifier()
	nonce, _ := NewToken("")
	data["verifier"], data["nonce"] = verifier, nonce
	return p.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

func (p *oidcProvider) finish(ctx context.Context, code string, data map[string]string) (*identity, error) {
	if code == "" {
		return nil, errors.New("the identity provider returned no authorization code")
	}
	ctx = oidc.ClientContext(ctx, p.svc.http)
	tok, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(data["verifier"]))
	if err != nil {
		return nil, ssoFail("sso_failed", "exchanging the authorization code failed (check the client secret)", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, errors.New("the identity provider returned no id_token")
	}
	idt, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, ssoFail("sso_failed", "the ID token could not be verified", err)
	}
	if idt.Nonce != data["nonce"] {
		return nil, ssoFail("state_mismatch", "the sign-in response does not match this login attempt", nil)
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	// Some IdPs (e.g. Okta org server, Google) put groups/email only in userinfo.
	if _, has := claims[p.groupsClaim]; !has || claimString(claims, p.emailClaim) == "" {
		if ui, err := p.provider.UserInfo(ctx, oauth2.StaticTokenSource(tok)); err == nil {
			extra := map[string]any{}
			if ui.Claims(&extra) == nil {
				for k, v := range extra {
					if _, ok := claims[k]; !ok {
						claims[k] = v
					}
				}
			}
		}
	}
	attrs := claimAttrs(claims)
	sel := attrSelection{rolesConfigured: p.rolesClaim, overage: oidcGroupsOverage(claims)}
	if p.groupsClaim != "groups" {
		sel.groupsConfigured = p.groupsClaim
	}
	if sel.groups = claimStrings(claims, p.groupsClaim); len(sel.groups) > 0 {
		sel.groupsFrom = p.groupsClaim
	}
	sel.roles, sel.rolesFrom = pickAttr(attrs, p.rolesClaim, defaultOIDCRoleAttrs)
	id := &identity{Subject: idt.Subject, Email: claimString(claims, p.emailClaim),
		Name: claimString(claims, "name"), Groups: sel.groups, Roles: sel.roles, Details: loginDetails(attrs, sel)}
	if id.Name == "" {
		id.Name = claimString(claims, "preferred_username")
	}
	if id.Email == "" && strings.Contains(claimString(claims, "preferred_username"), "@") {
		id.Email = claimString(claims, "preferred_username")
	}
	if v, ok := claims["email_verified"].(bool); ok && !v {
		id.Email = "" // never trust unverified emails for admin_emails matching
	}
	return id, nil
}

// oidcGroupsOverage reports Entra ID's "too many groups" signal: the groups claim is replaced
// by a _claim_names reference (or hasgroups in the implicit flow).
func oidcGroupsOverage(c map[string]any) bool {
	if names, ok := c["_claim_names"].(map[string]any); ok {
		if _, ok := names["groups"]; ok {
			return true
		}
	}
	has, _ := c["hasgroups"].(bool)
	return has
}

func claimString(c map[string]any, k string) string {
	s, _ := c[k].(string)
	return s
}

func claimStrings(c map[string]any, k string) []string {
	switch v := c[k].(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{v}
	}
	return []string{}
}
