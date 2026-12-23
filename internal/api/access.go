package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// Access grants give teams and users a level (owner or viewer) on the products they match.
// Who may do what:
//   - admins create, change and delete any grant;
//   - auditors read every grant;
//   - owners create viewer grants. Such a grant is bounded by its creator: it only ever covers
//     products the creator owns at the time of each check. Owners change and delete only the
//     grants they created.

const maxGrantPeople = 1000

type grantBody struct {
	Level      model.AccessLevel `json:"level"`
	Scope      model.GrantScope  `json:"scope"`
	Selector   *model.Selector   `json:"selector"`
	ProductIDs []string          `json:"product_ids"`
	TeamIDs    []string          `json:"team_ids"`
	UserIDs    []string          `json:"user_ids"`
	ExpiresAt  *time.Time        `json:"expires_at"`
	Note       string            `json:"note"`
}

// grantView is a grant with what it resolves to, for display.
type grantView struct {
	model.AccessGrant
	Products []productRef    `json:"products"`
	Teams    []teamRef       `json:"teams"`
	Users    []model.UserRef `json:"users"`
	// CanChange: the caller may change or delete this grant.
	CanChange bool `json:"can_change"`
}

type productRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type teamRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// teamRefs resolves team ids to names (unknown ids are skipped).
func (s *Server) teamRefs(ctx context.Context, ids []string) []teamRef {
	out := []teamRef{}
	if len(ids) == 0 {
		return out
	}
	teams, err := s.Store.ListTeams(ctx)
	if err != nil {
		s.Log.Warn("list teams", "error", err)
		return out
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, t := range teams {
		if want[t.ID] {
			out = append(out, teamRef{ID: t.ID, Name: t.Name})
		}
	}
	return out
}

// productNames maps every product id to its title.
func (s *Server) productNames(ctx context.Context) (map[string]string, error) {
	return s.Store.ProductTitles(ctx)
}

// canChangeGrant: admins change any grant, owners the grants they created.
func canChangeGrant(rc *reqCtx, g *model.AccessGrant) bool {
	if rc.admin() {
		return true
	}
	return g.BoundedBy != "" && g.BoundedBy == rc.Sub.UserID && rc.Sub.OwnsAny()
}

func (s *Server) viewGrant(ctx context.Context, rc *reqCtx, g *model.AccessGrant, names map[string]string) (*grantView, error) {
	ids, err := s.Store.MatchingProducts(ctx, g)
	if err != nil {
		return nil, err
	}
	v := &grantView{AccessGrant: *g, Products: make([]productRef, 0, len(ids)), CanChange: canChangeGrant(rc, g)}
	for _, id := range ids {
		v.Products = append(v.Products, productRef{ID: id, Name: names[id]})
	}
	v.Teams = s.teamRefs(ctx, g.TeamIDs)
	if v.Users, err = s.Store.UserRefs(ctx, g.UserIDs); err != nil {
		return nil, err
	}
	if v.Users == nil {
		v.Users = []model.UserRef{}
	}
	return v, nil
}

// listAccessGrants: GET /access-grants[?product=<id>]. Every grant (admins and auditors).
func (s *Server) listAccessGrants(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	grants, err := s.Store.ListAccessGrants(ctx)
	if err != nil {
		return err
	}
	names, err := s.productNames(ctx)
	if err != nil {
		return err
	}
	product := r.URL.Query().Get("product")
	out := []*grantView{}
	for i := range grants {
		v, err := s.viewGrant(ctx, rc, &grants[i], names)
		if err != nil {
			return err
		}
		if product != "" && !hasProduct(v.Products, product) {
			continue
		}
		out = append(out, v)
	}
	return ok(w, map[string]any{"items": out, "total": len(out)})
}

func hasProduct(list []productRef, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

// cleanGrant validates b into g for the caller. g.BoundedBy must already be set.
func (s *Server) cleanGrant(ctx context.Context, rc *reqCtx, b *grantBody, g *model.AccessGrant) error {
	admin := rc.admin()
	switch b.Level {
	case model.LevelViewer:
	case model.LevelOwner:
		if !admin {
			return errForbidden("Only administrators can make someone an owner.")
		}
	default:
		return errInvalid("level", "Level must be owner or viewer.")
	}
	g.Level = b.Level
	g.Scope, g.Selector, g.ProductIDs = b.Scope, nil, []string{}
	switch b.Scope {
	case model.ScopeAll:
	case model.ScopeSelector:
		if b.Selector == nil || (len(b.Selector.MatchLabels) == 0 && len(b.Selector.MatchExpressions) == 0) {
			return errInvalid("selector", "Add at least one label condition, or choose all products.")
		}
		if err := authz.ValidateSelector(*b.Selector); err != nil {
			return errInvalid("selector", err.Error())
		}
		sel := *b.Selector
		g.Selector = &sel
	case model.ScopeProducts:
		ids, err := s.cleanProductIDs(ctx, rc, b.ProductIDs)
		if err != nil {
			return err
		}
		g.ProductIDs = ids
	default:
		return errInvalid("scope", "Scope must be selector, products or all.")
	}
	teams, err := s.cleanTeamIDs(ctx, b.TeamIDs)
	if err != nil {
		return err
	}
	users, err := s.cleanUserIDs(ctx, b.UserIDs)
	if err != nil {
		return err
	}
	if len(teams) == 0 && len(users) == 0 {
		return errInvalid("team_ids", "Pick at least one team or person.")
	}
	g.TeamIDs, g.UserIDs = teams, users
	if b.ExpiresAt != nil && !b.ExpiresAt.After(time.Now()) {
		return errInvalid("expires_at", "Pick an expiry date in the future.")
	}
	g.ExpiresAt = b.ExpiresAt
	g.Note = strings.TrimSpace(b.Note)
	if len(g.Note) > 500 {
		return errInvalid("note", "Keep the note under 500 characters.")
	}
	matched, err := s.Store.MatchingProducts(ctx, g)
	if err != nil {
		return err
	}
	if len(matched) == 0 && !admin {
		return errInvalid("scope", "This covers none of the products you own.").
			withHint("Owners can only give access to the products they own.")
	}
	return nil
}

func (s *Server) cleanProductIDs(ctx context.Context, rc *reqCtx, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errInvalid("product_ids", "Pick at least one product.")
	}
	names, err := s.productNames(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, ok := names[id]; !ok {
			return nil, errInvalid("product_ids", "One of the products no longer exists. Reload and pick again.")
		}
		if !rc.Sub.OwnsProduct(id) {
			return nil, errForbidden("You can only give access to products you own: " + names[id] + " isn't one of them.")
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Server) cleanTeamIDs(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	teams, err := s.Store.ListTeams(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, t := range teams {
		known[t.ID] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !known[id] {
			return nil, errInvalid("team_ids", "One of the teams no longer exists. Reload and pick again.")
		}
		out = append(out, id)
	}
	return out, nil
}

func (s *Server) cleanUserIDs(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) > maxGrantPeople {
		return nil, errInvalid("user_ids", "Pick at most 1000 people; use a team for more.")
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	refs, err := s.Store.UserRefs(ctx, ids)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, r := range refs {
		known[r.ID] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !known[id] {
			return nil, errInvalid("user_ids", "One of the people no longer exists. Reload and pick again.")
		}
		out = append(out, id)
	}
	return out, nil
}

// requireGrantMaker: admins, and owners of at least one product.
func requireGrantMaker(rc *reqCtx) error {
	if rc.admin() || rc.Sub.OwnsAny() {
		return nil
	}
	return errForbidden("Only administrators and product owners can give access.")
}

func (s *Server) createAccessGrant(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := requireGrantMaker(rc); err != nil {
		return err
	}
	var b grantBody
	if err := decode(r, &b); err != nil {
		return err
	}
	g := &model.AccessGrant{}
	if !rc.admin() {
		g.BoundedBy = rc.Sub.UserID
	}
	if err := s.cleanGrant(r.Context(), rc, &b, g); err != nil {
		return err
	}
	_, g.CreatedBy = rc.actor()
	if err := s.Store.CreateAccessGrant(r.Context(), g); err != nil {
		return err
	}
	s.audit(r, rc, model.AuditCreate, "access_grant", g.ID, "", "success", grantAudit(g))
	s.policyChanged()
	return s.writeGrant(w, r, rc, g, http.StatusCreated)
}

func (s *Server) changeableGrant(ctx context.Context, rc *reqCtx, id string) (*model.AccessGrant, error) {
	g, err := s.Store.GetAccessGrant(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errNotFound("Access grant")
		}
		return nil, err
	}
	if !canChangeGrant(rc, g) {
		if rc.Sub.Has(authz.PermAccessRead) {
			return nil, errForbidden("Only administrators and the owner who created it can change this grant.")
		}
		return nil, errNotFound("Access grant")
	}
	return g, nil
}

func (s *Server) putAccessGrant(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	g, err := s.changeableGrant(r.Context(), rc, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := checkIfMatch(r, g.UpdatedAt); err != nil {
		return err
	}
	var b grantBody
	if err := decode(r, &b); err != nil {
		return err
	}
	if err := s.cleanGrant(r.Context(), rc, &b, g); err != nil {
		return err
	}
	if err := s.Store.UpdateAccessGrant(r.Context(), g); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Access grant")
		}
		return err
	}
	s.audit(r, rc, model.AuditUpdate, "access_grant", g.ID, "", "success", grantAudit(g))
	s.policyChanged()
	return s.writeGrant(w, r, rc, g, http.StatusOK)
}

func (s *Server) deleteAccessGrant(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	g, err := s.changeableGrant(r.Context(), rc, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.Store.DeleteAccessGrant(r.Context(), g.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	s.audit(r, rc, model.AuditDelete, "access_grant", g.ID, "", "success", grantAudit(g))
	s.policyChanged()
	return noContent(w)
}

// previewAccessGrant: POST /access-grants/preview, the products a draft grant would cover.
func (s *Server) previewAccessGrant(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if !rc.Sub.Has(authz.PermAccessRead) {
		if err := requireGrantMaker(rc); err != nil {
			return err
		}
	}
	var b grantBody
	if err := decode(r, &b); err != nil {
		return err
	}
	g := &model.AccessGrant{Scope: b.Scope, Selector: b.Selector, ProductIDs: b.ProductIDs}
	if !rc.admin() && !rc.Sub.Has(authz.PermAccessRead) {
		g.BoundedBy = rc.Sub.UserID
	}
	if g.Scope == model.ScopeSelector && g.Selector != nil {
		if err := authz.ValidateSelector(*g.Selector); err != nil {
			return errInvalid("selector", err.Error())
		}
	}
	ids, err := s.Store.MatchingProducts(r.Context(), g)
	if err != nil {
		return err
	}
	names, err := s.productNames(r.Context())
	if err != nil {
		return err
	}
	out := make([]productRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, productRef{ID: id, Name: names[id]})
	}
	return ok(w, map[string]any{"products": out, "count": len(out)})
}

func (s *Server) writeGrant(w http.ResponseWriter, r *http.Request, rc *reqCtx, g *model.AccessGrant, status int) error {
	names, err := s.productNames(r.Context())
	if err != nil {
		return err
	}
	v, err := s.viewGrant(r.Context(), rc, g, names)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", etag(g.UpdatedAt))
	return writeJSON(w, status, v)
}

func grantAudit(g *model.AccessGrant) map[string]any {
	d := map[string]any{"level": g.Level, "scope": g.Scope, "teams": g.TeamIDs, "users": g.UserIDs}
	switch g.Scope {
	case model.ScopeSelector:
		d["selector"] = g.Selector
	case model.ScopeProducts:
		d["products"] = g.ProductIDs
	}
	if g.ExpiresAt != nil {
		d["expires_at"] = g.ExpiresAt
	}
	if g.BoundedBy != "" {
		d["bounded_by"] = g.BoundedBy
	}
	return d
}

// productAccess: GET /products/{id}/access, who can access a product and through which grant.
// Admins, auditors and the product's owners.
func (s *Server) productAccess(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ctx := r.Context()
	id := r.PathValue("id")
	if !rc.Sub.Has(authz.PermAccessRead) && !rc.Sub.OwnsProduct(id) {
		if rc.Sub.CanAccessProduct(id) {
			return errForbidden("Only administrators and the product's owners can see who has access.")
		}
		return errNotFound("Product")
	}
	entries, err := s.Store.ProductAccess(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("Product")
		}
		return err
	}
	type entryView struct {
		store.ProductAccessEntry
		Teams     []teamRef       `json:"teams"`
		Users     []model.UserRef `json:"users"`
		CanChange bool            `json:"can_change"`
	}
	out := make([]entryView, 0, len(entries))
	for _, e := range entries {
		users, err := s.Store.UserRefs(ctx, e.UserIDs)
		if err != nil {
			return err
		}
		if users == nil {
			users = []model.UserRef{}
		}
		out = append(out, entryView{ProductAccessEntry: e, Teams: s.teamRefs(ctx, e.TeamIDs), Users: users,
			CanChange: canChangeGrant(rc, e.Grant)})
	}
	return ok(w, map[string]any{"items": out})
}
