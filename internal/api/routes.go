package api

import (
	"net/http"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/version"
)

// Handler returns the public HTTP handler (UI, API, SSO, agent endpoints).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// public
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/v1/version", func(w http.ResponseWriter, _ *http.Request) { _ = ok(w, version.Get()) })
	mux.HandleFunc("GET /api/v1/auth/options", s.public(0, s.authOptions))
	mux.HandleFunc("POST /api/v1/auth/local/login", s.public(20, s.localLogin))
	mux.HandleFunc("POST /api/v1/auth/local/mfa", s.public(20, s.localMFA))
	mux.HandleFunc("POST /api/v1/auth/local/mfa-setup", s.public(20, s.loginMFASetupStart))
	mux.HandleFunc("POST /api/v1/auth/local/mfa-setup/confirm", s.public(20, s.loginMFASetupConfirm))
	mux.HandleFunc("GET /api/v1/auth/password-links/{token}", s.public(30, s.peekPasswordLink))
	mux.HandleFunc("POST /api/v1/auth/password-links/{token}", s.public(10, s.usePasswordLink))
	mux.HandleFunc("GET /auth/sso/{provider}/login", s.public(30, s.ssoLogin))
	mux.HandleFunc("GET /auth/sso/{provider}/callback", s.public(30, s.ssoFinish))
	mux.HandleFunc("POST /auth/sso/{provider}/acs", s.public(30, s.ssoFinish))
	mux.HandleFunc("GET /auth/sso/{provider}/metadata", s.public(30, s.samlMetadata))
	mux.HandleFunc("GET /agent/install.sh", s.public(60, s.installScript("install.sh")))
	mux.HandleFunc("GET /agent/install.ps1", s.public(60, s.installScript("install.ps1")))
	mux.HandleFunc("POST /agent/v1/enroll", s.agentEndpoint(func(w http.ResponseWriter, r *http.Request) { s.Gateway.ServeEnroll(w, r) }))
	mux.HandleFunc("GET /agent/v1/connect", s.agentEndpoint(func(w http.ResponseWriter, r *http.Request) { s.Gateway.ServeConnect(w, r) }))

	// session
	mux.HandleFunc("GET /api/v1/me", s.authed(s.me))
	mux.HandleFunc("POST /api/v1/auth/logout", s.authed(s.logout))
	mux.HandleFunc("PUT /api/v1/me/password", s.authed(s.changePassword))
	mux.HandleFunc("GET /api/v1/me/tokens", s.authed(s.listTokens))
	mux.HandleFunc("POST /api/v1/me/tokens", s.authed(s.createToken))
	mux.HandleFunc("DELETE /api/v1/me/tokens/{id}", s.authed(s.deleteToken))
	mux.HandleFunc("GET /api/v1/me/security", s.authed(s.mySecurity))
	mux.HandleFunc("POST /api/v1/me/mfa/setup", s.authed(s.myMFASetup))
	mux.HandleFunc("POST /api/v1/me/mfa/confirm", s.authed(s.myMFAConfirm))
	mux.HandleFunc("POST /api/v1/me/mfa/disable", s.authed(s.myMFADisable))
	mux.HandleFunc("POST /api/v1/me/mfa/recovery-codes", s.authed(s.myRecoveryCodes))
	mux.HandleFunc("POST /api/v1/me/identities/link", s.authed(s.myIdentityLink))
	mux.HandleFunc("DELETE /api/v1/me/identities/{provider}", s.authed(s.myIdentityUnlink))

	// catalog
	mux.HandleFunc("GET /api/v1/services", s.authed(s.listServices))
	mux.HandleFunc("GET /api/v1/services/groups", s.authed(s.serviceGroups))
	mux.HandleFunc("POST /api/v1/services", s.adminOnly(s.createService))
	mux.HandleFunc("GET /api/v1/services/{id}", s.authed(s.getService))
	mux.HandleFunc("PATCH /api/v1/services/{id}", s.adminOnly(s.patchService))
	mux.HandleFunc("DELETE /api/v1/services/{id}", s.adminOnly(s.deleteService))
	mux.HandleFunc("GET /api/v1/labels", s.authed(s.labels))
	mux.HandleFunc("GET /api/v1/products", s.authed(s.listProducts))
	mux.HandleFunc("POST /api/v1/products", s.adminOnly(s.createProduct))
	mux.HandleFunc("POST /api/v1/products/preview", s.adminOnly(s.previewProduct))
	mux.HandleFunc("GET /api/v1/products/{id}", s.authed(s.getProduct))
	mux.HandleFunc("PATCH /api/v1/products/{id}", s.adminOnly(s.patchProduct))
	mux.HandleFunc("GET /api/v1/products/{id}/access", s.authed(s.productAccess))
	mux.HandleFunc("DELETE /api/v1/products/{id}", s.adminOnly(s.deleteProduct))
	mux.HandleFunc("GET /api/v1/sources", s.authed(s.listSources))
	mux.HandleFunc("POST /api/v1/sources", s.adminOnly(s.createSource))
	mux.HandleFunc("GET /api/v1/sources/{id}", s.authed(s.getSource))
	mux.HandleFunc("PATCH /api/v1/sources/{id}", s.adminOnly(s.patchSource))
	mux.HandleFunc("DELETE /api/v1/sources/{id}", s.adminOnly(s.deleteSource))
	mux.HandleFunc("POST /api/v1/sources/{id}/check", s.authed(s.checkSource))
	mux.HandleFunc("GET /api/v1/sources/{id}/files", s.authed(s.listFiles))
	mux.HandleFunc("GET /api/v1/sources/{id}/files/read", s.authed(s.readFile))
	mux.HandleFunc("GET /api/v1/sources/{id}/files/download", s.authed(s.downloadFile))
	mux.HandleFunc("POST /api/v1/sources/{id}/files/search", s.authed(s.searchFiles))

	// fleet
	mux.HandleFunc("GET /api/v1/connection-kinds", s.authed(s.connectionKinds))
	mux.HandleFunc("GET /api/v1/connections", s.need(authz.PermFleetRead, s.listConnections))
	mux.HandleFunc("POST /api/v1/connections", s.adminOnly(s.createConnection))
	mux.HandleFunc("POST /api/v1/connections/test", s.adminOnly(s.testUnsavedConnection))
	mux.HandleFunc("GET /api/v1/connections/{id}", s.need(authz.PermFleetRead, s.getConnection))
	mux.HandleFunc("PATCH /api/v1/connections/{id}", s.adminOnly(s.patchConnection))
	mux.HandleFunc("DELETE /api/v1/connections/{id}", s.adminOnly(s.deleteConnection))
	mux.HandleFunc("POST /api/v1/connections/{id}/test", s.adminOnly(s.testConnection))
	mux.HandleFunc("GET /api/v1/connections/{id}/explore", s.adminOnly(s.exploreConnection))
	mux.HandleFunc("POST /api/v1/connections/{id}/import", s.adminOnly(s.importSources))
	mux.HandleFunc("GET /api/v1/agents", s.need(authz.PermFleetRead, s.listAgents))
	mux.HandleFunc("GET /api/v1/agents/{id}", s.need(authz.PermFleetRead, s.getAgent))
	mux.HandleFunc("PATCH /api/v1/agents/{id}", s.adminOnly(s.patchAgent))
	mux.HandleFunc("DELETE /api/v1/agents/{id}", s.adminOnly(s.deleteAgent))
	mux.HandleFunc("POST /api/v1/agents/{id}/revoke", s.adminOnly(s.revokeAgent))
	mux.HandleFunc("GET /api/v1/agents/{id}/explore", s.adminOnly(s.exploreAgent))
	mux.HandleFunc("POST /api/v1/agents/{id}/import", s.adminOnly(s.importAgentSources))
	mux.HandleFunc("GET /api/v1/enrollment-tokens", s.adminOnly(s.listEnrollmentTokens))
	mux.HandleFunc("POST /api/v1/enrollment-tokens", s.adminOnly(s.createEnrollmentToken))
	mux.HandleFunc("DELETE /api/v1/enrollment-tokens/{id}", s.adminOnly(s.deleteEnrollmentToken))

	// streaming
	mux.HandleFunc("GET /api/v1/stream", s.authed(s.stream))

	// administration
	mux.HandleFunc("GET /api/v1/roles", s.authed(s.listRoles))
	mux.HandleFunc("GET /api/v1/users", s.need(authz.PermUsersRead, s.listUsers))
	mux.HandleFunc("POST /api/v1/users", s.need(authz.PermUsersManage, s.createUser))
	mux.HandleFunc("POST /api/v1/users/bulk", s.need(authz.PermUsersManage, s.bulkCreateUsers))
	mux.HandleFunc("GET /api/v1/users/lookup", s.need(authz.PermUsersLookup, s.lookupUsers))
	mux.HandleFunc("GET /api/v1/users/sign-in-summary", s.need(authz.PermUsersRead, s.signInSummary))
	mux.HandleFunc("GET /api/v1/users/{id}", s.need(authz.PermUsersRead, s.getUser))
	mux.HandleFunc("PATCH /api/v1/users/{id}", s.need(authz.PermUsersManage, s.patchUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", s.need(authz.PermUsersManage, s.deleteUser))
	mux.HandleFunc("POST /api/v1/users/{id}/invite", s.need(authz.PermUsersManage, s.reinviteUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}/invite", s.need(authz.PermUsersManage, s.revokeInvite))
	mux.HandleFunc("POST /api/v1/users/{id}/reset-password", s.need(authz.PermUsersManage, s.resetUserPassword))
	mux.HandleFunc("POST /api/v1/users/{id}/unlock", s.need(authz.PermUsersManage, s.unlockUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}/mfa", s.need(authz.PermUsersManage, s.resetUserMFA))
	mux.HandleFunc("DELETE /api/v1/users/{id}/identities/{provider}", s.need(authz.PermUsersManage, s.unlinkUserIdentity))
	mux.HandleFunc("POST /api/v1/users/{id}/identities", s.need(authz.PermUsersManage, s.addUserIdentity))
	mux.HandleFunc("DELETE /api/v1/users/{id}/identity-claims/{provider}", s.need(authz.PermUsersManage, s.deleteIdentityClaim))
	mux.HandleFunc("POST /api/v1/users/{id}/password", s.need(authz.PermUsersManage, s.addUserPassword))
	mux.HandleFunc("DELETE /api/v1/users/{id}/password", s.need(authz.PermUsersManage, s.removeUserPassword))
	mux.HandleFunc("GET /api/v1/users/{id}/access", s.need(authz.PermUsersRead, s.userAccess))
	mux.HandleFunc("GET /api/v1/users/{id}/sessions", s.need(authz.PermUsersRead, s.userSessions))
	mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.need(authz.PermUsersManage, s.deleteSession))
	mux.HandleFunc("GET /api/v1/teams", s.need(authz.PermTeamsRead, s.listTeams))
	mux.HandleFunc("POST /api/v1/teams", s.need(authz.PermTeamsManage, s.createTeam))
	mux.HandleFunc("GET /api/v1/teams/{id}", s.need(authz.PermTeamsRead, s.getTeam))
	mux.HandleFunc("PUT /api/v1/teams/{id}", s.need(authz.PermTeamsManage, s.putTeam))
	mux.HandleFunc("DELETE /api/v1/teams/{id}", s.need(authz.PermTeamsManage, s.deleteTeam))
	mux.HandleFunc("POST /api/v1/teams/{id}/add-group-members", s.need(authz.PermTeamsManage, s.addGroupMembers))
	mux.HandleFunc("GET /api/v1/team-names", s.need(authz.PermTeamsLookup, s.teamNames))
	mux.HandleFunc("GET /api/v1/access-grants", s.need(authz.PermAccessRead, s.listAccessGrants))
	mux.HandleFunc("POST /api/v1/access-grants", s.authed(s.createAccessGrant))
	mux.HandleFunc("POST /api/v1/access-grants/preview", s.authed(s.previewAccessGrant))
	mux.HandleFunc("PUT /api/v1/access-grants/{id}", s.authed(s.putAccessGrant))
	mux.HandleFunc("DELETE /api/v1/access-grants/{id}", s.authed(s.deleteAccessGrant))
	mux.HandleFunc("GET /api/v1/auth-providers", s.need(authz.PermSSORead, s.listProviders))
	mux.HandleFunc("POST /api/v1/auth-providers", s.adminOnly(s.createProvider))
	mux.HandleFunc("GET /api/v1/auth-providers/{id}", s.need(authz.PermSSORead, s.getProvider))
	mux.HandleFunc("PATCH /api/v1/auth-providers/{id}", s.adminOnly(s.patchProvider))
	mux.HandleFunc("DELETE /api/v1/auth-providers/{id}", s.adminOnly(s.deleteProvider))
	mux.HandleFunc("POST /api/v1/auth-providers/{id}/test", s.adminOnly(s.testProvider))
	mux.HandleFunc("GET /api/v1/audit", s.need(authz.PermAuditRead, s.listAudit))
	mux.HandleFunc("GET /api/v1/audit/export", s.need(authz.PermAuditRead, s.exportAudit))
	mux.HandleFunc("GET /api/v1/settings", s.need(authz.PermSettingsRead, s.getSettings))
	mux.HandleFunc("PUT /api/v1/settings", s.adminOnly(s.putSettings))
	mux.HandleFunc("GET /api/v1/settings/security", s.need(authz.PermSettingsRead, s.getSecuritySettings))
	mux.HandleFunc("PUT /api/v1/settings/security", s.adminOnly(s.putSecuritySettings))
	mux.HandleFunc("GET /api/v1/diagnostics", s.need(authz.PermDiagnostics, s.diagnostics))
	mux.HandleFunc("GET /api/v1/diagnostics/bundle", s.adminOnly(s.supportBundle))
	mux.HandleFunc("GET /api/v1/export", s.adminOnly(s.export))

	// unknown API paths get JSON 404s, everything else the UI
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, newErr(http.StatusNotFound, "not_found", "No such API endpoint: "+r.Method+" "+r.URL.Path))
	})
	mux.Handle("/", s.spa())

	return s.withRecover(s.withHeaders(s.withAccessLog(mux)))
}

// agentEndpoint serves agent traffic when this process holds the agent gateway.
func (s *Server) agentEndpoint(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Gateway == nil {
			s.fail(w, r, newErr(http.StatusServiceUnavailable, "unavailable", "This replica does not accept agent connections.").
				withHint("Route /agent/v1/ to the hub Service (the Helm chart's ingress does this), or run with role=all."))
			return
		}
		h(w, r)
	}
}
