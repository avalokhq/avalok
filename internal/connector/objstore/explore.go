package objstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// maxExploreItems caps one explore level.
const maxExploreItems = 1000

// Explorer builds the "Add sources" tree for an object-storage connection.
//
// Paths: "" lists buckets, "bucket" lists the top level of a bucket and "bucket/a/b/" lists a
// prefix. Buckets and prefixes come with a suggested object-prefix source; objects come with a
// suggested source that tails that one object.
type Explorer struct {
	Noun BucketNoun
	Conn *model.Connection
	// ListBuckets lists bucket names; nil when the cloud cannot (with this auth mode).
	ListBuckets func(ctx context.Context) ([]string, error)
	// Open returns the store for one bucket.
	Open func(bucket string) (Store, error)
	// Describe turns errors into short messages (optional).
	Describe func(error) string
	// NoListHint explains why listing buckets is unavailable when ListBuckets is nil.
	NoListHint string
}

// Explore implements the connector.Explorer contract for one connection.
func (e Explorer) Explore(ctx context.Context, path string) ([]connector.ExploreItem, error) {
	path = strings.TrimLeft(strings.TrimSpace(path), "/")
	noun := strings.ToLower(e.Noun.Label)
	if path == "" {
		if e.ListBuckets == nil {
			return nil, fmt.Errorf("%s Type a %s name in the path box to browse it", e.NoListHint, noun)
		}
		names, err := e.ListBuckets(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing %ss is not permitted or failed (%s). Type a %s name in the path box to browse it",
				noun, e.describe(err), noun)
		}
		items := make([]connector.ExploreItem, 0, len(names))
		for _, n := range names {
			items = append(items, connector.ExploreItem{
				Name: n, Path: n, Type: "bucket",
				Suggested: e.suggest(n, "", ""),
			})
		}
		return items, nil
	}
	bucket, prefix, _ := strings.Cut(path, "/")
	prefix = NormalizePrefix(prefix)
	if _, err := CleanRel(prefix); err != nil {
		return nil, err
	}
	store, err := e.Open(bucket)
	if err != nil {
		return nil, err
	}
	res, err := store.List(ctx, prefix, "", maxExploreItems)
	if err != nil {
		return nil, fmt.Errorf("listing %s/%s: %s", bucket, prefix, e.describeStore(store, err))
	}
	items := make([]connector.ExploreItem, 0, len(res.Dirs)+len(res.Objects))
	for _, d := range res.Dirs {
		items = append(items, connector.ExploreItem{
			Name: baseName(d) + "/", Path: bucket + "/" + d, Type: "prefix",
			Suggested: e.suggest(bucket, d, ""),
		})
	}
	for _, o := range res.Objects {
		if strings.HasSuffix(o.Key, "/") || len(items) >= maxExploreItems {
			continue
		}
		items = append(items, connector.ExploreItem{
			Name: baseName(o.Key), Path: bucket + "/" + o.Key, Type: "object", Leaf: true,
			Labels:    model.Labels{"size": fmt.Sprint(o.Size), "modified": o.Modified.UTC().Format("2006-01-02T15:04:05Z")},
			Suggested: e.suggest(bucket, prefix, o.Key),
		})
	}
	return items, nil
}

func (e Explorer) describe(err error) string {
	if e.Describe != nil {
		if m := e.Describe(err); m != "" {
			return m
		}
	}
	return err.Error()
}

func (e Explorer) describeStore(s Store, err error) string {
	if e.Describe != nil {
		return e.describe(err)
	}
	return describe(s, err)
}

// suggest builds the source to create for a bucket, prefix or single object.
func (e Explorer) suggest(bucket, prefix, key string) *model.Source {
	cfg := map[string]any{e.Noun.Key: bucket}
	if prefix != "" {
		cfg["prefix"] = prefix
	}
	name := bucket
	if prefix != "" {
		name += "-" + strings.ReplaceAll(strings.TrimSuffix(prefix, "/"), "/", "-")
	}
	if key != "" {
		cfg["path"] = key
		name = bucket + "-" + baseName(key)
	}
	src := &model.Source{
		Name:   SourceName(name),
		Kind:   model.SourceObjectPrefix,
		Config: cfg,
		Labels: model.Labels{},
		Origin: model.OriginManual,
	}
	if e.Conn != nil {
		src.ConnectionID = e.Conn.ID
	}
	return src
}

// SourceName turns s into a conservative source name: lowercase letters, digits, '-', '_' and
// '.', at most 63 characters.
func SourceName(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-.")
	if len(out) > 63 {
		out = strings.Trim(out[:63], "-.")
	}
	if out == "" {
		out = "objects"
	}
	return out
}
