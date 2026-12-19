package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/hub"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// nameRe is the rule for service, source, connection and team names: they appear in labels
// (avalok.io/service=<name>) and URLs, so keep them label-value safe.
var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$`)

const nameHint = "Use 1-63 lowercase letters, digits, '.', '_' or '-', starting and ending with a letter or digit (e.g. payments-api)."

func validName(field, name string) error {
	if name == "" {
		return errInvalid(field, "Name is required. "+nameHint)
	}
	if !nameRe.MatchString(name) {
		return errInvalid(field, "\""+name+"\" is not a valid name. "+nameHint)
	}
	return nil
}

var labelKeyRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9.-]*[a-z0-9])?/)?[A-Za-z0-9]([A-Za-z0-9._-]{0,61}[A-Za-z0-9])?$`)

// validLabels checks keys/values and rejects the reserved avalok.io/ prefix.
func validLabels(field string, l model.Labels) error {
	if len(l) > 64 {
		return errInvalid(field, "Use at most 64 labels.")
	}
	for k, v := range l {
		if strings.HasPrefix(k, "avalok.io/") {
			return errInvalid(field, "Label \""+k+"\" uses the reserved prefix avalok.io/; Avalok sets those automatically.")
		}
		if len(k) > 253 || !labelKeyRe.MatchString(k) {
			return errInvalid(field, "Label key \""+k+"\" is invalid. Use letters, digits, '.', '_' or '-', optionally prefixed like team.example.com/.")
		}
		if len(v) > 253 || strings.ContainsAny(v, "\n\r\t") {
			return errInvalid(field, "The value of label \""+k+"\" is too long or contains line breaks.")
		}
	}
	return nil
}

func etag(t time.Time) string { return `W/"` + strconv.FormatInt(t.UnixNano(), 36) + `"` }

// checkIfMatch enforces optimistic concurrency when the client sent If-Match.
func checkIfMatch(r *http.Request, updated time.Time) error {
	if m := r.Header.Get("If-Match"); m != "" && m != "*" && m != etag(updated) {
		return newErr(http.StatusPreconditionFailed, "conflict", "Someone else changed this item since you opened it.").
			withHint("Reload to see the latest version, then apply your change again.")
	}
	return nil
}

// ---- access helpers ----

// sourceFor loads a source the caller can see with at least role need. No access at all is
// reported as 404 so IDs of invisible sources are not revealed.
func (s *Server) sourceFor(ctx context.Context, rc *reqCtx, id string, need model.Role) (*model.Source, error) {
	src, err := s.Store.GetSource(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errNotFound("Source")
		}
		return nil, err
	}
	role := rc.Sub.RoleFor(src.EffectiveLabels)
	if role == "" {
		return nil, errNotFound("Source")
	}
	if model.RoleRank(role) < model.RoleRank(need) {
		return nil, errForbidden(fmt.Sprintf("This needs the %s role on %s; you have %s.", need, src.Name, role)).
			withHint("Ask an administrator to grant your team a higher role on this source.")
	}
	src.Access = role
	return src, nil
}

// effectiveLabels mirrors the store's computation so editor checks can run before a write.
func (s *Server) effectiveLabels(ctx context.Context, src *model.Source) (model.Labels, error) {
	out := model.Labels{}
	reserved := model.Labels{model.LabelKind: string(src.Kind)}
	if src.ID != "" {
		reserved[model.LabelSourceID] = src.ID
	}
	if ns, _ := src.Config["namespace"].(string); ns != "" && src.Kind == model.SourceK8sWorkload {
		reserved[model.LabelNamespace] = ns
	}
	if src.ConnectionID != "" {
		c, err := s.Store.GetConnection(ctx, src.ConnectionID, false)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, errInvalid("connection_id", "That connection does not exist.")
			}
			return nil, err
		}
		out = out.Merge(c.Labels)
		reserved[model.LabelConnection] = c.Name
		reserved[model.LabelConnectionID] = c.ID
	}
	if src.AgentID != "" {
		a, err := s.Store.GetAgent(ctx, src.AgentID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, errInvalid("agent_id", "That agent does not exist.")
			}
			return nil, err
		}
		out = out.Merge(a.Labels)
		reserved[model.LabelAgent] = a.Name
		reserved[model.LabelAgentID] = a.ID
	}
	if src.ServiceID != "" {
		sv, err := s.Store.GetService(ctx, src.ServiceID, store.Visibility{All: true})
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, errInvalid("service_id", "That service does not exist.")
			}
			return nil, err
		}
		out = out.Merge(sv.Labels)
		reserved[model.LabelService] = sv.Name
		reserved[model.LabelServiceID] = sv.ID
	}
	return out.Merge(src.Labels).Merge(reserved), nil
}

// requireEditorOn checks that the caller is an editor on a source shaped like src.
func (s *Server) requireEditorOn(ctx context.Context, rc *reqCtx, src *model.Source) error {
	if rc.admin() {
		return nil
	}
	labels, err := s.effectiveLabels(ctx, src)
	if err != nil {
		return err
	}
	if !rc.Sub.Can(labels, model.RoleEditor) {
		return errForbidden("You need the editor role on sources with these labels.").
			withHint("Pick labels or a service covered by one of your team's editor policies, or ask an administrator.")
	}
	return nil
}

func serviceLabelsFor(sv *model.Service) model.Labels {
	reserved := model.Labels{model.LabelService: sv.Name}
	if sv.ID != "" {
		reserved[model.LabelServiceID] = sv.ID
	}
	return sv.Labels.Merge(reserved)
}

func labelFilters(r *http.Request) ([]string, error) {
	var out []string
	for _, l := range r.URL.Query()["label"] {
		if !strings.Contains(l, "=") && !strings.Contains(l, ":") {
			return nil, errBadRequest("Label filters look like key=value, e.g. label=env=prod.")
		}
		out = append(out, l)
	}
	return out, nil
}

// groupKey checks a label key used to group the catalog.
func groupKey(param, k string) error {
	if k == "" || len(k) > 317 || strings.ContainsAny(k, "=, ") {
		return errInvalid(param, "Group by a label key, e.g. product or env.")
	}
	return nil
}

// serviceFilter reads the catalog filters shared by the list and grouped views.
func (s *Server) serviceFilter(r *http.Request, rc *reqCtx) (store.ServiceFilter, error) {
	q := r.URL.Query()
	labels, err := labelFilters(r)
	if err != nil {
		return store.ServiceFilter{}, err
	}
	f := store.ServiceFilter{Q: q.Get("q"), Labels: labels, Health: q.Get("health"), Origin: q.Get("origin"),
		Sort: q.Get("sort"), Vis: store.VisibleTo(rc.Sub, model.RoleViewer)}
	// group=key=value narrows to one group of the grouped view; group=key= is "no value".
	for _, g := range q["group"] {
		k, v, found := strings.Cut(g, "=")
		if !found {
			return f, errBadRequest("Group filters look like key=value, e.g. group=env=prod.")
		}
		if err := groupKey("group", k); err != nil {
			return f, err
		}
		if k == GroupByProduct {
			if err := s.productGroupFilter(r.Context(), rc, &f, v); err != nil {
				return f, err
			}
			continue
		}
		f.Groups = append(f.Groups, model.GroupFilter{Key: k, Value: v})
	}
	scope, err := s.productScope(r.Context(), q.Get("product"))
	if err != nil {
		return f, err
	}
	if scope != nil {
		f.Product = scope
	}
	return f, nil
}

// productGroupFilter narrows to one product group (by product name); "" is "No product".
func (s *Server) productGroupFilter(ctx context.Context, rc *reqCtx, f *store.ServiceFilter, name string) error {
	if name != "" {
		p, err := s.Store.GetProductByName(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			f.Product = &store.ProductScope{} // unknown product: no members
			return nil
		}
		if err != nil {
			return err
		}
		f.Product = &store.ProductScope{Selectors: model.CompileRules(p.Rules)}
		return nil
	}
	ps, err := s.Store.ListProducts(ctx, store.ProductFilter{Vis: f.Vis, Teams: rc.Sub.Teams})
	if err != nil {
		return err
	}
	all := &store.ProductScope{}
	for _, p := range ps {
		all.Selectors = append(all.Selectors, model.CompileRules(p.Rules)...)
	}
	f.NoProduct = all
	return nil
}

func (s *Server) listServices(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	f, err := s.serviceFilter(r, rc)
	if err != nil {
		return err
	}
	page, err := s.Store.ListServices(r.Context(), f, pageReq(r))
	if err != nil {
		return err
	}
	return ok(w, page)
}

// serviceGroups is the catalog's grouped view: GET /services/groups?by=product&then=env counts
// services per label value (and per second value inside each), from their visible sources.
func (s *Server) serviceGroups(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	f, err := s.serviceFilter(r, rc)
	if err != nil {
		return err
	}
	by, then := r.URL.Query().Get("by"), r.URL.Query().Get("then")
	if err := groupKey("by", by); err != nil {
		return err
	}
	if then != "" {
		if err := groupKey("then", then); err != nil {
			return err
		}
		if then == by {
			return errInvalid("then", "Choose a different label for the second level.")
		}
		if then == GroupByProduct {
			return errInvalid("then", "Product can only be the first level.")
		}
	}
	if by == GroupByProduct {
		groups, err := s.productGroups(r.Context(), rc, f, then)
		if err != nil {
			return err
		}
		return ok(w, map[string]any{"by": by, "then": then, "groups": groups})
	}
	groups, err := s.Store.ServiceGroups(r.Context(), f, by, then)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"by": by, "then": then, "groups": groups})
}

type serviceBody struct {
	Name        *string       `json:"name"`
	DisplayName *string       `json:"display_name"`
	Description *string       `json:"description"`
	Labels      *model.Labels `json:"labels"`
}

func (b *serviceBody) apply(sv *model.Service) error {
	oldName := sv.Name
	if b.Name != nil {
		sv.Name = strings.TrimSpace(*b.Name)
	}
	if b.DisplayName != nil {
		sv.DisplayName = strings.TrimSpace(*b.DisplayName)
	}
	if b.Description != nil {
		sv.Description = strings.TrimSpace(*b.Description)
	}
	if b.Labels != nil {
		sv.Labels = *b.Labels
	}
	if sv.Labels == nil {
		sv.Labels = model.Labels{}
	}
	if sv.ID == "" || sv.Name != oldName {
		if err := validName("name", sv.Name); err != nil {
			return err
		}
	}
	if len(sv.DisplayName) > 200 {
		return errInvalid("display_name", "Keep the display name under 200 characters.")
	}
	if len(sv.Description) > 2000 {
		return errInvalid("description", "Keep the description under 2000 characters.")
	}
	return validLabels("labels", sv.Labels)
}

func (s *Server) createService(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body serviceBody
	if err := decode(r, &body); err != nil {
		return err
	}
	sv := &model.Service{Origin: model.OriginManual}
	if err := body.apply(sv); err != nil {
		return err
	}
	if !rc.admin() && !rc.Sub.Can(serviceLabelsFor(sv), model.RoleEditor) {
		return errForbidden("You need an editor policy matching this service's labels to create it.").
			withHint("Add the labels your team's editor policy matches (for example team=payments), or ask an administrator.")
	}
	if err := s.Store.CreateService(r.Context(), sv); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A service named \""+sv.Name+"\" already exists.")
		}
		return err
	}
	s.audit(r, rc, model.AuditCreate, "service", sv.ID, sv.Name, "success", nil)
	return writeJSON(w, http.StatusCreated, sv)
}

func (s *Server) getService(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	sv, err := s.Store.GetService(r.Context(), r.PathValue("id"), store.VisibleTo(rc.Sub, model.RoleViewer))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Service")
		}
		return err
	}
	w.Header().Set("ETag", etag(sv.UpdatedAt))
	return ok(w, sv)
}

// editableService loads a service and checks the caller may edit it.
func (s *Server) editableService(ctx context.Context, rc *reqCtx, id string) (*model.Service, error) {
	sv, err := s.Store.GetService(ctx, id, store.VisibleTo(rc.Sub, model.RoleViewer))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errNotFound("Service")
		}
		return nil, err
	}
	if !rc.admin() && !rc.Sub.Can(serviceLabelsFor(sv), model.RoleEditor) {
		return nil, errForbidden("You need the editor role on this service to change it.")
	}
	return sv, nil
}

func (s *Server) patchService(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	sv, err := s.editableService(r.Context(), rc, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := checkIfMatch(r, sv.UpdatedAt); err != nil {
		return err
	}
	var body serviceBody
	if err := decode(r, &body); err != nil {
		return err
	}
	oldName := sv.Name
	if sv.Origin == model.OriginDiscovered && body.Name != nil && *body.Name != sv.Name {
		return errInvalid("name", "Discovered services are named by discovery; change the workload's labels instead.")
	}
	if err := body.apply(sv); err != nil {
		return err
	}
	if !rc.admin() && !rc.Sub.Can(serviceLabelsFor(sv), model.RoleEditor) {
		return errForbidden("After this change you would no longer be an editor of the service.").
			withHint("Keep a label your team's editor policy matches.")
	}
	if err := s.Store.UpdateService(r.Context(), sv); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A service named \""+sv.Name+"\" already exists.")
		}
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "service", sv.ID, sv.Name, "success", map[string]any{"previous_name": oldName})
	s.policyChanged() // labels drive access
	w.Header().Set("ETag", etag(sv.UpdatedAt))
	return ok(w, sv)
}

func (s *Server) deleteService(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	sv, err := s.editableService(r.Context(), rc, r.PathValue("id"))
	if err != nil {
		return err
	}
	cascade := r.URL.Query().Get("cascade") == "true"
	if cascade && !rc.admin() {
		return errForbidden("Only administrators can delete a service together with its sources.")
	}
	var srcIDs []string
	if cascade {
		page, err := s.Store.ListSources(r.Context(), store.SourceFilter{ServiceID: sv.ID, Vis: store.Visibility{All: true}}, store.PageReq{Limit: 500})
		if err == nil {
			for _, x := range page.Items {
				srcIDs = append(srcIDs, x.ID)
			}
		}
	}
	if err := s.Store.DeleteService(r.Context(), sv.ID, cascade); err != nil {
		return err
	}
	for _, id := range srcIDs {
		s.Fabric.StopSource(r.Context(), id, "source_deleted")
	}
	s.audit(r, rc, model.AuditDelete, "service", sv.ID, sv.Name, "success", map[string]any{"cascade": cascade})
	s.policyChanged()
	return noContent(w)
}

func (s *Server) labels(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	keys, err := s.Store.LabelValues(r.Context(), store.VisibleTo(rc.Sub, model.RoleViewer))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"keys": keys})
}

// ---- sources ----

func (s *Server) listSources(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	q := r.URL.Query()
	labels, err := labelFilters(r)
	if err != nil {
		return err
	}
	scope, err := s.productScope(r.Context(), q.Get("product"))
	if err != nil {
		return err
	}
	page, err := s.Store.ListSources(r.Context(), store.SourceFilter{Q: q.Get("q"), ServiceID: q.Get("service_id"),
		ConnectionID: q.Get("connection_id"), AgentID: q.Get("agent_id"), Kind: q.Get("kind"), Labels: labels,
		Health: q.Get("health"), Browsable: q.Get("browsable") == "true", Sort: q.Get("sort"),
		Vis: store.VisibleTo(rc.Sub, model.RoleViewer), Product: scope}, pageReq(r))
	if err != nil {
		return err
	}
	for i := range page.Items {
		page.Items[i].Access = rc.Sub.RoleFor(page.Items[i].EffectiveLabels)
	}
	return ok(w, page)
}

type sourceBody struct {
	Name         *string         `json:"name"`
	Kind         *string         `json:"kind"`
	ServiceID    *string         `json:"service_id"`
	ConnectionID *string         `json:"connection_id"`
	AgentID      *string         `json:"agent_id"`
	Config       *map[string]any `json:"config"`
	Labels       *model.Labels   `json:"labels"`
}

// validateSource checks a source against its connector's schema.
func (s *Server) validateSource(ctx context.Context, src *model.Source, checkName bool) error {
	if checkName {
		if err := validName("name", src.Name); err != nil {
			return err
		}
	}
	if err := validLabels("labels", src.Labels); err != nil {
		return err
	}
	known := false
	for _, k := range model.AllSourceKinds {
		if k == src.Kind {
			known = true
		}
	}
	if !known {
		return errInvalid("kind", "Unknown source kind \""+string(src.Kind)+"\".")
	}
	switch {
	case src.ConnectionID != "" && src.AgentID != "":
		return errInvalid("agent_id", "A source reads from either a connection or an agent, not both.")
	case src.ConnectionID == "" && src.AgentID == "":
		return errInvalid("connection_id", "Choose the connection or agent this source reads from.")
	case src.AgentID != "":
		return validateAgentSource(src)
	}
	conn, err := s.Store.GetConnection(ctx, src.ConnectionID, false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errInvalid("connection_id", "That connection does not exist.")
		}
		return err
	}
	f, err := connector.Get(conn.Kind)
	if err != nil {
		return errInvalid("connection_id", "This server build has no connector for "+string(conn.Kind)+".")
	}
	if _, ok := f.Schema().SchemaFor(src.Kind); !ok {
		return errInvalid("kind", fmt.Sprintf("%s connections cannot have %s sources.", f.Schema().DisplayName, src.Kind))
	}
	return f.ValidateSource(src)
}

// validateAgentSource checks the config keys agents need; the agent enforces its own allow-list.
func validateAgentSource(src *model.Source) error {
	need := map[model.SourceKind]string{
		model.SourceFile:       "path",
		model.SourceDocker:     "container",
		model.SourceContainerd: "container",
		model.SourceIIS:        "site",
		model.SourceEventLog:   "channel",
	}
	switch src.Kind {
	case model.SourceK8sWorkload, model.SourceObjectPrefix:
		if connector.ConfigString(src.Config, "namespace") == "" && src.Kind == model.SourceK8sWorkload {
			return connector.Invalid("namespace", "Namespace is required.")
		}
		if src.Kind == model.SourceObjectPrefix {
			return errInvalid("kind", "Object storage sources read through a connection, not an agent.")
		}
	case model.SourceJournald:
	default:
		if key, ok := need[src.Kind]; ok && connector.ConfigString(src.Config, key) == "" {
			return connector.Invalid(key, strings.ToUpper(key[:1])+key[1:]+" is required.")
		}
	}
	return nil
}

func (s *Server) createSource(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body sourceBody
	if err := decode(r, &body); err != nil {
		return err
	}
	src := &model.Source{Origin: model.OriginManual, Config: map[string]any{}, Labels: model.Labels{}}
	set := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	src.Name, src.Kind = set(body.Name), model.SourceKind(set(body.Kind))
	src.ServiceID, src.ConnectionID, src.AgentID = set(body.ServiceID), set(body.ConnectionID), set(body.AgentID)
	if body.Config != nil {
		src.Config = *body.Config
	}
	if body.Labels != nil {
		src.Labels = *body.Labels
	}
	if err := s.validateSource(r.Context(), src, true); err != nil {
		return err
	}
	if err := s.requireEditorOn(r.Context(), rc, src); err != nil {
		return err
	}
	if err := s.Store.CreateSource(r.Context(), src); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A source named \""+src.Name+"\" already exists.")
		}
		return err
	}
	src.Access = rc.Sub.RoleFor(src.EffectiveLabels)
	s.audit(r, rc, model.AuditCreate, "source", src.ID, src.Name, "success", map[string]any{"kind": src.Kind})
	return writeJSON(w, http.StatusCreated, src)
}

func (s *Server) getSource(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleViewer)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", etag(src.UpdatedAt))
	return ok(w, src)
}

func (s *Server) patchSource(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleEditor)
	if err != nil {
		return err
	}
	if err := checkIfMatch(r, src.UpdatedAt); err != nil {
		return err
	}
	var body sourceBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if src.Origin == model.OriginDiscovered {
		if body.Name != nil || body.Kind != nil || body.Config != nil || body.ConnectionID != nil || body.AgentID != nil {
			return errInvalid("", "Discovered sources are managed by discovery: only labels and service can be changed here.").
				withHint("Change the workload's avalok.io annotations in the cluster instead.")
		}
	}
	if body.Kind != nil && model.SourceKind(*body.Kind) != src.Kind {
		return errInvalid("kind", "The kind of a source cannot change; create a new source instead.")
	}
	before := fmt.Sprint(src.Config, src.ConnectionID, src.AgentID)
	oldName := src.Name
	if body.Name != nil {
		src.Name = strings.TrimSpace(*body.Name)
	}
	if body.ServiceID != nil {
		src.ServiceID = strings.TrimSpace(*body.ServiceID)
	}
	if body.ConnectionID != nil {
		src.ConnectionID = strings.TrimSpace(*body.ConnectionID)
	}
	if body.AgentID != nil {
		src.AgentID = strings.TrimSpace(*body.AgentID)
	}
	if body.Config != nil {
		src.Config = *body.Config
	}
	if body.Labels != nil {
		src.Labels = *body.Labels
	}
	if src.Origin == model.OriginDiscovered {
		if err := validLabels("labels", src.Labels); err != nil {
			return err
		}
	} else if err := s.validateSource(r.Context(), src, src.Name != oldName); err != nil {
		return err
	}
	if err := s.requireEditorOn(r.Context(), rc, src); err != nil {
		return err
	}
	if err := s.Store.UpdateSource(r.Context(), src); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A source named \""+src.Name+"\" already exists.")
		}
		return err
	}
	if fmt.Sprint(src.Config, src.ConnectionID, src.AgentID) != before {
		s.Fabric.StopSource(r.Context(), src.ID, "source_changed")
	}
	s.audit(r, rc, model.AuditUpdate, "source", src.ID, src.Name, "success", nil)
	s.policyChanged()
	src.Access = rc.Sub.RoleFor(src.EffectiveLabels)
	w.Header().Set("ETag", etag(src.UpdatedAt))
	return ok(w, src)
}

func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleEditor)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteSource(r.Context(), src.ID); err != nil {
		return err
	}
	s.Fabric.StopSource(r.Context(), src.ID, "source_deleted")
	s.audit(r, rc, model.AuditDelete, "source", src.ID, src.Name, "success", nil)
	return noContent(w)
}

func (s *Server) checkSource(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleViewer)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	now := time.Now()
	var st model.Status
	c, err := hub.ConnectorFor(ctx, s.Store, s.Fabric.AgentTransport(), src)
	if err != nil {
		st = model.Status{Health: model.HealthDown, Message: err.Error()}
	} else {
		st = c.Check(ctx)
		_ = c.Close()
		if st.Health == "" {
			st.Health = model.HealthUnknown
		}
	}
	st.CheckedAt = &now
	if err := s.Store.SetSourceStatus(r.Context(), src.ID, st); err != nil {
		return err
	}
	return ok(w, st)
}

// ---- files ----

// browserFor opens the file browser of a browsable source.
func (s *Server) browserFor(ctx context.Context, src *model.Source) (connector.Browser, func(), error) {
	if !src.Browsable() {
		return nil, nil, errBadRequest("This source has no files to browse; open it in the live tail instead.")
	}
	c, err := hub.ConnectorFor(ctx, s.Store, s.Fabric.AgentTransport(), src)
	if err != nil {
		return nil, nil, errUpstream(err)
	}
	b := c.Browser()
	if b == nil {
		_ = c.Close()
		return nil, nil, newErr(http.StatusBadRequest, "not_supported", "This source does not support browsing files.")
	}
	return b, func() { _ = c.Close() }, nil
}

// upstreamErr maps connector errors from file operations.
func upstreamErr(err error) error {
	var ve *connector.ValidationError
	var ae *apiError
	switch {
	case errors.As(err, &ae), errors.As(err, &ve), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, connector.ErrNotFound):
		return errNotFound("File")
	case errors.Is(err, connector.ErrNotSupported):
		return newErr(http.StatusBadRequest, "not_supported", err.Error())
	}
	return errUpstream(err)
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleViewer)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	b, done, err := s.browserFor(ctx, src)
	if err != nil {
		return err
	}
	defer done()
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	list, err := b.List(ctx, q.Get("path"), q.Get("cursor"), limit)
	if err != nil {
		return upstreamErr(err)
	}
	if list.Entries == nil {
		list.Entries = []connector.FileEntry{}
	}
	return ok(w, list)
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleViewer)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	p := q.Get("path")
	if p == "" {
		return errInvalid("path", "Choose a file to read.")
	}
	offset := int64(-1)
	if v := q.Get("offset"); v != "" {
		if offset, err = strconv.ParseInt(v, 10, 64); err != nil {
			return errInvalid("offset", "Offset must be a byte position, or -1 for the end of the file.")
		}
	}
	lines, _ := strconv.Atoi(q.Get("lines"))
	if lines <= 0 {
		lines = 500
	}
	lines = min(lines, 5000)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	b, done, err := s.browserFor(ctx, src)
	if err != nil {
		return err
	}
	defer done()
	page, err := b.ReadPage(ctx, p, offset, lines)
	if err != nil {
		return upstreamErr(err)
	}
	if page.Lines == nil {
		page.Lines = []string{}
	}
	if offset <= 0 {
		// audit opening a file, not every page scrolled
		s.audit(r, rc, model.AuditFileRead, "source", src.ID, src.Name, "success", map[string]any{"path": p})
	}
	return ok(w, page)
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleOperator)
	if err != nil {
		return err
	}
	p := r.URL.Query().Get("path")
	if p == "" {
		return errInvalid("path", "Choose a file to download.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	b, done, err := s.browserFor(ctx, src)
	if err != nil {
		return err
	}
	defer done()
	rd, size, err := b.Open(ctx, p)
	if err != nil {
		return upstreamErr(err)
	}
	defer rd.Close()
	maxBytes := int64(s.cfg.Limits.MaxDownloadMB) << 20
	if maxBytes > 0 && size > maxBytes {
		return newErr(http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("This file is %d MB; downloads are limited to %d MB.", size>>20, s.cfg.Limits.MaxDownloadMB)).
			withHint("Read it page by page in the viewer, or ask an administrator to raise limits.max_download_mb.")
	}
	s.audit(r, rc, model.AuditFileDownload, "source", src.ID, src.Name, "success", map[string]any{"path": p, "bytes": size})
	name := path.Base(strings.ReplaceAll(p, "\\", "/"))
	if name == "" || name == "." || name == "/" {
		name = "download.log"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	var src2 io.Reader = rd
	if maxBytes > 0 {
		src2 = io.LimitReader(rd, maxBytes)
	}
	_, err = io.Copy(w, src2)
	if err != nil && ctx.Err() == nil {
		s.Log.Warn("download interrupted", "source", src.Name, "path", p, "error", err)
	}
	return nil
}

func (s *Server) searchFiles(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	src, err := s.sourceFor(r.Context(), rc, r.PathValue("id"), model.RoleOperator)
	if err != nil {
		return err
	}
	var req connector.SearchRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Pattern) == "" {
		return errInvalid("pattern", "Enter text to search for.")
	}
	if req.Regex {
		if _, err := regexp.Compile(req.Pattern); err != nil {
			return errInvalid("pattern", "Invalid regular expression: "+err.Error())
		}
	}
	if req.MaxHits <= 0 || req.MaxHits > 5000 {
		req.MaxHits = 1000
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	b, done, err := s.browserFor(ctx, src)
	if err != nil {
		return err
	}
	defer done()
	res, err := b.Search(ctx, req)
	if err != nil {
		return upstreamErr(err)
	}
	if res.Hits == nil {
		res.Hits = []connector.SearchHit{}
	}
	s.audit(r, rc, model.AuditFileSearch, "source", src.ID, src.Name, "success",
		map[string]any{"path": req.Path, "pattern": req.Pattern, "hits": len(res.Hits)})
	return ok(w, res)
}
