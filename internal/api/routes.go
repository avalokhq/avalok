package api

import (
	"net/http"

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

	// catalog
	mux.HandleFunc("GET /api/v1/services", s.authed(s.listServices))
	mux.HandleFunc("GET /api/v1/services/groups", s.authed(s.serviceGroups))
	mux.HandleFunc("POST /api/v1/services", s.authed(s.createService))
	mux.HandleFunc("GET /api/v1/services/{id}", s.authed(s.getService))
	mux.HandleFunc("PATCH /api/v1/services/{id}", s.authed(s.patchService))
	mux.HandleFunc("DELETE /api/v1/services/{id}", s.authed(s.deleteService))
	mux.HandleFunc("GET /api/v1/labels", s.authed(s.labels))
	mux.HandleFunc("GET /api/v1/products", s.authed(s.listProducts))
	mux.HandleFunc("POST /api/v1/products", s.adminOnly(s.createProduct))
	mux.HandleFunc("POST /api/v1/products/preview", s.authed(s.previewProduct))
	mux.HandleFunc("GET /api/v1/products/{id}", s.authed(s.getProduct))
	mux.HandleFunc("PATCH /api/v1/products/{id}", s.authed(s.patchProduct))
	mux.HandleFunc("DELETE /api/v1/products/{id}", s.adminOnly(s.deleteProduct))
	mux.HandleFunc("GET /api/v1/sources", s.authed(s.listSources))
	mux.HandleFunc("POST /api/v1/sources", s.authed(s.createSource))
	mux.HandleFunc("GET /api/v1/sources/{id}", s.authed(s.getSource))
	mux.HandleFunc("PATCH /api/v1/sources/{id}", s.authed(s.patchSource))
	mux.HandleFunc("DELETE /api/v1/sources/{id}", s.authed(s.deleteSource))
	mux.HandleFunc("POST /api/v1/sources/{id}/check", s.authed(s.checkSource))
	mux.HandleFunc("GET /api/v1/sources/{id}/files", s.authed(s.listFiles))
	mux.HandleFunc("GET /api/v1/sources/{id}/files/read", s.authed(s.readFile))
	mux.HandleFunc("GET /api/v1/sources/{id}/files/download", s.authed(s.downloadFile))
	mux.HandleFunc("POST /api/v1/sources/{id}/files/search", s.authed(s.searchFiles))

	// fleet
	mux.HandleFunc("GET /api/v1/connection-kinds", s.authed(s.connectionKinds))
	mux.HandleFunc("GET /api/v1/connections", s.authed(s.listConnections))
	mux.HandleFunc("POST /api/v1/connections", s.adminOnly(s.createConnection))
	mux.HandleFunc("POST /api/v1/connections/test", s.adminOnly(s.testUnsavedConnection))
	mux.HandleFunc("GET /api/v1/connections/{id}", s.authed(s.getConnection))
	mux.HandleFunc("PATCH /api/v1/connections/{id}", s.adminOnly(s.patchConnection))
	mux.HandleFunc("DELETE /api/v1/connections/{id}", s.adminOnly(s.deleteConnection))
	mux.HandleFunc("POST /api/v1/connections/{id}/test", s.adminOnly(s.testConnection))
	mux.HandleFunc("GET /api/v1/connections/{id}/explore", s.authed(s.exploreConnection))
	mux.HandleFunc("POST /api/v1/connections/{id}/import", s.authed(s.importSources))
	mux.HandleFunc("GET /api/v1/agents", s.authed(s.listAgents))
	mux.HandleFunc("GET /api/v1/agents/{id}", s.authed(s.getAgent))
	mux.HandleFunc("PATCH /api/v1/agents/{id}", s.adminOnly(s.patchAgent))
	mux.HandleFunc("DELETE /api/v1/agents/{id}", s.adminOnly(s.deleteAgent))
	mux.HandleFunc("POST /api/v1/agents/{id}/revoke", s.adminOnly(s.revokeAgent))
	mux.HandleFunc("GET /api/v1/agents/{id}/explore", s.authed(s.exploreAgent))
	mux.HandleFunc("POST /api/v1/agents/{id}/import", s.authed(s.importAgentSources))
	mux.HandleFunc("GET /api/v1/enrollment-tokens", s.adminOnly(s.listEnrollmentTokens))
	mux.HandleFunc("POST /api/v1/enrollment-tokens", s.adminOnly(s.createEnrollmentToken))
	mux.HandleFunc("DELETE /api/v1/enrollment-tokens/{id}", s.adminOnly(s.deleteEnrollmentToken))

	// streaming
	mux.HandleFunc("GET /api/v1/stream", s.authed(s.stream))

	// administration
	mux.HandleFunc("GET /api/v1/users", s.adminOnly(s.listUsers))
	mux.HandleFunc("PATCH /api/v1/users/{id}", s.adminOnly(s.patchUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", s.adminOnly(s.deleteUser))
	mux.HandleFunc("GET /api/v1/users/{id}/access", s.adminOnly(s.userAccess))
	mux.HandleFunc("GET /api/v1/users/{id}/sessions", s.adminOnly(s.userSessions))
	mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.adminOnly(s.deleteSession))
	mux.HandleFunc("GET /api/v1/teams", s.adminOnly(s.listTeams))
	mux.HandleFunc("POST /api/v1/teams", s.adminOnly(s.createTeam))
	mux.HandleFunc("GET /api/v1/teams/{id}", s.adminOnly(s.getTeam))
	mux.HandleFunc("PUT /api/v1/teams/{id}", s.adminOnly(s.putTeam))
	mux.HandleFunc("DELETE /api/v1/teams/{id}", s.adminOnly(s.deleteTeam))
	mux.HandleFunc("POST /api/v1/access/preview", s.adminOnly(s.accessPreview))
	mux.HandleFunc("GET /api/v1/auth-providers", s.adminOnly(s.listProviders))
	mux.HandleFunc("POST /api/v1/auth-providers", s.adminOnly(s.createProvider))
	mux.HandleFunc("GET /api/v1/auth-providers/{id}", s.adminOnly(s.getProvider))
	mux.HandleFunc("PATCH /api/v1/auth-providers/{id}", s.adminOnly(s.patchProvider))
	mux.HandleFunc("DELETE /api/v1/auth-providers/{id}", s.adminOnly(s.deleteProvider))
	mux.HandleFunc("POST /api/v1/auth-providers/{id}/test", s.adminOnly(s.testProvider))
	mux.HandleFunc("GET /api/v1/audit", s.adminOnly(s.listAudit))
	mux.HandleFunc("GET /api/v1/audit/export", s.adminOnly(s.exportAudit))
	mux.HandleFunc("GET /api/v1/settings", s.adminOnly(s.getSettings))
	mux.HandleFunc("PUT /api/v1/settings", s.adminOnly(s.putSettings))
	mux.HandleFunc("GET /api/v1/diagnostics", s.adminOnly(s.diagnostics))
	mux.HandleFunc("GET /api/v1/diagnostics/bundle", s.adminOnly(s.supportBundle))
	mux.HandleFunc("POST /api/v1/import/v1", s.adminOnly(s.importV1))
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
