package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// Products are named containers of sources picked from anywhere. Who may do what:
//   - administrators create, change (name, labels, rules) and delete products;
//   - everyone else sees the products their access grants cover (auditors: all), and only the
//     sources of those products. Owners also manage viewer access (see access.go).

// GroupByProduct is the pseudo label key that groups the catalog by product.
const GroupByProduct = "avalok.io/product"

var namespaceRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

type productBody struct {
	Name        *string              `json:"name"`
	DisplayName *string              `json:"display_name"`
	Description *string              `json:"description"`
	Labels      *model.Labels        `json:"labels"`
	Rules       *[]model.ProductRule `json:"rules"`
}

func canEditProduct(rc *reqCtx) bool { return rc.admin() }

// decorate sets the caller-specific fields of a product.
func decorate(rc *reqCtx, p *model.Product) {
	if !rc.Sub.AllProducts() {
		p.Access = rc.Sub.ProductLevel(p.ID)
	}
	p.CanEdit = canEditProduct(rc)
	p.CanManageAccess = rc.Sub.OwnsProduct(p.ID)
}

// accessibleProducts is the product filter for the caller.
func accessibleProducts(rc *reqCtx, f store.ProductFilter) store.ProductFilter {
	f.All = rc.Sub.AllProducts()
	for id := range rc.Sub.Products {
		f.IDs = append(f.IDs, id)
	}
	return f
}

func (s *Server) listProducts(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ps, err := s.Store.ListProducts(r.Context(), accessibleProducts(rc, store.ProductFilter{Q: r.URL.Query().Get("q"),
		Vis: store.VisibleTo(rc.Sub, model.RoleRead)}))
	if err != nil {
		return err
	}
	for i := range ps {
		decorate(rc, &ps[i])
		ps[i].Rules = []model.ProductRule{} // the list shows stats; rules come with GET /products/{id}
	}
	return ok(w, map[string]any{"items": ps, "total": len(ps)})
}

// visibleProduct loads a product with stats for the caller; products they can't see are 404.
func (s *Server) visibleProduct(ctx context.Context, rc *reqCtx, id string) (*model.Product, error) {
	if !rc.Sub.CanAccessProduct(id) {
		return nil, errNotFound("Product")
	}
	p, err := s.Store.GetProduct(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errNotFound("Product")
		}
		return nil, err
	}
	if err := s.Store.ProductStats(ctx, p, store.VisibleTo(rc.Sub, model.RoleRead)); err != nil {
		return nil, err
	}
	decorate(rc, p)
	if !rc.admin() {
		// Don't reveal names of services and sources the caller can't see.
		for i := range p.Rules {
			if k := p.Rules[i].Kind; (k == model.RuleService || k == model.RuleSource) && p.Rules[i].Matches == 0 {
				p.Rules[i].TargetName = ""
			}
		}
	}
	return p, nil
}

func (s *Server) getProduct(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	p, err := s.visibleProduct(r.Context(), rc, r.PathValue("id"))
	if err != nil {
		return err
	}
	w.Header().Set("ETag", etag(p.UpdatedAt))
	return ok(w, p)
}

func (s *Server) createProduct(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var body productBody
	if err := decode(r, &body); err != nil {
		return err
	}
	p := &model.Product{Labels: model.Labels{}, Rules: []model.ProductRule{}}
	_, p.CreatedBy = rc.actor() // the creator's email, for display
	if err := s.applyProduct(r.Context(), p, &body); err != nil {
		return err
	}
	if err := s.Store.CreateProduct(r.Context(), p); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A product named \""+p.Name+"\" already exists.")
		}
		return err
	}
	s.audit(r, rc, model.AuditCreate, "product", p.ID, p.Name, "success", map[string]any{"rules": len(p.Rules), "labels": p.Labels})
	s.policyChanged() // grants matching its labels cover it at once
	created, err := s.visibleProduct(r.Context(), rc, p.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, created)
}

func (s *Server) patchProduct(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	p, err := s.visibleProduct(r.Context(), rc, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := checkIfMatch(r, p.UpdatedAt); err != nil {
		return err
	}
	var body productBody
	if err := decode(r, &body); err != nil {
		return err
	}
	oldName, oldLabels := p.Name, p.Labels
	if err := s.applyProduct(r.Context(), p, &body); err != nil {
		return err
	}
	if err := s.Store.UpdateProduct(r.Context(), p); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errInvalid("name", "A product named \""+p.Name+"\" already exists.")
		}
		if errors.Is(err, store.ErrInUse) {
			return errInvalid("rules", "A rule points at something that no longer exists. Reload and try again.")
		}
		return err
	}
	details := map[string]any{"previous_name": oldName, "rules": len(p.Rules)}
	if body.Labels != nil {
		details["previous_labels"], details["labels"] = oldLabels, p.Labels
	}
	s.audit(r, rc, model.AuditUpdate, "product", p.ID, p.Name, "success", details)
	s.policyChanged() // labels decide which grants cover it; rules decide its sources
	updated, err := s.visibleProduct(r.Context(), rc, p.ID)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", etag(updated.UpdatedAt))
	return ok(w, updated)
}

func (s *Server) deleteProduct(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	p, err := s.Store.GetProduct(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Product")
		}
		return err
	}
	if err := s.Store.DeleteProduct(r.Context(), p.ID); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditDelete, "product", p.ID, p.Name, "success", nil)
	s.policyChanged()
	return noContent(w)
}

// previewProduct shows what a set of rules would contain: POST /products/preview {rules}.
func (s *Server) previewProduct(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	var body struct {
		Rules []model.ProductRule `json:"rules"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if len(body.Rules) > store.MaxProductRules {
		return errInvalid("rules", fmt.Sprintf("Use at most %d rules.", store.MaxProductRules))
	}
	for i := range body.Rules {
		if err := s.cleanRule(r.Context(), &body.Rules[i], fmt.Sprintf("rules.%d", i)); err != nil {
			return err
		}
	}
	scope := &store.ProductScope{Selectors: model.CompileRules(body.Rules)}
	page, err := s.Store.ListSources(r.Context(), store.SourceFilter{Vis: store.Visibility{All: true}, Product: scope, Sort: "service"},
		store.PageReq{Limit: 20})
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"count": page.Total, "sample": page.Items})
}

// applyProduct validates body onto p (admins only: the routes enforce it).
func (s *Server) applyProduct(ctx context.Context, p *model.Product, b *productBody) error {
	if b.Name != nil {
		p.Name = strings.TrimSpace(*b.Name)
	}
	if p.ID == "" || b.Name != nil {
		if err := validName("name", p.Name); err != nil {
			return err
		}
	}
	if b.DisplayName != nil {
		p.DisplayName = strings.TrimSpace(*b.DisplayName)
	}
	if b.Description != nil {
		p.Description = strings.TrimSpace(*b.Description)
	}
	if len(p.DisplayName) > 200 {
		return errInvalid("display_name", "Keep the display name under 200 characters.")
	}
	if len(p.Description) > 2000 {
		return errInvalid("description", "Keep the description under 2000 characters.")
	}
	if b.Labels != nil {
		p.Labels = *b.Labels
		if p.Labels == nil {
			p.Labels = model.Labels{}
		}
		if err := validLabels("labels", p.Labels); err != nil {
			return err
		}
	}
	if b.Rules != nil {
		rules, err := s.validateRules(ctx, *b.Rules)
		if err != nil {
			return err
		}
		p.Rules = rules
	}
	return nil
}

// validateRules cleans rules and drops duplicates.
func (s *Server) validateRules(ctx context.Context, in []model.ProductRule) ([]model.ProductRule, error) {
	if len(in) > store.MaxProductRules {
		return nil, errInvalid("rules", fmt.Sprintf("Use at most %d rules per product.", store.MaxProductRules))
	}
	seen := map[string]bool{}
	out := make([]model.ProductRule, 0, len(in))
	for i := range in {
		r := in[i]
		if err := s.cleanRule(ctx, &r, fmt.Sprintf("rules.%d", i)); err != nil {
			return nil, err
		}
		if key := r.Key(); !seen[key] {
			seen[key] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// cleanRule checks a rule's fields for its kind and that what it points at exists.
func (s *Server) cleanRule(ctx context.Context, r *model.ProductRule, field string) error {
	r.Note = strings.TrimSpace(r.Note)
	if len(r.Note) > 200 {
		return errInvalid(field+".note", "Keep the note under 200 characters.")
	}
	r.TargetName, r.Matches = "", 0
	keep := model.ProductRule{ID: r.ID, Kind: r.Kind, Note: r.Note}
	switch r.Kind {
	case model.RuleNamespace:
		r.Namespace = strings.TrimSpace(r.Namespace)
		if !namespaceRe.MatchString(r.Namespace) {
			return errInvalid(field+".namespace", "Enter a Kubernetes namespace, e.g. payments-prod.")
		}
		if (r.ConnectionID == "") == (r.AgentID == "") {
			return errInvalid(field, "Pick the cluster: a connection or an in-cluster agent.")
		}
		keep.Namespace, keep.ConnectionID, keep.AgentID = r.Namespace, r.ConnectionID, r.AgentID
		if err := s.ruleTargetExists(ctx, field, r.ConnectionID, r.AgentID, "", ""); err != nil {
			return err
		}
	case model.RuleConnection:
		keep.ConnectionID = r.ConnectionID
		if err := s.ruleTargetExists(ctx, field, r.ConnectionID, "", "", ""); err != nil {
			return err
		}
	case model.RuleAgent:
		keep.AgentID = r.AgentID
		if err := s.ruleTargetExists(ctx, field, "", r.AgentID, "", ""); err != nil {
			return err
		}
	case model.RuleService:
		keep.ServiceID = r.ServiceID
		if err := s.ruleTargetExists(ctx, field, "", "", r.ServiceID, ""); err != nil {
			return err
		}
	case model.RuleSource:
		keep.SourceID = r.SourceID
		if err := s.ruleTargetExists(ctx, field, "", "", "", r.SourceID); err != nil {
			return err
		}
	case model.RuleLabels:
		if r.Selector == nil || (len(r.Selector.MatchLabels) == 0 && len(r.Selector.MatchExpressions) == 0) {
			return errInvalid(field+".selector", "Add at least one label condition; an empty rule would match every source.")
		}
		if err := authz.ValidateSelector(*r.Selector); err != nil {
			return errInvalid(field+".selector", err.Error())
		}
		sel := *r.Selector
		keep.Selector = &sel
	default:
		return errInvalid(field+".kind", "Rule kind must be namespace, connection, agent, service, source or labels.")
	}
	*r = keep
	return nil
}

func (s *Server) ruleTargetExists(ctx context.Context, field, connID, agentID, serviceID, sourceID string) error {
	var err error
	what := ""
	switch {
	case connID != "":
		what = "connection"
		_, err = s.Store.GetConnection(ctx, connID, false)
	case agentID != "":
		what = "agent"
		_, err = s.Store.GetAgent(ctx, agentID)
	case serviceID != "":
		what = "service"
		_, err = s.Store.GetService(ctx, serviceID, store.Visibility{All: true})
	case sourceID != "":
		what = "source"
		_, err = s.Store.GetSource(ctx, sourceID)
	default:
		return errInvalid(field, "Pick what this rule adds.")
	}
	if errors.Is(err, store.ErrNotFound) {
		return errInvalid(field, "That "+what+" no longer exists.")
	}
	return err
}

// productScope resolves ?product=<id> to the product's compiled rules (nil when absent).
func (s *Server) productScope(ctx context.Context, rc *reqCtx, id string) (*store.ProductScope, error) {
	if id == "" {
		return nil, nil
	}
	if !rc.Sub.CanAccessProduct(id) {
		return &store.ProductScope{}, nil // like an unknown product: no members
	}
	sels, err := s.Store.ProductSelectors(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	return &store.ProductScope{Selectors: sels[id]}, nil
}

// productGroups is the catalog grouped by product: one group per product the caller can see
// with the services (after filters) that have a visible source in it, plus "No product".
func (s *Server) productGroups(ctx context.Context, rc *reqCtx, f store.ServiceFilter, then string) ([]model.ServiceGroup, error) {
	ps, err := s.Store.ListProducts(ctx, accessibleProducts(rc, store.ProductFilter{Vis: f.Vis}))
	if err != nil {
		return nil, err
	}
	out := []model.ServiceGroup{}
	all := &store.ProductScope{}
	for i := range ps {
		p := &ps[i]
		sels := model.CompileRules(p.Rules)
		all.Selectors = append(all.Selectors, sels...)
		if p.Stats.Sources == 0 {
			continue
		}
		g, err := s.groupIn(ctx, f, &store.ProductScope{Selectors: sels}, nil, p.Name, then)
		if err != nil {
			return nil, err
		}
		if g.Count > 0 {
			out = append(out, g)
		}
	}
	none, err := s.groupIn(ctx, f, nil, all, "", then)
	if err != nil {
		return nil, err
	}
	if none.Count > 0 {
		out = append(out, none)
	}
	return out, nil
}

func (s *Server) groupIn(ctx context.Context, f store.ServiceFilter, in, notIn *store.ProductScope, value, then string) (model.ServiceGroup, error) {
	f.Product, f.NoProduct = in, notIn
	page, err := s.Store.ListServices(ctx, f, store.PageReq{Limit: 1})
	if err != nil {
		return model.ServiceGroup{}, err
	}
	g := model.ServiceGroup{Value: value, Count: page.Total}
	if then != "" && g.Count > 0 {
		children, err := s.Store.ServiceGroups(ctx, f, then, "")
		if err != nil {
			return g, err
		}
		g.Children = children
	}
	return g, nil
}
