// Package gcs is the Google Cloud Storage connector: polling tail of the newest object under a
// prefix plus browse/read/search/download, built on the shared objstore engine.
//
// Required roles for the service account Avalok uses (GKE Workload Identity, ADC or a key):
//   - roles/storage.objectViewer on the bucket (storage.objects.list + storage.objects.get)
//   - optional roles/storage.bucketViewer (storage.buckets.list) on the project so the source
//     picker can list buckets
package gcs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/objstore"
	"github.com/avalokhq/avalok/internal/model"
)

// Auth modes.
const (
	AuthDefault            = "default"
	AuthServiceAccountJSON = "service_account_json"
)

var noun = objstore.BucketNoun{
	Key:         "bucket",
	Label:       "Bucket",
	Placeholder: "my-app-logs",
	Help:        "Name of the Cloud Storage bucket holding the logs (just the name, without gs://).",
}

func init() {
	connector.Register(&Factory{})
}

// Factory builds GCS connectors. Clients are cached per connection.
type Factory struct {
	clients objstore.ClientCache[*storage.Client]
}

var _ connector.Factory = (*Factory)(nil)

// Kind implements connector.Factory.
func (f *Factory) Kind() model.ConnectionKind { return model.ConnGCS }

func connectionFields() []connector.Field {
	return []connector.Field{
		{Key: "auth_mode", Label: "Authentication", Type: connector.FieldSelect, Required: true, Default: AuthDefault,
			Help: "How Avalok signs in to Google Cloud. Prefer Workload Identity: no keys to store or rotate.",
			Options: []connector.Option{
				{Value: AuthDefault, Label: "Workload Identity / default credentials (recommended)",
					Help: "Uses GKE Workload Identity, the VM's service account or GOOGLE_APPLICATION_CREDENTIALS on the Avalok pods."},
				{Value: AuthServiceAccountJSON, Label: "Service account key", Help: "A JSON key file of a service account. Keys are long-lived; rotate them."},
			}},
		{Key: "service_account_json", Label: "Service account key (JSON)", Type: connector.FieldTextarea, Secret: true, Required: true,
			Placeholder: `{"type": "service_account", "project_id": "...", "private_key": "...", "client_email": "..."}`,
			ShowIf:      map[string][]string{"auth_mode": {AuthServiceAccountJSON}},
			Help:        "Paste the whole JSON key file (IAM > Service accounts > Keys > Add key). Stored encrypted and never shown again."},
		{Key: "project_id", Label: "Project ID", Type: connector.FieldText, Placeholder: "my-project-123456",
			Help: "Optional. Google Cloud project whose buckets the source picker lists. Not needed to read a bucket whose name you know."},
		{Key: "test_bucket", Label: "Test bucket", Type: connector.FieldText, Placeholder: "my-app-logs", Advanced: true,
			Help: "Optional. A bucket the connection test should try to list, to prove read access before you add sources."},
	}
}

// Schema implements connector.Factory.
func (f *Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnGCS,
		DisplayName: "Google Cloud Storage",
		Description: "Tail and browse log files in Cloud Storage buckets (log sinks, load balancer logs, app uploads). " +
			"Works with GKE Workload Identity, so no keys are needed on GKE.",
		Category: "object-storage",
		DocsPath: "/docs/sources/gcs/",
		Fields:   connectionFields(),
		Sources:  []connector.SourceSchema{objstore.SourceSchema(noun, "Cloud Storage")},
	}
}

var (
	bucketRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._\-]{1,220}[a-z0-9]$`)
	projectRe = regexp.MustCompile(`^[a-z][a-z0-9\-:.]{4,62}[a-z0-9]$`)
)

func checkBucketName(name string) string {
	if !bucketRe.MatchString(name) {
		return "must be a bucket name: lowercase letters, digits, dots, hyphens and underscores (without gs://)"
	}
	return ""
}

type keyFile struct {
	Type        string `json:"type"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
}

func parseKey(s string) (*keyFile, error) {
	var k keyFile
	if err := json.Unmarshal([]byte(s), &k); err != nil {
		return nil, errors.New("is not valid JSON; paste the whole key file")
	}
	if k.Type != "service_account" || k.ClientEmail == "" || k.PrivateKey == "" {
		return nil, errors.New(`must be a service account key file ("type": "service_account" with client_email and private_key)`)
	}
	return &k, nil
}

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := connector.RequireFields(connectionFields(), conn.Config, conn.Secret, conn.SecretKeys); err != nil {
		return err
	}
	var modeMsg, keyMsg, projectMsg, bucketMsg string
	switch connector.ConfigString(conn.Config, "auth_mode") {
	case "", AuthDefault:
	case AuthServiceAccountJSON:
		if s := conn.Secret["service_account_json"]; s != "" {
			if _, err := parseKey(s); err != nil {
				keyMsg = err.Error()
			}
		}
	default:
		modeMsg = "unknown authentication mode"
	}
	if p := connector.ConfigString(conn.Config, "project_id"); p != "" && !projectRe.MatchString(p) {
		projectMsg = "must be a project ID like my-project-123456 (not the project number or display name)"
	}
	if b := connector.ConfigString(conn.Config, "test_bucket"); b != "" {
		bucketMsg = checkBucketName(b)
	}
	return connector.Invalid("auth_mode", modeMsg, "service_account_json", keyMsg, "project_id", projectMsg, "test_bucket", bucketMsg)
}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	return objstore.ValidateSource(src, noun, checkBucketName)
}

func newClient(conn *model.Connection) (*storage.Client, error) {
	var opts []option.ClientOption
	if connector.ConfigString(conn.Config, "auth_mode") == AuthServiceAccountJSON {
		key := conn.Secret["service_account_json"]
		if _, err := parseKey(key); err != nil {
			return nil, fmt.Errorf("service account key %w", err)
		}
		opts = append(opts, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(key)))
	}
	// The client outlives any request (it is cached), so it gets a background context.
	return storage.NewClient(context.Background(), opts...)
}

func (f *Factory) client(conn *model.Connection) (*storage.Client, error) {
	return f.clients.Get(conn, func() (*storage.Client, error) { return newClient(conn) })
}

// New implements connector.Factory.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, errors.New("gcs: a connection and a source are required")
	}
	if err := f.ValidateSource(src.Source); err != nil {
		return nil, err
	}
	client, err := f.client(src.Connection)
	if err != nil {
		return nil, err
	}
	cfg := objstore.ParseSourceConfig(src.Source.Config, noun.Key)
	return objstore.New(objstore.Options{
		Store:   &store{b: client.Bucket(cfg.Bucket), bucket: cfg.Bucket},
		Source:  cfg,
		Display: "gs://" + cfg.Bucket + "/" + cfg.Prefix,
	}), nil
}

// Test implements connector.ConnectionTester.
func (f *Factory) Test(ctx context.Context, conn *model.Connection) []connector.TestStep {
	var steps []connector.TestStep
	sa := connector.ConfigString(conn.Config, "auth_mode") == AuthServiceAccountJSON
	cred := connector.TestStep{Name: "Resolved credentials"}
	client, err := newClient(conn)
	if err != nil {
		cred.Message = err.Error()
		cred.Hint = "On GKE, enable Workload Identity and bind the avalok Kubernetes service account to a Google service account " +
			"(or grant the KSA principal directly). Elsewhere, set GOOGLE_APPLICATION_CREDENTIALS or paste a service account key."
		if sa {
			cred.Hint = "Paste the complete JSON key file of a service account."
		}
		return append(steps, cred)
	}
	defer client.Close()
	cred.OK = true
	cred.Message = "using Application Default Credentials (Workload Identity, VM service account or GOOGLE_APPLICATION_CREDENTIALS)"
	if sa {
		if k, err := parseKey(conn.Secret["service_account_json"]); err == nil {
			cred.Message = "using service account " + k.ClientEmail
		}
	}
	steps = append(steps, cred)

	project := connector.ConfigString(conn.Config, "project_id")
	bucket := connector.ConfigString(conn.Config, "test_bucket")
	if project == "" && bucket == "" {
		return append(steps, connector.TestStep{Name: "Checked access", OK: true, Warning: true,
			Message: "nothing to check yet: credentials are only used on the first request",
			Hint:    "Set Project ID or Test bucket to verify that Avalok can actually reach your buckets."})
	}
	if project != "" {
		step := connector.TestStep{Name: "Listed buckets in " + project}
		it := client.Buckets(ctx, project)
		n := 0
		for n < 1000 {
			_, err = it.Next()
			if err != nil {
				break
			}
			n++
		}
		switch {
		case err == nil || errors.Is(err, iterator.Done):
			step.OK = true
			step.Message = fmt.Sprintf("found %d bucket(s)", n)
		case status(err) == http.StatusForbidden:
			step.OK, step.Warning = true, true
			step.Message = "not allowed to list buckets: " + describe(err, "")
			step.Hint = "Optional: grant roles/storage.bucketViewer (storage.buckets.list) on project " + project +
				" so the source picker can list buckets. Otherwise type bucket names."
		default:
			step.Message = describe(err, "")
			step.Hint = credentialsHint(sa)
		}
		steps = append(steps, step)
	}
	if bucket != "" {
		step := connector.TestStep{Name: "Read bucket " + bucket}
		_, err := client.Bucket(bucket).Objects(ctx, &storage.Query{}).Next()
		if err != nil && !errors.Is(err, iterator.Done) {
			step.Message = describe(err, bucket)
			step.Hint = "Grant roles/storage.objectViewer on gs://" + bucket + " to the service account Avalok uses. " + credentialsHint(sa)
			if errors.Is(err, storage.ErrBucketNotExist) {
				step.Hint = "Check the bucket name (just the name, without gs://)."
			}
		} else {
			step.OK = true
			step.Message = "listed objects in " + bucket
		}
		steps = append(steps, step)
	}
	return steps
}

func credentialsHint(sa bool) string {
	if sa {
		return "Check that the key is current and the service account is enabled."
	}
	return "With Workload Identity, check the iam.gke.io/gcp-service-account annotation on the avalok service account and the " +
		"roles/iam.workloadIdentityUser binding on the Google service account."
}

// Explore implements connector.Explorer.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, path string) ([]connector.ExploreItem, error) {
	client, err := f.client(conn)
	if err != nil {
		return nil, err
	}
	e := objstore.Explorer{
		Noun: noun,
		Conn: conn,
		Open: func(bucket string) (objstore.Store, error) {
			return &store{b: client.Bucket(bucket), bucket: bucket}, nil
		},
		Describe: func(err error) string { return describe(err, "") },
	}
	if project := connector.ConfigString(conn.Config, "project_id"); project != "" {
		e.ListBuckets = func(ctx context.Context) ([]string, error) {
			var names []string
			it := client.Buckets(ctx, project)
			for len(names) < 1000 {
				b, err := it.Next()
				if errors.Is(err, iterator.Done) {
					break
				}
				if err != nil {
					return nil, err
				}
				names = append(names, b.Name)
			}
			return names, nil
		}
	} else {
		e.NoListHint = "Set the connection's Project ID to list its buckets."
	}
	return e.Explore(ctx, path)
}

// store implements objstore.Store for one bucket.
type store struct {
	b      *storage.BucketHandle
	bucket string
}

var _ objstore.ErrorDescriber = (*store)(nil)

func (s *store) Describe(err error) string { return describe(err, s.bucket) }

var listAttrs = []string{"Name", "Size", "Updated", "Etag", "ContentEncoding", "Prefix"}

func toObject(a *storage.ObjectAttrs) objstore.Object {
	return objstore.Object{Key: a.Name, Size: a.Size, Modified: a.Updated, ETag: a.Etag, Gzip: strings.EqualFold(a.ContentEncoding, "gzip")}
}

func (s *store) List(ctx context.Context, prefix, cursor string, limit int) (*objstore.ListResult, error) {
	q := &storage.Query{Prefix: prefix, Delimiter: "/"}
	_ = q.SetAttrSelection(listAttrs)
	if limit <= 0 {
		limit = 1000
	}
	var attrs []*storage.ObjectAttrs
	next, err := iterator.NewPager(s.b.Objects(ctx, q), limit, cursor).NextPage(&attrs)
	if err != nil {
		return nil, err
	}
	res := &objstore.ListResult{NextCursor: next}
	for _, a := range attrs {
		if a.Prefix != "" {
			res.Dirs = append(res.Dirs, a.Prefix)
			continue
		}
		res.Objects = append(res.Objects, toObject(a))
	}
	return res, nil
}

func (s *store) Walk(ctx context.Context, prefix string, fn func(objstore.Object) error) error {
	q := &storage.Query{Prefix: prefix}
	_ = q.SetAttrSelection(listAttrs)
	it := s.b.Objects(ctx, q)
	for {
		a, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(toObject(a)); err != nil {
			if errors.Is(err, objstore.ErrStop) {
				return nil
			}
			return err
		}
	}
}

func (s *store) Stat(ctx context.Context, key string) (*objstore.Object, error) {
	a, err := s.b.Object(key).Attrs(ctx)
	if err != nil {
		return nil, notFound(err, key)
	}
	o := toObject(a)
	return &o, nil
}

// ReadRange reads stored bytes. ReadCompressed(true) disables GCS decompressive transcoding so
// ranges always refer to the stored (possibly gzip) bytes; the engine decompresses itself.
func (s *store) ReadRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	if n <= 0 {
		n = -1
	}
	r, err := s.b.Object(key).ReadCompressed(true).NewRangeReader(ctx, off, n)
	if err != nil {
		return nil, notFound(err, key)
	}
	return r, nil
}

func (s *store) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	r, err := s.b.Object(key).ReadCompressed(true).NewReader(ctx)
	if err != nil {
		return nil, 0, notFound(err, key)
	}
	return r, r.Attrs.Size, nil
}

func notFound(err error, key string) error {
	if errors.Is(err, storage.ErrObjectNotExist) {
		return fmt.Errorf("%w: %s", connector.ErrNotFound, key)
	}
	return err
}

func status(err error) int {
	var ge *googleapi.Error
	if errors.As(err, &ge) {
		return ge.Code
	}
	return 0
}

// describe turns a GCS error into one actionable sentence.
func describe(err error, bucket string) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, storage.ErrBucketNotExist):
		return "bucket " + bucket + " does not exist"
	case status(err) == http.StatusForbidden:
		if bucket != "" {
			return "access denied on gs://" + bucket + ": grant roles/storage.objectViewer on the bucket to the service account Avalok uses"
		}
		return "access denied: " + googleMessage(err)
	case status(err) == http.StatusUnauthorized:
		return "the credentials were rejected: " + googleMessage(err)
	}
	msg := err.Error()
	if strings.Contains(msg, "could not find default credentials") {
		return "no Google credentials found: enable Workload Identity for the Avalok pods or use a service account key"
	}
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return msg
}

func googleMessage(err error) string {
	var ge *googleapi.Error
	if errors.As(err, &ge) && ge.Message != "" {
		return ge.Message
	}
	return err.Error()
}
