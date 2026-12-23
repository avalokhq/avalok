package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/agentconn"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
)

// canViewFleet: admins and auditors.
func canViewFleet(rc *reqCtx) bool {
	return rc.Sub.Has(authz.PermFleetRead)
}

func requireFleetView(rc *reqCtx) error {
	if !canViewFleet(rc) {
		return errForbidden("Connections and agents are visible to administrators and auditors only.")
	}
	return nil
}

// agentSchema describes the sources an agent can serve, so the UI renders agent source forms
// the same way as connection ones.
var agentSchema = connector.KindSchema{
	Kind:        model.ConnAgent,
	DisplayName: "Agent",
	Description: "A small avalok-agent running on a VM or in a cluster. It connects out to Avalok, so no inbound ports or shared credentials are needed.",
	Category:    "host",
	DocsPath:    "/docs/sources/agent/",
	Sources: []connector.SourceSchema{
		{Kind: model.SourceFile, DisplayName: "Log files", Browsable: true,
			Description: "Follow a file, every file in a folder, or a glob. The agent only reads paths its allow_files setting permits.",
			Fields: []connector.Field{{Key: "path", Label: "Path", Type: connector.FieldText, Required: true,
				Placeholder: "/var/log/nginx/access.log", Help: "A file, a folder, or a glob like /var/log/app/*.log. On Windows use C:\\logs\\app.log."}}},
		{Kind: model.SourceJournald, DisplayName: "systemd journal",
			Description: "Linux journal entries, optionally for one unit.",
			Fields: []connector.Field{
				{Key: "unit", Label: "Unit", Type: connector.FieldText, Placeholder: "nginx.service", Help: "Leave empty for the whole journal."},
				{Key: "identifier", Label: "Syslog identifier", Type: connector.FieldText, Advanced: true, Help: "Only entries with this SYSLOG_IDENTIFIER."},
				{Key: "priority", Label: "Minimum priority", Type: connector.FieldSelect, Advanced: true, Help: "Only entries at this level or more severe.",
					Options: []connector.Option{{Value: "", Label: "Everything"}, {Value: "err", Label: "Errors"}, {Value: "warning", Label: "Warnings"}, {Value: "info", Label: "Info"}, {Value: "debug", Label: "Debug"}}}}},
		{Kind: model.SourceDocker, DisplayName: "Docker container",
			Description: "stdout/stderr of a Docker container. Restarts are followed.",
			Fields:      []connector.Field{{Key: "container", Label: "Container", Type: connector.FieldText, Required: true, Placeholder: "web", Help: "Container name or ID."}}},
		{Kind: model.SourceContainerd, DisplayName: "containerd / CRI container",
			Description: "A container managed by containerd or CRI-O (via crictl).",
			Fields:      []connector.Field{{Key: "container", Label: "Container", Type: connector.FieldText, Required: true, Help: "Container name or ID as shown by crictl ps."}}},
		{Kind: model.SourceIIS, DisplayName: "IIS site", Browsable: true,
			Description: "W3C access logs of an IIS website. The log folder is found automatically.",
			Fields:      []connector.Field{{Key: "site", Label: "Site", Type: connector.FieldText, Required: true, Placeholder: "Default Web Site", Help: "Site name or numeric site ID."}}},
		{Kind: model.SourceEventLog, DisplayName: "Windows Event Log",
			Description: "Entries from a Windows event log channel.",
			Fields: []connector.Field{
				{Key: "channel", Label: "Channel", Type: connector.FieldText, Required: true, Placeholder: "Application", Help: "Application, System, Security, or a channel like Microsoft-Windows-PowerShell/Operational."},
				{Key: "provider", Label: "Provider", Type: connector.FieldText, Advanced: true, Help: "Only events from this source/provider."},
				{Key: "level", Label: "Minimum level", Type: connector.FieldSelect, Advanced: true,
					Options: []connector.Option{{Value: "", Label: "Everything"}, {Value: "error", Label: "Errors"}, {Value: "warning", Label: "Warnings"}, {Value: "information", Label: "Information"}}}}},
		{Kind: model.SourceK8sWorkload, DisplayName: "Kubernetes workload (cluster agent)",
			Description: "Pods of a workload in the agent's own cluster.",
			Fields: []connector.Field{
				{Key: "namespace", Label: "Namespace", Type: connector.FieldText, Required: true},
				{Key: "workload_kind", Label: "Workload kind", Type: connector.FieldSelect, Required: true, Default: "deployment",
					Options: []connector.Option{{Value: "deployment", Label: "Deployment"}, {Value: "statefulset", Label: "StatefulSet"}, {Value: "daemonset", Label: "DaemonSet"}, {Value: "job", Label: "Job"}, {Value: "cronjob", Label: "CronJob"}, {Value: "pod", Label: "Pod"}}},
				{Key: "workload_name", Label: "Workload name", Type: connector.FieldText, Required: true},
				{Key: "container", Label: "Container", Type: connector.FieldText, Advanced: true, Help: "Leave empty for the first container, or turn on all containers."},
				{Key: "all_containers", Label: "All containers", Type: connector.FieldBool, Advanced: true}}},
	},
}

func (s *Server) connectionKinds(w http.ResponseWriter, _ *http.Request, _ *reqCtx) error {
	out := []connector.KindSchema{}
	for _, k := range connector.Kinds() {
		f, err := connector.Get(k)
		if err != nil {
			continue
		}
		out = append(out, f.Schema())
	}
	out = append(out, agentSchema)
	return ok(w, out)
}

// ---- connections ----

type connectionBody struct {
	Name        *string           `json:"name"`
	Kind        *string           `json:"kind"`
	Description *string           `json:"description"`
	Config      *map[string]any   `json:"config"`
	Secret      map[string]string `json:"secret"`
	Labels      *model.Labels     `json:"labels"`
}

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	page, err := s.Store.ListConnections(r.Context(), r.URL.Query().Get("q"), pageReq(r))
	if err != nil {
		return err
	}
	return ok(w, page)
}

func (s *Server) getConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	c, err := s.Store.GetConnection(r.Context(), r.PathValue("id"), false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Connection")
		}
		return err
	}
	w.Header().Set("ETag", etag(c.UpdatedAt))
	return ok(w, c)
}

func factoryFor(kind model.ConnectionKind) (connector.Factory, error) {
	f, err := connector.Get(kind)
	if err != nil {
		kinds := []string{}
		for _, k := range connector.Kinds() {
			kinds = append(kinds, string(k))
		}
		return nil, errInvalid("kind", "Unknown connection kind \""+string(kind)+"\". Choose one of: "+strings.Join(kinds, ", ")+".")
	}
	return f, nil
}

// validateConnection runs name/label checks, required-field checks and the connector's own
// validation. existing is the stored secret key list (so "keep current secret" passes).
func validateConnection(f connector.Factory, c *model.Connection, existing []string, checkName bool) error {
	if checkName {
		if err := validName("name", c.Name); err != nil {
			return err
		}
	}
	if err := validLabels("labels", c.Labels); err != nil {
		return err
	}
	if len(c.Description) > 2000 {
		return errInvalid("description", "Keep the description under 2000 characters.")
	}
	if err := connector.RequireFields(f.Schema().Fields, c.Config, c.Secret, existing); err != nil {
		return err
	}
	return f.ValidateConnection(c)
}

func (s *Server) createConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body connectionBody
	if err := decode(r, &body); err != nil {
		return err
	}
	c := &model.Connection{Config: map[string]any{}, Labels: model.Labels{}, Secret: map[string]string{}}
	if body.Name != nil {
		c.Name = strings.TrimSpace(*body.Name)
	}
	if body.Kind != nil {
		c.Kind = model.ConnectionKind(strings.TrimSpace(*body.Kind))
	}
	if body.Description != nil {
		c.Description = strings.TrimSpace(*body.Description)
	}
	if body.Config != nil {
		c.Config = *body.Config
	}
	if body.Labels != nil {
		c.Labels = *body.Labels
	}
	c.Secret = secrets.MergeSecret(nil, body.Secret)
	f, err := factoryFor(c.Kind)
	if err != nil {
		return err
	}
	if err := validateConnection(f, c, nil, true); err != nil {
		return err
	}
	if err := s.Store.CreateConnection(r.Context(), c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A connection named \""+c.Name+"\" already exists.")
		}
		return err
	}
	s.audit(r, rc, model.AuditCreate, "connection", c.ID, c.Name, "success", map[string]any{"kind": c.Kind})
	c.Secret = nil
	return writeJSON(w, http.StatusCreated, c)
}

// destinationKeys are config fields that decide where a connection's credentials are sent.
var destinationKeys = []string{"host", "port", "server", "endpoint", "endpoint_suffix", "account_name", "https",
	"jump_host", "host_key_fingerprint", "jump_host_key_fingerprint", "insecure_skip_verify", "insecure_ignore_host_key", "ca_data"}

// destinationChanged reports whether an update points the connection somewhere else.
func destinationChanged(old, next map[string]any) bool {
	norm := func(cfg map[string]any, k string) string {
		v := strings.TrimSpace(connector.ConfigString(cfg, k))
		if v == "false" {
			return "" // an unset switch is off
		}
		return v
	}
	for _, k := range destinationKeys {
		if norm(old, k) != norm(next, k) {
			return true
		}
	}
	return false
}

// mergedConnection loads a connection with its secret and applies a patch body to a copy.
func (s *Server) mergedConnection(ctx context.Context, id string, body *connectionBody) (*model.Connection, []string, error) {
	c, err := s.Store.GetConnection(ctx, id, true)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, errNotFound("Connection")
		}
		return nil, nil, err
	}
	existing := append([]string(nil), c.SecretKeys...)
	if body == nil {
		return c, existing, nil
	}
	if body.Kind != nil && model.ConnectionKind(*body.Kind) != c.Kind {
		return nil, nil, errInvalid("kind", "The kind of a connection cannot change; create a new connection instead.")
	}
	if body.Name != nil {
		c.Name = strings.TrimSpace(*body.Name)
	}
	if body.Description != nil {
		c.Description = strings.TrimSpace(*body.Description)
	}
	moved := false
	if body.Config != nil {
		moved = destinationChanged(c.Config, *body.Config)
		c.Config = *body.Config
	}
	if body.Labels != nil {
		c.Labels = *body.Labels
	}
	if moved {
		// The saved password or key is not sent to a new address: it must be entered again.
		c.Secret = secrets.MergeSecret(nil, body.Secret)
	} else {
		c.Secret = secrets.MergeSecret(c.Secret, body.Secret)
	}
	keys := make([]string, 0, len(c.Secret))
	for k := range c.Secret {
		keys = append(keys, k)
	}
	return c, keys, nil
}

func (s *Server) patchConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body connectionBody
	if err := decode(r, &body); err != nil {
		return err
	}
	cur, err := s.Store.GetConnection(r.Context(), r.PathValue("id"), false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Connection")
		}
		return err
	}
	if err := checkIfMatch(r, cur.UpdatedAt); err != nil {
		return err
	}
	c, keys, err := s.mergedConnection(r.Context(), cur.ID, &body)
	if err != nil {
		return err
	}
	f, err := factoryFor(c.Kind)
	if err != nil {
		return err
	}
	if err := validateConnection(f, c, keys, c.Name != cur.Name); err != nil {
		return err
	}
	if err := s.Store.UpdateConnection(r.Context(), c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A connection named \""+c.Name+"\" already exists.")
		}
		return err
	}
	changed := []string{}
	for k := range body.Secret {
		changed = append(changed, "secret."+k)
	}
	if body.Config != nil {
		changed = append(changed, "config")
	}
	if body.Labels != nil {
		changed = append(changed, "labels")
	}
	s.audit(r, rc, model.AuditUpdate, "connection", c.ID, c.Name, "success", map[string]any{"changed": changed})
	// running tails use the old settings; restart them
	s.stopSources(r.Context(), store.SourceFilter{ConnectionID: c.ID}, "connection_changed")
	s.policyChanged()
	fresh, err := s.Store.GetConnection(r.Context(), c.ID, false)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", etag(fresh.UpdatedAt))
	return ok(w, fresh)
}

// stopSources stops the upstreams of every source matching f.
func (s *Server) stopSources(ctx context.Context, f store.SourceFilter, reason string) {
	f.Vis = store.Visibility{All: true}
	cursor := ""
	for i := 0; i < 100; i++ {
		page, err := s.Store.ListSources(ctx, f, store.PageReq{Limit: 500, Cursor: cursor})
		if err != nil {
			s.Log.Warn("listing sources to restart failed", "error", err)
			return
		}
		for _, src := range page.Items {
			s.Fabric.StopSource(ctx, src.ID, reason)
		}
		if page.NextCursor == "" {
			return
		}
		cursor = page.NextCursor
	}
}

func (s *Server) deleteConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	c, err := s.Store.GetConnection(r.Context(), r.PathValue("id"), false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Connection")
		}
		return err
	}
	cascade := r.URL.Query().Get("cascade") == "true"
	if cascade {
		s.stopSources(r.Context(), store.SourceFilter{ConnectionID: c.ID}, "source_deleted")
	}
	if err := s.Store.DeleteConnection(r.Context(), c.ID, cascade); err != nil {
		var iu *store.InUseError
		if errors.As(err, &iu) {
			e := newErr(http.StatusConflict, "in_use", fmt.Sprintf("%s is still used by %d %s.", c.Name, iu.Count, iu.What))
			e.Details = map[string]any{"used_by": map[string]int{iu.What: iu.Count}}
			e.Hint = "Delete those sources first, or delete the connection together with its sources."
			return e
		}
		return err
	}
	s.audit(r, rc, model.AuditDelete, "connection", c.ID, c.Name, "success", map[string]any{"cascade": cascade})
	return noContent(w)
}

const testTimeout = 90 * time.Second

func (s *Server) runTest(ctx context.Context, f connector.Factory, c *model.Connection) (steps []connector.TestStep) {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			s.Log.Error("connection test panicked", "kind", c.Kind, "panic", v)
			steps = append(steps, connector.TestStep{Name: "Test", Message: "The test crashed; details are in the server logs."})
		}
	}()
	steps = f.Test(ctx, c)
	if ctx.Err() == context.DeadlineExceeded {
		steps = append(steps, connector.TestStep{Name: "Timeout", Message: "The test did not finish within " + testTimeout.String() + ".",
			Hint: "Check that Avalok can reach the endpoint (firewalls, proxies, private endpoints)."})
	}
	if steps == nil {
		steps = []connector.TestStep{}
	}
	return steps
}

func (s *Server) testUnsavedConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body connectionBody
	if err := decode(r, &body); err != nil {
		return err
	}
	c := &model.Connection{Name: "test", Config: map[string]any{}, Labels: model.Labels{}}
	if body.Kind != nil {
		c.Kind = model.ConnectionKind(*body.Kind)
	}
	if body.Config != nil {
		c.Config = *body.Config
	}
	c.Secret = secrets.MergeSecret(nil, body.Secret)
	f, err := factoryFor(c.Kind)
	if err != nil {
		return err
	}
	if err := connector.RequireFields(f.Schema().Fields, c.Config, c.Secret, nil); err != nil {
		return err
	}
	if err := f.ValidateConnection(c); err != nil {
		return err
	}
	return ok(w, map[string]any{"steps": s.runTest(r.Context(), f, c)})
}

func (s *Server) testConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body connectionBody
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			return err
		}
	}
	c, keys, err := s.mergedConnection(r.Context(), r.PathValue("id"), &body)
	if err != nil {
		return err
	}
	f, err := factoryFor(c.Kind)
	if err != nil {
		return err
	}
	if err := validateConnection(f, c, keys, false); err != nil {
		return err
	}
	steps := s.runTest(r.Context(), f, c)
	// remember the outcome when testing the saved settings
	if body.Config == nil && len(body.Secret) == 0 {
		now := time.Now()
		st := model.Status{Health: model.HealthOK, Message: "Test passed", CheckedAt: &now}
		for _, step := range steps {
			if !step.OK && !step.Warning {
				st = model.Status{Health: model.HealthDown, Message: step.Name + ": " + step.Message, CheckedAt: &now}
				break
			}
		}
		_ = s.Store.SetConnectionStatus(r.Context(), c.ID, st)
	}
	return ok(w, map[string]any{"steps": steps})
}

func (s *Server) exploreConnection(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	c, _, err := s.mergedConnection(r.Context(), r.PathValue("id"), nil)
	if err != nil {
		return err
	}
	f, err := factoryFor(c.Kind)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	items, err := f.Explore(ctx, c, r.URL.Query().Get("path"))
	if err != nil {
		return upstreamErr(err)
	}
	if items == nil {
		items = []connector.ExploreItem{}
	}
	return ok(w, items)
}

var unsafeNameChars = regexp.MustCompile(`[^a-z0-9._-]+`)

// toName turns arbitrary text (a workload or object name) into a valid catalog name.
func toName(s string) string {
	n := unsafeNameChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	n = strings.Trim(n, "-._")
	if len(n) > 63 {
		n = strings.Trim(n[:63], "-._")
	}
	return n
}

func (s *Server) importSources(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	c, err := s.Store.GetConnection(r.Context(), r.PathValue("id"), false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Connection")
		}
		return err
	}
	return s.importItems(w, r, rc, "connection", c.ID, c.Name, func(src *model.Source) { src.ConnectionID = c.ID })
}

// importAgentSources adds sources picked from an agent's explore view (POST /agents/{id}/import).
func (s *Server) importAgentSources(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	a, err := s.agentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return s.importItems(w, r, rc, "agent", a.ID, a.Name, func(src *model.Source) { src.AgentID = a.ID })
}

// importItems creates the sources in the request body, each read through the connection or
// agent that setOrigin assigns. Items that fail validation or permission checks are skipped
// and reported, not fatal.
func (s *Server) importItems(w http.ResponseWriter, r *http.Request, rc *reqCtx, targetType, targetID, targetName string, setOrigin func(*model.Source)) error {
	var body struct {
		Items          []model.Source `json:"items"`
		ServiceID      string         `json:"service_id"`
		CreateServices bool           `json:"create_services"`
		Labels         model.Labels   `json:"labels"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if len(body.Items) == 0 {
		return errInvalid("items", "Pick at least one item to add.")
	}
	if len(body.Items) > 1000 {
		return errInvalid("items", "Add at most 1000 sources at a time.")
	}
	if err := validLabels("labels", body.Labels); err != nil {
		return err
	}
	type skip struct {
		Item   string `json:"item"`
		Reason string `json:"reason"`
	}
	created, skipped := 0, []skip{}
	services := map[string]string{}
	for _, it := range body.Items {
		src := it
		src.ID, src.AgentID, src.ConnectionID = "", "", ""
		setOrigin(&src)
		src.Origin = model.OriginManual
		src.Name = toName(src.Name)
		src.Labels = src.Labels.Merge(body.Labels)
		for k := range src.Labels {
			if strings.HasPrefix(k, "avalok.io/") {
				delete(src.Labels, k)
			}
		}
		if src.Config == nil {
			src.Config = map[string]any{}
		}
		src.ServiceID = body.ServiceID
		if src.ServiceID == "" && body.CreateServices {
			svcName := toName(firstNonEmpty(it.Labels["app.kubernetes.io/name"], it.Labels["app"], src.Name))
			id, ok := services[svcName]
			if !ok {
				sv, err := s.Store.GetServiceByName(r.Context(), svcName)
				if errors.Is(err, store.ErrNotFound) {
					sv = &model.Service{Name: svcName, Labels: model.Labels{}.Merge(body.Labels), Origin: model.OriginManual}
					err = s.Store.CreateService(r.Context(), sv)
				}
				if err != nil {
					skipped = append(skipped, skip{src.Name, "service " + svcName + ": " + err.Error()})
					continue
				}
				id = sv.ID
				services[svcName] = id
			}
			src.ServiceID = id
		}
		if err := s.validateSource(r.Context(), &src, true); err != nil {
			skipped = append(skipped, skip{src.Name, errText(err)})
			continue
		}
		if err := requireCatalogAdmin(rc); err != nil {
			skipped = append(skipped, skip{src.Name, errText(err)})
			continue
		}
		if err := s.Store.CreateSource(r.Context(), &src); err != nil {
			reason := err.Error()
			if errors.Is(err, store.ErrConflict) {
				reason = "a source with this name already exists"
			}
			skipped = append(skipped, skip{src.Name, reason})
			continue
		}
		created++
	}
	s.audit(r, rc, model.AuditCreate, targetType, targetID, targetName, "success", map[string]any{"imported": created, "skipped": len(skipped)})
	return ok(w, map[string]any{"created": created, "skipped": len(skipped), "skipped_items": skipped})
}

func errText(err error) string {
	var ae *apiError
	var ve *connector.ValidationError
	switch {
	case errors.As(err, &ae):
		if len(ae.Fields) > 0 {
			return firstField(ae.Fields)
		}
		return ae.Detail
	case errors.As(err, &ve):
		return firstField(ve.Fields)
	}
	return err.Error()
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// ---- agents ----

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	q := r.URL.Query()
	page, err := s.Store.ListAgents(r.Context(), store.AgentFilter{Q: q.Get("q"), Mode: q.Get("mode"), Connected: queryBool(r, "connected")}, pageReq(r))
	if err != nil {
		return err
	}
	return ok(w, page)
}

func (s *Server) agentByID(ctx context.Context, id string) (*model.Agent, error) {
	a, err := s.Store.GetAgent(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("Agent")
	}
	return a, err
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	a, err := s.agentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return ok(w, a)
}

func (s *Server) patchAgent(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	a, err := s.agentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	var body struct {
		Name   *string       `json:"name"`
		Labels *model.Labels `json:"labels"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	name, labels := a.Name, a.Labels
	if body.Name != nil {
		name = strings.TrimSpace(*body.Name)
		if name != a.Name {
			if err := validName("name", name); err != nil {
				return err
			}
		}
	}
	if body.Labels != nil {
		labels = *body.Labels
		if err := validLabels("labels", labels); err != nil {
			return err
		}
	}
	if labels == nil {
		labels = model.Labels{}
	}
	out, err := s.Store.UpdateAgent(r.Context(), a.ID, name, labels)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "An agent named \""+name+"\" already exists.")
		}
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "agent", a.ID, out.Name, "success", map[string]any{"previous_name": a.Name})
	s.policyChanged()
	return ok(w, out)
}

func (s *Server) revokeAgent(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	a, err := s.agentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.Store.RevokeAgent(r.Context(), a.ID); err != nil {
		return err
	}
	s.Fabric.DisconnectAgent(r.Context(), a.ID)
	if s.Broker != nil {
		_ = s.Broker.Publish(broker.EventAgentRevoked, []byte(`{"id":"`+a.ID+`"}`))
	}
	s.audit(r, rc, model.AuditAgentRevoke, "agent", a.ID, a.Name, "success", nil)
	return noContent(w)
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	a, err := s.agentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	s.stopSources(r.Context(), store.SourceFilter{AgentID: a.ID}, "source_deleted")
	if err := s.Store.RevokeAgent(r.Context(), a.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	s.Fabric.DisconnectAgent(r.Context(), a.ID)
	if err := s.Store.DeleteAgent(r.Context(), a.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditDelete, "agent", a.ID, a.Name, "success", nil)
	return noContent(w)
}

func (s *Server) exploreAgent(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireFleetView(rc); err != nil {
		return err
	}
	a, err := s.agentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if !a.Connected {
		return newErr(http.StatusServiceUnavailable, "unavailable", "Agent "+a.Name+" is offline.").
			withHint("Check that the avalok-agent service is running on the host and can reach this server.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	items, err := agentconn.Explore(ctx, s.Fabric.AgentTransport(), a.ID, r.URL.Query().Get("path"))
	if err != nil {
		if errors.Is(err, agentconn.ErrOffline) {
			return newErr(http.StatusServiceUnavailable, "unavailable", "Agent "+a.Name+" is offline.")
		}
		return upstreamErr(err)
	}
	if items == nil {
		items = []connector.ExploreItem{}
	}
	return ok(w, items)
}

// ---- enrollment tokens ----

const enrollPrefix = "ave_"

func (s *Server) listEnrollmentTokens(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	toks, err := s.Store.ListEnrollmentTokens(r.Context())
	if err != nil {
		return err
	}
	return ok(w, toks)
}

func (s *Server) createEnrollmentToken(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body struct {
		Name           string       `json:"name"`
		Labels         model.Labels `json:"labels"`
		MaxUses        int          `json:"max_uses"`
		ExpiresInHours int          `json:"expires_in_hours"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		return errInvalid("name", "Name the token after where it will be used, e.g. \"prod web servers\".")
	}
	if err := validLabels("labels", body.Labels); err != nil {
		return err
	}
	if body.MaxUses < 0 {
		return errInvalid("max_uses", "Use 0 for unlimited, or a positive number.")
	}
	if body.ExpiresInHours < 0 || body.ExpiresInHours > 24*365 {
		return errInvalid("expires_in_hours", "Choose up to 8760 hours (one year), or 0 for no expiry.")
	}
	if body.Labels == nil {
		body.Labels = model.Labels{}
	}
	plain := secrets.RandomToken(enrollPrefix, 32)
	_, email := rc.actor()
	t := &model.EnrollmentToken{Name: body.Name, Labels: body.Labels, MaxUses: body.MaxUses, Prefix: plain[:len(enrollPrefix)+6],
		Hash: secrets.HashToken(plain), CreatedBy: email}
	if body.ExpiresInHours > 0 {
		exp := time.Now().UTC().Add(time.Duration(body.ExpiresInHours) * time.Hour)
		t.ExpiresAt = &exp
	}
	if err := s.Store.CreateEnrollmentToken(r.Context(), t); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditTokenCreate, "enrollment_token", t.ID, t.Name, "success", nil)
	return writeJSON(w, http.StatusCreated, map[string]any{"token": t, "plaintext": plain, "install": installCommands(s.serverURL(r), plain)})
}

// installCommands are copy-paste one-liners for each platform.
func installCommands(server, token string) map[string]string {
	return map[string]string{
		"linux": "curl -fsSL " + server + "/agent/install.sh | sudo sh -s -- --token " + token,
		"windows": "$env:AVALOK_TOKEN='" + token + "'; " +
			"iwr -useb " + server + "/agent/install.ps1 | iex",
		"helm": "helm install avalok-agent oci://ghcr.io/avalokhq/charts/avalok-agent -n avalok-agent --create-namespace " +
			"--set server=" + server + " --set name=<cluster-name> --set token=" + token,
		"docker": "docker run -d --name avalok-agent --restart unless-stopped " +
			"-e AVALOK_AGENT_SERVER=" + server + " -e AVALOK_AGENT_TOKEN=" + token + " " +
			"-v avalok-agent-state:/var/lib/avalok-agent -v /var/log:/var/log:ro " +
			"-v /var/run/docker.sock:/var/run/docker.sock:ro ghcr.io/avalokhq/avalok-agent:latest",
	}
}

func (s *Server) deleteEnrollmentToken(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id := r.PathValue("id")
	if err := s.Store.DeleteEnrollmentToken(r.Context(), id); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditTokenRevoke, "enrollment_token", id, "", "success", nil)
	return noContent(w)
}
