// Package azurefile is the Azure Files connector: polling tail of the newest file under a
// directory plus browse/read/search/download, built on the shared objstore engine.
//
// Required access with an Azure identity: the 'Storage File Data Privileged Reader' role on the
// file share or storage account. Azure Files only accepts Entra ID tokens for data access with
// the "backup" file request intent, which this connector sets; that intent is what requires the
// privileged role (the plain SMB roles are not enough for REST access). Account keys, SAS
// tokens with Read and List, and connection strings work too.
package azurefile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azfile/directory"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azfile/file"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azfile/service"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azfile/share"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/objstore"
	"github.com/avalokhq/avalok/internal/connector/objstore/azshared"
	"github.com/avalokhq/avalok/internal/model"
)

// ReaderRole is the Azure RBAC role the identity needs for token (OAuth) access.
const ReaderRole = "Storage File Data Privileged Reader"

var noun = objstore.BucketNoun{
	Key:         "share",
	Label:       "File share",
	Placeholder: "logs",
	Help:        "Name of the Azure file share holding the logs.",
	PrefixHelp: "Directory inside the share this source covers, e.g. app/api/. Live tail follows the newest file anywhere " +
		"under it, and the file browser and search are limited to it. Leave empty for the whole share.",
}

func init() {
	connector.Register(&Factory{})
}

// Factory builds Azure Files connectors. Clients are cached per connection.
type Factory struct {
	clients objstore.ClientCache[*service.Client]
}

var _ connector.Factory = (*Factory)(nil)

// Kind implements connector.Factory.
func (f *Factory) Kind() model.ConnectionKind { return model.ConnAzureFile }

func connectionFields() []connector.Field {
	fields := azshared.Fields("Files", ReaderRole)
	return append(fields, connector.Field{
		Key: "test_share", Label: "Test share", Type: connector.FieldText, Placeholder: "logs", Advanced: true,
		Help: "Optional. A file share the connection test should try to list, to prove read access before you add sources. " +
			"Recommended with an Azure identity, which cannot list shares.",
	})
}

// Schema implements connector.Factory.
func (f *Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnAzureFile,
		DisplayName: "Azure Files",
		Description: "Tail and browse log files on Azure file shares (for example shares mounted by VMs, App Service or " +
			"containers). Works with AKS Workload Identity or managed identities, so no keys are needed.",
		Category: "object-storage",
		DocsPath: "/docs/sources/azure-files/",
		Fields:   connectionFields(),
		Sources:  []connector.SourceSchema{objstore.SourceSchema(noun, "Azure Files")},
	}
}

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := azshared.Validate(connectionFields(), conn); err != nil {
		return err
	}
	if s := connector.ConfigString(conn.Config, "test_share"); s != "" {
		return connector.Invalid("test_share", checkShareName(s))
	}
	return nil
}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	return objstore.ValidateSource(src, noun, checkShareName)
}

var shareRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

func checkShareName(name string) string {
	if !shareRe.MatchString(name) || strings.Contains(name, "--") {
		return "must be 3-63 lowercase letters, digits and single hyphens"
	}
	return ""
}

func newClient(conn *model.Connection) (*service.Client, error) {
	a := azshared.Parse(conn)
	switch a.Mode {
	case azshared.AuthAccountKey:
		cred, err := service.NewSharedKeyCredential(a.Account, a.AccountKey)
		if err != nil {
			return nil, fmt.Errorf("invalid account key: %w", err)
		}
		return service.NewClientWithSharedKeyCredential(a.ServiceURL("file"), cred, nil)
	case azshared.AuthSAS:
		return service.NewClientWithNoCredential(a.ServiceURL("file")+"?"+a.SAS, nil)
	case azshared.AuthConnectionString:
		return service.NewClientFromConnectionString(a.ConnectionString, nil)
	default:
		cred, err := a.TokenCredential()
		if err != nil {
			return nil, fmt.Errorf("setting up the Azure identity: %w", err)
		}
		// Azure Files requires the backup intent for OAuth data access.
		return service.NewClient(a.ServiceURL("file"), cred, &service.ClientOptions{FileRequestIntent: to.Ptr(service.ShareTokenIntentBackup)})
	}
}

func (f *Factory) client(conn *model.Connection) (*service.Client, error) {
	return f.clients.Get(conn, func() (*service.Client, error) { return newClient(conn) })
}

// New implements connector.Factory.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, errors.New("azurefile: a connection and a source are required")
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
	token := a.Mode == azshared.AuthDefault
	if token {
		cred, err := a.TokenCredential()
		if err == nil {
			step := azshared.TokenStep(ctx, cred, ReaderRole)
			steps = append(steps, step)
			if !step.OK {
				return steps
			}
		}
		steps = append(steps, connector.TestStep{Name: "Listed file shares", OK: true, Warning: true,
			Message: "Azure Files does not allow listing shares with an Azure identity",
			Hint:    "Type share names when adding sources, and set 'Test share' to verify access to one."})
	} else {
		list := connector.TestStep{Name: "Listed file shares"}
		pageSize := int32(100)
		page, err := client.NewListSharesPager(&service.ListSharesOptions{MaxResults: &pageSize}).NextPage(ctx)
		switch {
		case err == nil:
			list.OK = true
			list.Message = fmt.Sprintf("found %d share(s)", len(page.Shares))
		case azshared.StatusCode(err) == http.StatusForbidden:
			list.OK, list.Warning = true, true
			list.Message = "not allowed to list shares: " + azshared.Describe(err, ReaderRole)
			list.Hint = "Optional: use an account-level SAS with List permission so the source picker can list shares. Otherwise type share names."
		default:
			list.Message = azshared.Describe(err, ReaderRole)
			list.Hint = "Check the storage account name, endpoint suffix and network access (firewall / private endpoint) from the Avalok pods."
		}
		steps = append(steps, list)
	}

	if name := connector.ConfigString(conn.Config, "test_share"); name != "" {
		step := connector.TestStep{Name: "Read share " + name}
		one := int32(1)
		_, err := client.NewShareClient(name).NewRootDirectoryClient().
			NewListFilesAndDirectoriesPager(&directory.ListFilesAndDirectoriesOptions{MaxResults: &one}).NextPage(ctx)
		if err != nil {
			step.Message = azshared.Describe(err, ReaderRole)
			if token {
				step.Hint = "Assign the '" + ReaderRole + "' role on share " + name + " (or the storage account) to the identity Avalok uses. " +
					"'Storage File Data SMB Share Reader' is not enough for REST access. Role assignments can take a few minutes to apply."
			} else {
				step.Hint = "Check the share name, and that the SAS (if used) has Read and List permissions and has not expired."
			}
		} else {
			step.OK = true
			step.Message = "listed the root directory of " + name
		}
		steps = append(steps, step)
	}
	return steps
}

// Explore implements connector.Explorer.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, path string) ([]connector.ExploreItem, error) {
	client, err := f.client(conn)
	if err != nil {
		return nil, err
	}
	e := objstore.Explorer{
		Noun:     noun,
		Conn:     conn,
		Open:     func(bucket string) (objstore.Store, error) { return newStore(client, bucket), nil },
		Describe: func(err error) string { return azshared.Describe(err, ReaderRole) },
	}
	if azshared.Parse(conn).Mode == azshared.AuthDefault {
		e.NoListHint = "Azure Files does not allow listing shares with an Azure identity."
	} else {
		e.ListBuckets = func(ctx context.Context) ([]string, error) {
			var names []string
			pager := client.NewListSharesPager(nil)
			for pager.More() && len(names) < 1000 {
				page, err := pager.NextPage(ctx)
				if err != nil {
					return nil, err
				}
				for _, s := range page.Shares {
					if s.Name != nil {
						names = append(names, *s.Name)
					}
				}
			}
			return names, nil
		}
	}
	return e.Explore(ctx, path)
}

// store implements objstore.Store for one share. Keys are "dir/sub/file.log".
type store struct {
	share *share.Client
}

func newStore(client *service.Client, name string) *store {
	return &store{share: client.NewShareClient(name)}
}

var _ objstore.ErrorDescriber = (*store)(nil)

func (s *store) Describe(err error) string { return azshared.Describe(err, ReaderRole) }

// dir returns the client for a directory path ("" = root), one segment at a time so nested
// paths are escaped correctly.
func (s *store) dir(p string) *directory.Client {
	d := s.share.NewRootDirectoryClient()
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg != "" {
			d = d.NewSubdirectoryClient(seg)
		}
	}
	return d
}

func (s *store) file(key string) *file.Client {
	dir, name := "", key
	if i := strings.LastIndexByte(key, '/'); i >= 0 {
		dir, name = key[:i], key[i+1:]
	}
	return s.dir(dir).NewFileClient(name)
}

func (s *store) List(ctx context.Context, prefix, cursor string, limit int) (*objstore.ListResult, error) {
	opts := &directory.ListFilesAndDirectoriesOptions{Include: directory.ListFilesInclude{Timestamps: true, ETag: true}}
	if cursor != "" {
		opts.Marker = &cursor
	}
	if limit > 0 {
		l := int32(limit)
		opts.MaxResults = &l
	}
	page, err := s.dir(prefix).NewListFilesAndDirectoriesPager(opts).NextPage(ctx)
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
	for _, d := range page.Segment.Directories {
		if d.Name != nil {
			res.Dirs = append(res.Dirs, prefix+*d.Name+"/")
		}
	}
	for _, f := range page.Segment.Files {
		if f.Name == nil {
			continue
		}
		o := objstore.Object{Key: prefix + *f.Name}
		if p := f.Properties; p != nil {
			o.Size = deref(p.ContentLength)
			o.Modified = latest(p.LastModified, p.LastWriteTime)
			if p.ETag != nil {
				o.ETag = string(*p.ETag)
			}
		}
		res.Objects = append(res.Objects, o)
	}
	return res, nil
}

// Walk descends directory by directory: Azure Files has no flat listing.
func (s *store) Walk(ctx context.Context, prefix string, fn func(objstore.Object) error) error {
	return objstore.WalkByList(ctx, s, prefix, fn)
}

func (s *store) Stat(ctx context.Context, key string) (*objstore.Object, error) {
	p, err := s.file(key).GetProperties(ctx, nil)
	if err != nil {
		return nil, s.notFound(err, key)
	}
	o := &objstore.Object{
		Key:      key,
		Size:     deref(p.ContentLength),
		Modified: latest(p.LastModified, p.FileLastWriteTime),
		Gzip:     strings.EqualFold(deref(p.ContentEncoding), "gzip"),
	}
	if p.ETag != nil {
		o.ETag = string(*p.ETag)
	}
	return o, nil
}

func (s *store) ReadRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	resp, err := s.file(key).DownloadStream(ctx, &file.DownloadStreamOptions{Range: file.HTTPRange{Offset: off, Count: max(n, 0)}})
	if err != nil {
		return nil, s.notFound(err, key)
	}
	return resp.Body, nil
}

func (s *store) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	resp, err := s.file(key).DownloadStream(ctx, nil)
	if err != nil {
		return nil, 0, s.notFound(err, key)
	}
	return resp.Body, deref(resp.ContentLength), nil
}

// notFound maps missing files and directories to connector.ErrNotFound. A missing share stays
// an error so health checks report it as Down.
func (s *store) notFound(err error, key string) error {
	if azshared.StatusCode(err) == http.StatusNotFound && azshared.ErrorCode(err) != "ShareNotFound" {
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

func latest(a, b *time.Time) time.Time {
	x, y := deref(a), deref(b)
	if y.After(x) {
		return y
	}
	return x
}
