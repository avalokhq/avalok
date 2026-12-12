package importv1

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// connPlan is one v2 connection to create, merged from every v1 target/service that reaches
// the same endpoint with the same identity.
type connPlan struct {
	key        string
	conn       *model.Connection
	action     string
	message    string
	existingID string // set when a connection with this name already exists (or was created)
	// existingSources holds the names of sources already on the existing connection.
	existingSources map[string]bool
}

type svcPlan struct {
	svc        *model.Service
	action     string
	message    string
	existingID string
}

type srcPlan struct {
	src     *model.Source
	conn    *connPlan
	svc     *svcPlan // nil when the source has no service
	action  string
	message string
}

// planner accumulates the mapping of all input files.
type planner struct {
	conns     []*connPlan
	connByKey map[string]*connPlan
	connNames nameSet

	svcs      []*svcPlan
	svcByName map[string]*svcPlan

	srcs     []*srcPlan
	srcNames map[*connPlan]nameSet

	// failed are v1 objects that cannot be represented in v2.
	failed []Item

	credentials map[string]v1Credential
	resources   map[string]v1Resource

	warnings []string
	warned   map[string]bool
}

func newPlanner() *planner {
	return &planner{
		connByKey:   map[string]*connPlan{},
		connNames:   nameSet{},
		svcByName:   map[string]*svcPlan{},
		srcNames:    map[*connPlan]nameSet{},
		credentials: map[string]v1Credential{},
		resources:   map[string]v1Resource{},
		warnings:    []string{},
		warned:      map[string]bool{},
	}
}

// warn records a warning once.
func (p *planner) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !p.warned[msg] {
		p.warned[msg] = true
		p.warnings = append(p.warnings, msg)
	}
}

func (p *planner) fail(typ, name, msg string) {
	p.failed = append(p.failed, Item{Type: typ, Name: name, Action: ActionError, Message: msg})
}

// addDocuments plans every document. Credentials and resources are collected first because
// workspaces in any file may reference them.
func (p *planner) addDocuments(docs []*document) {
	for _, d := range docs {
		for _, c := range d.Credentials {
			p.credentials[c.Name] = c
		}
		for _, r := range d.Resources {
			p.resources[r.Name] = r
		}
	}
	for _, d := range docs {
		for i := range d.Workspaces {
			p.addWorkspace(&d.Workspaces[i])
		}
	}
}

// ensureConn returns the planned connection for key, creating it with build() on first use.
// Later callers get the same plan; merge() lets them add secrets or flags they know about.
func (p *planner) ensureConn(key, preferredName string, build func() *model.Connection) *connPlan {
	if cp, ok := p.connByKey[key]; ok {
		return cp
	}
	c := build()
	c.Name = p.connNames.unique(sanitizeName(preferredName, string(c.Kind)))
	if c.Labels == nil {
		c.Labels = model.Labels{}
	}
	if c.Config == nil {
		c.Config = map[string]any{}
	}
	if c.Secret == nil {
		c.Secret = map[string]string{}
	}
	cp := &connPlan{key: key, conn: c, action: ActionCreate}
	p.connByKey[key] = cp
	p.conns = append(p.conns, cp)
	return cp
}

// ensureService returns the planned service for a v1 service, merging services with the same
// name across workspaces (a v2 service is a logical application, not per-workspace).
func (p *planner) ensureService(ws *v1Workspace, s *v1Service) *svcPlan {
	name := sanitizeName(s.Name, "service")
	if sp, ok := p.svcByName[name]; ok {
		return sp
	}
	sv := &model.Service{
		Name:        name,
		DisplayName: firstNonEmpty(s.FriendlyName, nameIfChanged(s.Name, name)),
		Description: s.Description,
		Labels:      model.Labels{},
		Origin:      model.OriginImported,
	}
	if ws.Name != "" {
		sv.Labels["workspace"] = ws.Name
	}
	sp := &svcPlan{svc: sv, action: ActionCreate}
	p.svcByName[name] = sp
	p.svcs = append(p.svcs, sp)
	return sp
}

// nameIfChanged keeps the original v1 name as display name when sanitising changed it.
func nameIfChanged(orig, sanitized string) string {
	if orig != sanitized {
		return orig
	}
	return ""
}

// addSource plans a source on cp. Names are unique per connection; a clash (the same service
// on the same host in two environments) gets the environment appended.
func (p *planner) addSource(cp *connPlan, sp *svcPlan, kind model.SourceKind, baseName, env string, cfg map[string]any, labels model.Labels) {
	names := p.srcNames[cp]
	if names == nil {
		names = nameSet{}
		p.srcNames[cp] = names
	}
	name := sanitizeName(baseName, string(kind))
	if names[name] && env != "" {
		name = sanitizeName(name+"-"+env, name)
	}
	name = names.unique(name)
	src := &model.Source{
		Name:   name,
		Kind:   kind,
		Config: cfg,
		Labels: labels,
		Origin: model.OriginImported,
	}
	p.srcs = append(p.srcs, &srcPlan{src: src, conn: cp, svc: sp, action: ActionCreate})
}

// resolveExisting marks objects whose names already exist as skipped.
func (p *planner) resolveExisting(ctx context.Context, st *store.Store) error {
	if st == nil {
		return nil
	}
	existing := map[string]model.Connection{}
	cursor := ""
	for {
		page, err := st.ListConnections(ctx, "", store.PageReq{Limit: 500, Cursor: cursor})
		if err != nil {
			return err
		}
		for _, c := range page.Items {
			existing[c.Name] = c
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	for _, cp := range p.conns {
		c, ok := existing[cp.conn.Name]
		if !ok {
			continue
		}
		if c.Kind != cp.conn.Kind {
			cp.action = ActionError
			cp.message = fmt.Sprintf("a %s connection with this name already exists; rename it and import again", c.Kind)
			continue
		}
		cp.action = ActionSkip
		cp.message = "already exists"
		cp.existingID = c.ID
		names, err := sourceNames(ctx, st, c.ID)
		if err != nil {
			return err
		}
		cp.existingSources = names
	}

	for _, sp := range p.svcs {
		sv, err := st.GetServiceByName(ctx, sp.svc.Name)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		sp.action = ActionSkip
		sp.message = "already exists"
		sp.existingID = sv.ID
	}

	for _, s := range p.srcs {
		switch {
		case s.conn.action == ActionError:
			s.action = ActionError
			s.message = "connection " + s.conn.conn.Name + " cannot be imported"
		case s.conn.existingSources[s.src.Name]:
			s.action = ActionSkip
			s.message = "already exists"
		}
	}
	return nil
}

// sourceNames lists the source names on a connection.
func sourceNames(ctx context.Context, st *store.Store, connID string) (map[string]bool, error) {
	names := map[string]bool{}
	cursor := ""
	for {
		page, err := st.ListSources(ctx, store.SourceFilter{ConnectionID: connID, Vis: store.Visibility{All: true}},
			store.PageReq{Limit: 500, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, s := range page.Items {
			names[s.Name] = true
		}
		if page.NextCursor == "" {
			return names, nil
		}
		cursor = page.NextCursor
	}
}

// apply writes the plan: connections, then services, then sources. Failures are recorded on
// the item and do not stop the import; dependants of a failed object fail too.
func (p *planner) apply(ctx context.Context, st *store.Store) {
	for _, cp := range p.conns {
		if cp.action != ActionCreate {
			continue
		}
		if err := st.CreateConnection(ctx, cp.conn); err != nil {
			cp.action, cp.message = ActionError, errMessage(err)
			continue
		}
		cp.existingID = cp.conn.ID
	}
	for _, sp := range p.svcs {
		if sp.action != ActionCreate {
			continue
		}
		if err := st.CreateService(ctx, sp.svc); err != nil {
			if isConflict(err) {
				if sv, gerr := st.GetServiceByName(ctx, sp.svc.Name); gerr == nil {
					sp.action, sp.message, sp.existingID = ActionSkip, "already exists", sv.ID
					continue
				}
			}
			sp.action, sp.message = ActionError, errMessage(err)
			continue
		}
		sp.existingID = sp.svc.ID
	}
	for _, s := range p.srcs {
		if s.action != ActionCreate {
			continue
		}
		if s.conn.existingID == "" {
			s.action, s.message = ActionError, "connection "+s.conn.conn.Name+" was not created"
			continue
		}
		s.src.ConnectionID = s.conn.existingID
		if s.svc != nil {
			if s.svc.existingID == "" {
				s.message = "created without a service because service " + s.svc.svc.Name + " failed"
			}
			s.src.ServiceID = s.svc.existingID
		}
		if err := st.CreateSource(ctx, s.src); err != nil {
			s.action, s.message = ActionError, errMessage(err)
		}
	}
}

func errMessage(err error) string {
	if isConflict(err) {
		return "already exists"
	}
	return err.Error()
}

// result builds the API result from the plan.
func (p *planner) result(applied bool) *Result {
	r := &Result{Applied: applied, Items: []Item{}, Warnings: p.warnings}
	count := func(action string, n *int) {
		switch action {
		case ActionCreate:
			*n++
		case ActionSkip:
			r.Skipped++
		}
	}
	for _, cp := range p.conns {
		count(cp.action, &r.Connections)
		r.Items = append(r.Items, Item{Type: "connection", Name: cp.conn.Name, Action: cp.action, Message: cp.message})
	}
	sort.SliceStable(p.svcs, func(i, j int) bool { return p.svcs[i].svc.Name < p.svcs[j].svc.Name })
	for _, sp := range p.svcs {
		count(sp.action, &r.Services)
		r.Items = append(r.Items, Item{Type: "service", Name: sp.svc.Name, Action: sp.action, Message: sp.message})
	}
	for _, s := range p.srcs {
		count(s.action, &r.Sources)
		r.Items = append(r.Items, Item{Type: "source", Name: s.conn.conn.Name + "/" + s.src.Name, Action: s.action, Message: s.message})
	}
	r.Items = append(r.Items, p.failed...)
	return r
}
