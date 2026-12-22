package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/secrets"
)

// freshDB creates a throwaway database next to AVALOK_TEST_DATABASE_URL and returns its URL.
func freshDB(t *testing.T) string {
	t.Helper()
	base := os.Getenv("AVALOK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("AVALOK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "avalok_test_" + hex.EncodeToString(b)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err == nil {
			_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			_ = c.Close(context.Background())
		}
	})
	u, _ := url.Parse(base)
	u.Path = "/" + name
	return u.String()
}

func openTest(t *testing.T, dbURL string) *Store {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(key), nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), Options{URL: dbURL, Wait: 30 * time.Second, Box: box})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// The 00003 migration turns admins into the Admin role, keeps product-owner-team members able
// to edit (Product Owner) and moves SSO logins to user_identities.
func TestMigrateRolesPostgres(t *testing.T) {
	s := openTest(t, freshDB(t))
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(s.pool)
	defer db.Close()
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpToContext(ctx, db, "migrations", 2); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, provider, provider_kind, subject, is_admin, admin_from_idp) VALUES
			('u_admin','a@x','oidc','oidc','sub-a',true,true),
			('u_owner','o@x','oidc','oidc','sub-o',false,false),
			('u_member','m@x','oidc','oidc','sub-m',false,false),
			('u_local','admin@local','local','local','admin',true,false)`,
		`INSERT INTO users (id, email, provider, provider_kind, subject, groups) VALUES
			('u_oncall','c@x','oidc','oidc','sub-c','{oncall}'),
			('u_dev','d@x','oidc','oidc','sub-d','{devs}')`,
		`INSERT INTO teams (id, name, members) VALUES ('t1','owners','{u_owner}')`,
		`INSERT INTO teams (id, name, idp_groups) VALUES ('t2','oncall','{oncall}'), ('t3','devs','{devs}')`,
		`INSERT INTO access_policies (id, team_id, role, selector) VALUES
			('pol1','t2','operator','{}'), ('pol2','t3','viewer','{}')`,
		`INSERT INTO products (id, name, owner_teams) VALUES ('p1','shop','{t1}')`,
	} {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]model.GlobalRole{"u_admin": model.GlobalAdmin, "u_owner": model.GlobalProductOwner,
		"u_member": model.GlobalObserver, "u_local": model.GlobalAdmin,
		// operator through an IdP group: keeps it as a Product Owner; viewer-only stays Observer
		"u_oncall": model.GlobalProductOwner, "u_dev": model.GlobalObserver}
	for id, role := range want {
		u, err := s.GetUser(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if u.Role != role || u.IsAdmin != (role == model.GlobalAdmin) {
			t.Errorf("%s: role %s (admin %v), want %s", id, u.Role, u.IsAdmin, role)
		}
	}
	if u, _ := s.GetUser(ctx, "u_admin"); !u.RoleFromIdP {
		t.Error("admin_from_idp must carry over to role_from_idp")
	}
	ids, err := s.ListIdentities(ctx, "u_member")
	if err != nil || len(ids) != 1 || ids[0].Provider != "oidc" {
		t.Fatalf("identities = %+v, %v", ids, err)
	}
	if ids, _ := s.ListIdentities(ctx, "u_local"); len(ids) != 0 {
		t.Fatal("local accounts have no SSO identity")
	}
	// The migration rolls back cleanly too.
	if err := goose.DownToContext(ctx, db, "migrations", 2); err != nil {
		t.Fatal(err)
	}
	var isAdmin bool
	if err := s.pool.QueryRow(ctx, "SELECT is_admin FROM users WHERE id='u_admin'").Scan(&isAdmin); err != nil || !isAdmin {
		t.Fatalf("down migration lost admins: %v %v", isAdmin, err)
	}
}

func TestLocalUsersPostgres(t *testing.T) {
	s := openTest(t, freshDB(t))
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// Local users: create, find by username or email, uniqueness.
	jo, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "jo", Email: "Jo@Example.com", Name: "Jo", Role: model.GlobalObserver})
	must(err)
	if !jo.Pending || jo.HasPassword || jo.Username != "jo" {
		t.Fatalf("invited user state = %+v", jo)
	}
	if _, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "jo2", Email: "jo@example.com", Role: model.GlobalObserver}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate local email: %v", err)
	}
	c, err := s.FindLocalCredential(ctx, "JO@example.com")
	must(err)
	if c.UserID != jo.ID {
		t.Fatal("login by email must find the local user")
	}
	must(s.SetPassword(ctx, jo.ID, "hash", false, false))
	jo, _ = s.GetUser(ctx, jo.ID)
	if jo.Pending || !jo.HasPassword {
		t.Fatalf("after password: %+v", jo)
	}

	// One-time tokens are single use and per purpose.
	_, err = s.CreateUserToken(ctx, jo.ID, TokenInvite, "h1", time.Hour, "")
	must(err)
	if _, err := s.TakeUserToken(ctx, "h1", TokenReset); !errors.Is(err, ErrNotFound) {
		t.Fatal("a token only works for its purpose")
	}
	if id, err := s.TakeUserToken(ctx, "h1", TokenInvite); err != nil || id != jo.ID {
		t.Fatalf("take: %s %v", id, err)
	}
	if _, err := s.TakeUserToken(ctx, "h1", TokenInvite); !errors.Is(err, ErrNotFound) {
		t.Fatal("tokens are single use")
	}
	_, err = s.CreateUserToken(ctx, jo.ID, TokenReset, "h2", -time.Minute, "")
	must(err)
	if _, _, err := s.PeekUserToken(ctx, "h2", TokenReset); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired tokens don't work")
	}

	// Second factor: pending until confirmed, steps can't be replayed, recovery codes once.
	must(s.PutPendingMFA(ctx, jo.ID, "enc"))
	if u, _ := s.GetUser(ctx, jo.ID); u.MFAEnabled {
		t.Fatal("pending MFA is not enabled")
	}
	must(s.EnableMFA(ctx, jo.ID, 100, []string{"rc1", "rc2"}))
	if err := s.PutPendingMFA(ctx, jo.ID, "other"); !errors.Is(err, ErrConflict) {
		t.Fatal("an enabled secret can't be replaced")
	}
	if fresh, _ := s.UseMFAStep(ctx, jo.ID, 100); fresh {
		t.Fatal("the confirming step can't be reused")
	}
	if fresh, _ := s.UseMFAStep(ctx, jo.ID, 101); !fresh {
		t.Fatal("a later step works")
	}
	if ok, _ := s.UseRecoveryCode(ctx, jo.ID, "rc1"); !ok {
		t.Fatal("recovery code works once")
	}
	if ok, _ := s.UseRecoveryCode(ctx, jo.ID, "rc1"); ok {
		t.Fatal("recovery code works only once")
	}
	if n, _ := s.RecoveryCodesLeft(ctx, jo.ID); n != 1 {
		t.Fatalf("codes left = %d", n)
	}

	// SSO login with the same email links to the local account (GitLab LDAP style).
	login := UserLogin{Provider: "okta", ProviderKind: model.IdPOIDC, Subject: "okta-1", Email: "jo@example.com", Name: "Jo SSO", Groups: []string{"devs"}}
	res, err := s.ResolveLogin(ctx, login, true, true)
	must(err)
	if !res.Linked || res.User.ID != jo.ID || res.User.Name != "Jo" {
		t.Fatalf("link by email: %+v", res)
	}
	res, err = s.ResolveLogin(ctx, login, true, true)
	must(err)
	if res.Linked || res.Created || res.User.ID != jo.ID {
		t.Fatalf("second login uses the identity: %+v", res)
	}
	// Linking off: a new account is created instead.
	res, err = s.ResolveLogin(ctx, UserLogin{Provider: "okta", ProviderKind: model.IdPOIDC, Subject: "okta-2", Email: "sam@example.com"}, false, true)
	must(err)
	if !res.Created || res.User.Role != model.GlobalObserver {
		t.Fatalf("JIT create: %+v", res)
	}
	// Never auto-link to an admin account.
	adm, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "boss", Email: "boss@example.com", Role: model.GlobalAdmin})
	must(err)
	if _, err := s.ResolveLogin(ctx, UserLogin{Provider: "okta", ProviderKind: model.IdPOIDC, Subject: "okta-3", Email: "boss@example.com"}, true, true); !errors.Is(err, ErrLinkBlocked) {
		t.Fatalf("admin link must be blocked: %v", err)
	}
	// ...but the admin can link it themselves.
	must(s.LinkIdentity(ctx, adm.ID, UserLogin{Provider: "okta", ProviderKind: model.IdPOIDC, Subject: "okta-3", Email: "boss@example.com"}))
	if err := s.LinkIdentity(ctx, jo.ID, UserLogin{Provider: "okta", ProviderKind: model.IdPOIDC, Subject: "okta-3"}); !errors.Is(err, ErrConflict) {
		t.Fatal("an identity can't be moved to another user")
	}

	// Roles and products: Observers view assigned products (capped at viewer), Product Owners
	// operate owned products, Auditors read everything.
	conn := &model.Connection{Name: "aks", Kind: model.ConnKubernetes, Config: map[string]any{}, Labels: model.Labels{}}
	must(s.CreateConnection(ctx, conn))
	src := &model.Source{Name: "api", Kind: model.SourceK8sWorkload, ConnectionID: conn.ID,
		Config: map[string]any{"namespace": "shop", "workload_kind": "deployment", "workload": "api"}, Labels: model.Labels{}}
	must(s.CreateSource(ctx, src))
	other := &model.Source{Name: "billing", Kind: model.SourceK8sWorkload, ConnectionID: conn.ID,
		Config: map[string]any{"namespace": "billing", "workload_kind": "deployment", "workload": "billing"}, Labels: model.Labels{}}
	must(s.CreateSource(ctx, other))
	po, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "po", Email: "po@example.com", Role: model.GlobalProductOwner})
	must(err)
	aud, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "aud", Email: "aud@example.com", Role: model.GlobalAuditor})
	must(err)
	prod := &model.Product{Name: "shop", Labels: model.Labels{}, OwnerUsers: []string{po.ID}, ViewerUsers: []string{jo.ID},
		Rules: []model.ProductRule{{Kind: model.RuleNamespace, ConnectionID: conn.ID, Namespace: "shop"}}}
	must(s.CreateProduct(ctx, prod))
	// A team grants jo editor on everything; the Observer cap keeps it at viewer.
	must(s.SaveTeam(ctx, &model.Team{Name: "devs", IdPGroups: []string{"devs"}, Policies: []model.Policy{{Role: model.RoleEditor}}}))

	srcLabels := func(id string) model.Labels {
		x, err := s.GetSource(ctx, id)
		must(err)
		return x.EffectiveLabels
	}
	subj := func(id string) *authz.Subject {
		u, err := s.GetUser(ctx, id)
		must(err)
		sub, err := s.SubjectFor(ctx, u)
		must(err)
		return sub
	}
	jo, _ = s.GetUser(ctx, jo.ID)
	if r := subj(jo.ID).RoleFor(srcLabels(src.ID)); r != model.RoleViewer {
		t.Fatalf("observer role on product source = %q, want viewer", r)
	}
	poSub := subj(po.ID)
	if r := poSub.RoleFor(srcLabels(src.ID)); r != model.RoleOperator {
		t.Fatalf("product owner role = %q, want operator", r)
	}
	if r := poSub.RoleFor(srcLabels(other.ID)); r != "" {
		t.Fatalf("product owner must not see other products: %q", r)
	}
	if !poSub.OwnsProduct(prod) {
		t.Fatal("assigned product owner owns the product")
	}
	audSub := subj(aud.ID)
	if r := audSub.RoleFor(srcLabels(other.ID)); r != model.RoleOperator {
		t.Fatalf("auditor role = %q, want operator everywhere", r)
	}
	n, _, err := s.CountVisible(ctx, VisibleTo(audSub, model.RoleViewer), 1)
	must(err)
	if n != 2 {
		t.Fatalf("auditor sees %d sources, want 2", n)
	}

	// Filters and deletion clean up assignments.
	page, err := s.ListUsers(ctx, UserFilter{Kind: "local", Role: model.GlobalProductOwner}, PageReq{})
	must(err)
	if page.Total != 1 || page.Items[0].ID != po.ID {
		t.Fatalf("filter = %+v", page.Items)
	}
	must(s.DeleteUser(ctx, po.ID))
	p, err := s.GetProduct(ctx, prod.ID)
	must(err)
	if len(p.OwnerUsers) != 0 {
		t.Fatal("deleting a user removes them from products")
	}
	if n, _ := s.CountAdmins(ctx); n != 1 {
		t.Fatalf("admins = %d", n)
	}
}

// One account, several sign-in methods: passwords for SSO users, hand-made links, and counts.
func TestSignInMethodsPostgres(t *testing.T) {
	s := openTest(t, freshDB(t))
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	login := func(provider, subject, email string, groups ...string) *LoginResult {
		t.Helper()
		r, err := s.ResolveLogin(ctx, UserLogin{Provider: provider, ProviderKind: model.IdPOIDC, Subject: subject, Email: email, Groups: groups}, true, true)
		must(err)
		return r
	}

	// An SSO user gets a password on the same account, and can lose it again.
	sam := login("entra", "sub-sam", "sam@example.com", "devs").User
	if len(sam.SSOProviders) != 1 || sam.SSOProviders[0] != "entra" || sam.HasPassword {
		t.Fatalf("sso user = %+v", sam)
	}
	must(s.AddLocalCredential(ctx, sam.ID, "sam@example.com"))
	if err := s.AddLocalCredential(ctx, sam.ID, "sam2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second credential: %v", err)
	}
	must(s.SetPassword(ctx, sam.ID, "hash", false, false))
	_, err := s.CreateUserToken(ctx, sam.ID, TokenReset, "hr", time.Hour, "")
	must(err)
	sam, _ = s.GetUser(ctx, sam.ID)
	if !sam.HasPassword || sam.Username != "sam@example.com" {
		t.Fatalf("after password: %+v", sam)
	}
	if c, _ := s.CountSignInMethods(ctx, "admin"); c.Both != 1 || c.SSOOnly != 0 {
		t.Fatalf("counts = %+v", c)
	}
	must(s.RemoveLocalCredential(ctx, sam.ID))
	if _, _, err := s.PeekUserToken(ctx, "hr", TokenReset); !errors.Is(err, ErrNotFound) {
		t.Fatal("removing the password drops its links")
	}
	if err := s.RemoveLocalCredential(ctx, sam.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("nothing left to remove")
	}

	// A local user whose IdP email differs: an admin claim links the next SSO sign-in, even for an admin.
	ana, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "ana", Email: "ana@example.com", Role: model.GlobalAdmin, PasswordHash: "h"})
	must(err)
	must(s.AddIdentityClaim(ctx, ana.ID, "entra", "Ana.Ruiz@Corp.com", "admin"))
	if err := s.AddIdentityClaim(ctx, sam.ID, "entra", "ana.ruiz@corp.com", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("someone else's claim: %v", err)
	}
	if err := s.AddIdentityClaim(ctx, ana.ID, "entra", "sam@example.com", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("claiming an email another user signs in with: %v", err)
	}
	if cl, _ := s.ListIdentityClaims(ctx, ana.ID); len(cl) != 1 || cl[0].Email != "ana.ruiz@corp.com" {
		t.Fatalf("claims = %+v", cl)
	}
	r := login("entra", "sub-ana", "ana.ruiz@corp.com")
	if r.User.ID != ana.ID || !r.Linked || r.Created {
		t.Fatalf("claimed login = %+v", r)
	}
	if cl, _ := s.ListIdentityClaims(ctx, ana.ID); len(cl) != 0 {
		t.Fatal("a claim is used once")
	}
	if owner, err := s.IdentityOwner(ctx, "entra", "sub-ana"); err != nil || owner != ana.ID {
		t.Fatalf("owner = %s %v", owner, err)
	}
	must(s.AddIdentityClaim(ctx, ana.ID, "okta", "ana@corp.com", "admin"))
	must(s.DeleteIdentityClaim(ctx, ana.ID, "okta"))

	// Filters by sign-in method, and who'd be locked out.
	lo, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "lo", Email: "lo@example.com", Role: model.GlobalObserver, PasswordHash: "h"})
	must(err)
	for kind, want := range map[string]int{"password": 2, "sso": 2, "password_only": 1, "sso_only": 1} {
		page, err := s.ListUsers(ctx, UserFilter{Kind: kind}, PageReq{})
		must(err)
		if page.Total != want {
			t.Errorf("kind %s: %d users, want %d", kind, page.Total, want)
		}
	}
	c, err := s.CountSignInMethods(ctx, "admin")
	must(err)
	if c.PasswordOnly != 1 || c.SSOOnly != 1 || c.Both != 1 {
		t.Fatalf("counts = %+v (lo %s)", c, lo.ID)
	}
	if n, _ := s.CountOnlyThrough(ctx, []string{"entra"}); n != 1 {
		t.Fatalf("only through entra = %d, want 1 (sam)", n)
	}
	if n, _ := s.CountOnlyThrough(ctx, []string{"okta"}); n != 0 {
		t.Fatalf("only through okta = %d", n)
	}

	// Retiring an IdP: group members become direct members.
	team := &model.Team{Name: "devs", IdPGroups: []string{"devs"}, Members: []string{lo.ID}}
	must(s.SaveTeam(ctx, team))
	n, err := s.AddGroupMembersAsDirect(ctx, team.ID)
	must(err)
	got, _ := s.GetTeam(ctx, team.ID)
	if n != 1 || len(got.Members) != 2 || got.Members[1] != sam.ID {
		t.Fatalf("added %d, members %v", n, got.Members)
	}
	if n, _ := s.AddGroupMembersAsDirect(ctx, team.ID); n != 0 {
		t.Fatal("adding twice adds nobody")
	}
}
