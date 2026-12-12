// Package azureblob is the Azure Blob Storage connector: polling tail of the newest blob under
// a prefix plus browse/read/search/download, built on the shared objstore engine.
//
// Required access: the 'Storage Blob Data Reader' role on the container (or the storage
// account, to also list containers in the source picker), or an account key / SAS with Read and
// List permissions.
package azureblob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/objstore"
	"github.com/avalokhq/avalok/internal/connector/objstore/azshared"
	"github.com/avalokhq/avalok/internal/model"
)

// ReaderRole is the Azure RBAC role the identity needs.
const ReaderRole = "Storage Blob Data Reader"

var noun = objstore.BucketNoun{
	Key:         "container",
	Label:       "Container",
	Placeholder: "app-logs",
	Help:        "Name of the blob container holding the logs, e.g. app-logs or $logs for storage analytics logs.",
}

func init() {
	connector.Register(&Factory{})
}

// Factory builds Azure Blob connectors. Clients are cached per connection.
type Factory struct {
	clients objstore.ClientCache[*azblob.Client]
}

var _ connector.Factory = (*Factory)(nil)

// Kind implements connector.Factory.
func (f *Factory) Kind() model.ConnectionKind { return model.ConnAzureBlob }

func connectionFields() []connector.Field {
	fields := azshared.Fields("Blob", ReaderRole)
	return append(fields, connector.Field{
		Key: "test_container", Label: "Test container", Type: connector.FieldText, Placeholder: "app-logs", Advanced: true,
		Help: "Optional. A container the connection test should try to list, to prove read access before you add sources.",
	})
}

// Schema implements connector.Factory.
func (f *Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnAzureBlob,
		DisplayName: "Azure Blob Storage",
		Description: "Tail and browse log files in Azure Blob Storage containers (App Service, Functions, diagnostic settings, " +
			"or your own uploads). Works with AKS Workload Identity or managed identities, so no keys are needed.",
		Category: "object-storage",
		DocsPath: "/docs/sources/azure-blob/",
		Fields:   connectionFields(),
		Sources:  []connector.SourceSchema{objstore.SourceSchema(noun, "Azure Blob Storage")},
	}
}

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := azshared.Validate(connectionFields(), conn); err != nil {
		return err
	}
	if c := connector.ConfigString(conn.Config, "test_container"); c != "" {
		return connector.Invalid("test_container", checkContainerName(c))
	}
	return nil
}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	return objstore.ValidateSource(src, noun, checkContainerName)
}

var containerRe = regexp.MustCompile(`^(\$root|\$logs|\$web|[a-z0-9][a-z0-9-]{1,61}[a-z0-9])$`)

func checkContainerName(name string) string {
	if !containerRe.MatchString(name) || strings.Contains(name, "--") {
		return "must be 3-63 lowercase letters, digits and single hyphens (or $logs, $web, $root)"
	}
	return ""
}

// newClient builds a service client for conn.
func newClient(conn *model.Connection) (*azblob.Client, error) {
	a := azshared.Parse(conn)
	switch a.Mode {
	case azshared.AuthAccountKey:
		cred, err := azblob.NewSharedKeyCredential(a.Account, a.AccountKey)
		if err != nil {
			return nil, fmt.Errorf("invalid account key: %w", err)
		}
		return azblob.NewClientWithSharedKeyCredential(a.ServiceURL("blob"), cred, nil)
	case azshared.AuthSAS:
		return azblob.NewClientWithNoCredential(a.ServiceURL("blob")+"?"+a.SAS, nil)
	case azshared.AuthConnectionString:
		return azblob.NewClientFromConnectionString(a.ConnectionString, nil)
	default:
		cred, err := a.TokenCredential()
		if err != nil {
			return nil, fmt.Errorf("setting up the Azure identity: %w", err)
		}
		return azblob.NewClient(a.ServiceURL("blob"), cred, nil)
	}
}

func (f *Factory) client(conn *model.Connection) (*azblob.Client, error) {
	return f.clients.Get(conn, func() (*azblob.Client, error) { return newClient(conn) })
}

// New implements connector.Factory.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, errors.New("azureblob: a connection and a source are required")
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
		Store:   newStore(client, cfg.Bucket),
		Source:  cfg,
		Display: fmt.Sprintf("%s/%s/%s", strings.TrimSuffix(client.URL(), "/"), cfg.Bucket, cfg.Prefix),
	}), nil
}

// Test implements connector.ConnectionTester.
func (f *Factory) Test(ctx context.Context, conn *model.Connection) []connector.TestStep {
	a := azshared.Parse(conn)
	var steps []connector.TestStep
	client, err := newClient(conn)
	if err != nil {
		return append(steps, connector.TestStep{Name: "Set up credentials", Message: err.Error(),
			Hint: "Check the authentication fields: the account key must be base64, the connection string must be copied whole."})
	}
	if a.Mode == azshared.AuthDefault {
		cred, err := a.TokenCredential()
		if err == nil {
			step := azshared.TokenStep(ctx, cred, ReaderRole)
			steps = append(steps, step)
			if !step.OK {
				return steps
			}
		}
	}

	list := connector.TestStep{Name: "Listed containers"}
	pageSize := int32(100)
	page, err := client.NewListContainersPager(&azblob.ListContainersOptions{MaxResults: &pageSize}).NextPage(ctx)
	switch {
	case err == nil:
		list.OK = true
		list.Message = fmt.Sprintf("found %d container(s)%s", len(page.ContainerItems), more(page.NextMarker))
	case azshared.StatusCode(err) == http.StatusForbidden:
		list.OK, list.Warning = true, true
		list.Message = "not allowed to list containers: " + azshared.Describe(err, ReaderRole)
		list.Hint = "Optional: assign '" + ReaderRole + "' at the storage account scope so the source picker can list containers. " +
			"Otherwise type container names when adding sources."
	default:
		list.Message = azshared.Describe(err, ReaderRole)
		list.Hint = "Check the storage account name, endpoint suffix and network access (firewall / private endpoint) from the Avalok pods."
	}
	steps = append(steps, list)

	if name := connector.ConfigString(conn.Config, "test_container"); name != "" {
		step := connector.TestStep{Name: "Read container " + name}
		one := int32(1)
		_, err := client.ServiceClient().NewContainerClient(name).NewListBlobsFlatPager(&container.ListBlobsFlatOptions{MaxResults: &one}).NextPage(ctx)
		if err != nil {
			step.Message = azshared.Describe(err, ReaderRole)
			step.Hint = "Assign the '" + ReaderRole + "' role on container " + name + " (or the storage account) to the identity Avalok uses, " +
				"or use a SAS with Read and List permissions. Role assignments can take a few minutes to apply."
		} else {
			step.OK = true
			step.Message = "listed blobs in " + name
		}
		steps = append(steps, step)
	}
	return steps
}

func more(next *string) string {
	if next != nil && *next != "" {
		return " (more not shown)"
	}
	return ""
}

// Explore implements connector.Explorer.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, path string) ([]connector.ExploreItem, error) {
	client, err := f.client(conn)
	if err != nil {
		return nil, err
	}
	return objstore.Explorer{
		Noun: noun,
		Conn: conn,
		ListBuckets: func(ctx context.Context) ([]string, error) {
			var names []string
			pager := client.NewListContainersPager(nil)
			for pager.More() && len(names) < 1000 {
				page, err := pager.NextPage(ctx)
				if err != nil {
					return nil, err
				}
				for _, c := range page.ContainerItems {
					if c.Name != nil {
						names = append(names, *c.Name)
					}
				}
			}
			return names, nil
		},
		Open:     func(bucket string) (objstore.Store, error) { return newStore(client, bucket), nil },
		Describe: func(err error) string { return azshared.Describe(err, ReaderRole) },
	}.Explore(ctx, path)
}

// store implements objstore.Store for one container.
type store struct {
	c *container.Client
}

func newStore(client *azblob.Client, name string) *store {
	return &store{c: client.ServiceClient().NewContainerClient(name)}
}

var _ objstore.ErrorDescriber = (*store)(nil)

func (s *store) Describe(err error) string { return azshared.Describe(err, ReaderRole) }

func (s *store) List(ctx context.Context, prefix, cursor string, limit int) (*objstore.ListResult, error) {
	opts := &container.ListBlobsHierarchyOptions{}
	if prefix != "" {
		opts.Prefix = &prefix
	}
	if cursor != "" {
		opts.Marker = &cursor
	}
	if limit > 0 {
		l := int32(limit)
		opts.MaxResults = &l
	}
	page, err := s.c.NewListBlobsHierarchyPager("/", opts).NextPage(ctx)
	if err != nil {
		return nil, s.notFound(err, prefix)
	}
	res := &objstore.ListResult{}
	if page.NextMarker != nil {
		res.NextCursor = *page.NextMarker
	}
	if page.Segment == nil {
		return res, nil
	}
	for _, p := range page.Segment.BlobPrefixes {
		if p.Name != nil {
			res.Dirs = append(res.Dirs, *p.Name)
		}
	}
	for _, b := range page.Segment.BlobItems {
		if o, ok := toObject(b); ok {
			res.Objects = append(res.Objects, o)
		}
	}
	return res, nil
}

func (s *store) Walk(ctx context.Context, prefix string, fn func(objstore.Object) error) error {
	opts := &container.ListBlobsFlatOptions{}
	if prefix != "" {
		opts.Prefix = &prefix
	}
	pager := s.c.NewListBlobsFlatPager(opts)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return s.notFound(err, prefix)
		}
		if page.Segment == nil {
			continue
		}
		for _, b := range page.Segment.BlobItems {
			o, ok := toObject(b)
			if !ok {
				continue
			}
			if err := fn(o); err != nil {
				if errors.Is(err, objstore.ErrStop) {
					return nil
				}
				return err
			}
		}
	}
	return nil
}

func toObject(b *container.BlobItem) (objstore.Object, bool) {
	if b == nil || b.Name == nil {
		return objstore.Object{}, false
	}
	o := objstore.Object{Key: *b.Name}
	if p := b.Properties; p != nil {
		o.Size = deref(p.ContentLength)
		o.Modified = derefTime(p.LastModified)
		if p.ETag != nil {
			o.ETag = string(*p.ETag)
		}
		o.Gzip = strings.EqualFold(deref(p.ContentEncoding), "gzip")
	}
	return o, true
}

func (s *store) Stat(ctx context.Context, key string) (*objstore.Object, error) {
	p, err := s.c.NewBlobClient(key).GetProperties(ctx, nil)
	if err != nil {
		return nil, s.notFound(err, key)
	}
	o := &objstore.Object{
		Key:      key,
		Size:     deref(p.ContentLength),
		Modified: derefTime(p.LastModified),
		Gzip:     strings.EqualFold(deref(p.ContentEncoding), "gzip"),
	}
	if p.ETag != nil {
		o.ETag = string(*p.ETag)
	}
	return o, nil
}

func (s *store) ReadRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	resp, err := s.c.NewBlobClient(key).DownloadStream(ctx, &blob.DownloadStreamOptions{Range: blob.HTTPRange{Offset: off, Count: max(n, 0)}})
	if err != nil {
		return nil, s.notFound(err, key)
	}
	return resp.Body, nil
}

func (s *store) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	resp, err := s.c.NewBlobClient(key).DownloadStream(ctx, nil)
	if err != nil {
		return nil, 0, s.notFound(err, key)
	}
	return resp.Body, deref(resp.ContentLength), nil
}

// notFound maps 404s for blobs to connector.ErrNotFound. Missing containers stay errors so
// health checks report them as Down.
func (s *store) notFound(err error, key string) error {
	if azshared.StatusCode(err) == http.StatusNotFound && azshared.ErrorCode(err) != "ContainerNotFound" {
		return fmt.Errorf("%w: %s", connector.ErrNotFound, key)
	}
	return err
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func derefTime(p *time.Time) time.Time { return deref(p) }
