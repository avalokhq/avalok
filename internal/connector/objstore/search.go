package objstore

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/avalokhq/avalok/internal/connector"
)

// maxSearchObjects caps how many objects one search enumerates.
const maxSearchObjects = 10_000

// maxHitBytes truncates the text of very long matching lines.
const maxHitBytes = 64 << 10

// Search implements connector.Browser. req.Path is an object or a folder relative to the source
// prefix ("" = the whole prefix). Objects are scanned in key order; .gz objects are
// decompressed. The search stops at MaxHits, after SearchBudget scanned (decompressed) bytes or
// after maxSearchObjects objects, and then sets Truncated.
func (c *Connector) Search(ctx context.Context, req connector.SearchRequest) (*connector.SearchResult, error) {
	if req.Pattern == "" {
		return nil, connector.Invalid("pattern", "enter text or a regular expression to search for")
	}
	needle := strings.ToLower(req.Pattern)
	match := func(s string) bool { return strings.Contains(strings.ToLower(s), needle) }
	if req.Regex {
		re, err := regexp.Compile("(?i)" + req.Pattern) // case-insensitive, like grep -i on SSH sources
		if err != nil {
			return nil, connector.Invalid("pattern", "invalid regular expression: "+err.Error())
		}
		match = re.MatchString
	}
	maxHits := req.MaxHits
	if maxHits <= 0 {
		maxHits = DefaultSearchHits
	}
	maxHits = min(maxHits, MaxSearchHits)

	key, err := c.key(req.Path)
	if err != nil {
		return nil, err
	}
	targets, truncated, err := c.searchTargets(ctx, key)
	if err != nil {
		return nil, err
	}
	res := &connector.SearchResult{Hits: []connector.SearchHit{}, Truncated: truncated}
	budget := c.opts.SearchBudget
	for _, obj := range targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if budget <= 0 || len(res.Hits) >= maxHits {
			res.Truncated = true
			break
		}
		used, stopped, err := c.searchObject(ctx, obj, match, budget, maxHits, res)
		budget -= used
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			// One unreadable object (deleted meanwhile, bad gzip) should not fail the search.
			continue
		}
		if stopped {
			res.Truncated = true
			break
		}
	}
	return res, nil
}

// searchTargets resolves key to one object, or every object under it when it is a folder.
func (c *Connector) searchTargets(ctx context.Context, key string) ([]Object, bool, error) {
	if key != "" && !strings.HasSuffix(key, "/") {
		obj, err := c.opts.Store.Stat(ctx, key)
		if err == nil {
			return []Object{*obj}, false, nil
		}
		if !errors.Is(err, connector.ErrNotFound) {
			return nil, false, c.wrap(key, err)
		}
		key += "/" // not an object: treat as a folder
	}
	var objs []Object
	truncated := false
	err := c.opts.Store.Walk(ctx, key, func(o Object) error {
		if strings.HasSuffix(o.Key, "/") {
			return nil
		}
		if len(objs) >= maxSearchObjects {
			truncated = true
			return ErrStop
		}
		objs = append(objs, o)
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("listing %s: %s", key, describe(c.opts.Store, err))
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].Key < objs[j].Key })
	return objs, truncated, nil
}

// searchObject scans one object, appending hits. It returns the bytes scanned and whether it
// stopped because of the budget or the hit limit.
func (c *Connector) searchObject(ctx context.Context, obj Object, match func(string) bool, budget int64, maxHits int, res *connector.SearchResult) (int64, bool, error) {
	var r io.Reader
	var closer io.Closer
	if IsGzip(&obj) {
		zr, cl, err := gzipStream(ctx, c.opts.Store, obj.Key)
		if err != nil {
			return 0, false, err
		}
		r, closer = zr, cl
	} else {
		rc, _, err := c.opts.Store.Open(ctx, obj.Key)
		if err != nil {
			return 0, false, err
		}
		r, closer = rc, rc
	}
	defer closer.Close()
	cr := &countingReader{r: r, limit: budget}
	br := bufio.NewReaderSize(cr, 64<<10)
	var lineNo int64
	for {
		line, n, complete, err := readLine(br)
		if n > 0 && (complete || err == io.EOF) {
			lineNo++
			if s := string(line); match(s) {
				if len(s) > maxHitBytes {
					s = s[:maxHitBytes]
				}
				res.Hits = append(res.Hits, connector.SearchHit{Path: c.rel(obj.Key), Line: lineNo, Text: s})
				if len(res.Hits) >= maxHits {
					return cr.n, true, nil
				}
			}
		}
		if err == io.EOF {
			return cr.n, false, nil
		}
		if errors.Is(err, errScanLimit) {
			return cr.n, true, nil
		}
		if err != nil {
			return cr.n, false, err
		}
		if lineNo%4096 == 0 && ctx.Err() != nil {
			return cr.n, false, ctx.Err()
		}
	}
}
