package objstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// memStore is an in-memory Store for tests.
type memStore struct {
	mu   sync.Mutex
	objs map[string]memObj
}

type memObj struct {
	data []byte
	mod  time.Time
}

func newMem() *memStore { return &memStore{objs: map[string]memObj{}} }

func (m *memStore) put(key string, data []byte, mod time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objs[key] = memObj{data: append([]byte(nil), data...), mod: mod}
}

func (m *memStore) keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.objs))
	for k := range m.objs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *memStore) List(_ context.Context, prefix, _ string, _ int) (*ListResult, error) {
	res := &ListResult{}
	seen := map[string]bool{}
	for _, k := range m.keys() {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := k[len(prefix):]
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			d := prefix + rest[:i+1]
			if !seen[d] {
				seen[d] = true
				res.Dirs = append(res.Dirs, d)
			}
			continue
		}
		o, _ := m.Stat(context.Background(), k)
		res.Objects = append(res.Objects, *o)
	}
	return res, nil
}

func (m *memStore) Walk(ctx context.Context, prefix string, fn func(Object) error) error {
	for _, k := range m.keys() {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		o, _ := m.Stat(ctx, k)
		if err := fn(*o); err != nil {
			if err == ErrStop {
				return nil
			}
			return err
		}
	}
	return nil
}

func (m *memStore) Stat(_ context.Context, key string) (*Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.objs[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", connector.ErrNotFound, key)
	}
	return &Object{Key: key, Size: int64(len(o.data)), Modified: o.mod, ETag: fmt.Sprint(len(o.data))}, nil
}

func (m *memStore) ReadRange(_ context.Context, key string, off, n int64) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.objs[key]
	if !ok {
		return nil, connector.ErrNotFound
	}
	end := int64(len(o.data))
	if n > 0 && off+n < end {
		end = off + n
	}
	if off > end {
		off = end
	}
	return io.NopCloser(bytes.NewReader(o.data[off:end])), nil
}

func (m *memStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	rc, err := m.ReadRange(ctx, key, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	o, _ := m.Stat(ctx, key)
	return rc, o.Size, nil
}

func numbered(n int) []byte {
	var b bytes.Buffer
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.Bytes()
}

func gz(data []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

func newTestConn(m *memStore, prefix string) *Connector {
	return New(Options{Store: m, Source: SourceConfig{Bucket: "b", Prefix: NormalizePrefix(prefix)}})
}

func TestReadPageLastLines(t *testing.T) {
	m := newMem()
	m.put("logs/app.log", numbered(200000), time.Now())
	c := newTestConn(m, "logs")
	page, err := c.ReadPage(context.Background(), "app.log", -1, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"line 199998", "line 199999", "line 200000"}
	if strings.Join(page.Lines, ",") != strings.Join(want, ",") || !page.EOF || page.NextOffset != page.Size {
		t.Fatalf("got %+v", page)
	}
	// Reading forward from Offset returns the same lines.
	fwd, err := c.ReadPage(context.Background(), "app.log", page.Offset, 3)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(fwd.Lines, ",") != strings.Join(want, ",") || !fwd.EOF {
		t.Fatalf("forward got %+v", fwd)
	}
}

func TestReadPageForwardPaging(t *testing.T) {
	m := newMem()
	m.put("a.log", numbered(10), time.Now())
	c := newTestConn(m, "")
	p1, err := c.ReadPage(context.Background(), "a.log", 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Lines) != 4 || p1.Lines[0] != "line 1" || p1.EOF {
		t.Fatalf("p1 %+v", p1)
	}
	p2, _ := c.ReadPage(context.Background(), "a.log", p1.NextOffset, 100)
	if len(p2.Lines) != 6 || p2.Lines[0] != "line 5" || !p2.EOF || p2.NextOffset != p2.Size {
		t.Fatalf("p2 %+v", p2)
	}
}

func TestReadPageNoTrailingNewline(t *testing.T) {
	m := newMem()
	m.put("a.log", []byte("one\r\ntwo\nthree"), time.Now())
	c := newTestConn(m, "")
	p, _ := c.ReadPage(context.Background(), "a.log", -1, 10)
	if strings.Join(p.Lines, ",") != "one,two,three" || p.Offset != 0 {
		t.Fatalf("got %+v", p)
	}
}

func TestReadPageGzip(t *testing.T) {
	m := newMem()
	m.put("old.log.gz", gz(numbered(1000)), time.Now())
	c := newTestConn(m, "")
	p, err := c.ReadPage(context.Background(), "old.log.gz", -1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Compressed || strings.Join(p.Lines, ",") != "line 999,line 1000" || !p.EOF {
		t.Fatalf("got %+v", p)
	}
	f, err := c.ReadPage(context.Background(), "old.log.gz", p.Offset, 1)
	if err != nil || len(f.Lines) != 1 || f.Lines[0] != "line 999" {
		t.Fatalf("forward got %+v %v", f, err)
	}
}

func TestCleanRelRejectsEscapes(t *testing.T) {
	for _, p := range []string{"../x", "a/../../b", "a\\b", "./a"} {
		if _, err := CleanRel(p); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
	if r, err := CleanRel("/a/b.log"); err != nil || r != "a/b.log" {
		t.Errorf("got %q %v", r, err)
	}
}

func TestListRelative(t *testing.T) {
	m := newMem()
	now := time.Now()
	m.put("logs/a.log", []byte("x\n"), now)
	m.put("logs/sub/b.log", []byte("y\n"), now)
	m.put("other/c.log", []byte("z\n"), now)
	c := newTestConn(m, "logs/")
	l, err := c.List(context.Background(), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 2 || l.Entries[0].Path != "sub/" || !l.Entries[0].IsDir || l.Entries[1].Path != "a.log" {
		t.Fatalf("got %+v", l.Entries)
	}
}

func TestSearch(t *testing.T) {
	m := newMem()
	m.put("logs/a.log", []byte("ok\nERROR one\nok\n"), time.Now())
	m.put("logs/b.log.gz", gz([]byte("ERROR two\n")), time.Now())
	c := newTestConn(m, "logs")
	res, err := c.Search(context.Background(), connector.SearchRequest{Pattern: "ERROR"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 || res.Hits[0].Line != 2 || res.Hits[1].Path != "b.log.gz" || res.Truncated {
		t.Fatalf("got %+v", res)
	}
	res, _ = c.Search(context.Background(), connector.SearchRequest{Pattern: "ERR(OR)", Regex: true, MaxHits: 1})
	if len(res.Hits) != 1 || !res.Truncated {
		t.Fatalf("got %+v", res)
	}
}

type recEmitter struct {
	lines  []connector.Line
	states []string
}

func (r *recEmitter) Lines(l []connector.Line) { r.lines = append(r.lines, l...) }
func (r *recEmitter) HistoryEnd()              {}
func (r *recEmitter) Status(state, msg string) { r.states = append(r.states, state+": "+msg) }
func (r *recEmitter) texts() (out []string) {
	for _, l := range r.lines {
		out = append(out, l.Text)
	}
	return out
}

func TestTailStepAppendsCarryAndRotation(t *testing.T) {
	m := newMem()
	t0 := time.Now().Add(-time.Minute)
	m.put("logs/1.log", []byte("a\nb"), t0)
	c := newTestConn(m, "logs")
	em := &recEmitter{}
	tl := &tailer{c: c, emit: em, poll: time.Second, scanEvery: time.Second}
	ctx := context.Background()
	if err := tl.step(ctx); err != nil {
		t.Fatal(err)
	}
	// A brand-new target found while waiting is read from the start; "b" is carried.
	if strings.Join(em.texts(), ",") != "a" {
		t.Fatalf("got %v", em.texts())
	}
	m.put("logs/1.log", []byte("a\nbc\nd\n"), t0)
	if err := tl.step(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Join(em.texts(), ",") != "a,bc,d" {
		t.Fatalf("got %v", em.texts())
	}
	// Rotation: a newer object appears.
	m.put("logs/2.log", []byte("e\n"), t0.Add(time.Second))
	tl.lastScan = time.Time{}
	if err := tl.step(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Join(em.texts(), ",") != "a,bc,d,e" || em.lines[len(em.lines)-1].Instance != "logs/2.log" {
		t.Fatalf("got %v", em.texts())
	}
	found := false
	for _, s := range em.states {
		if strings.Contains(s, "following new object logs/2.log") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no rotation status in %v", em.states)
	}
}

func TestLeadingTime(t *testing.T) {
	if ts := leadingTime("2026-01-02T15:04:05.5Z GET /"); ts.IsZero() || ts.Nanosecond() != 500000000 {
		t.Fatalf("got %v", ts)
	}
	if !leadingTime("hello world, this is not a time").IsZero() {
		t.Fatal("parsed a non-time")
	}
}

func TestParsePollInterval(t *testing.T) {
	cases := map[any]time.Duration{nil: 5 * time.Second, float64(10): 10 * time.Second, "1": 2 * time.Second, "1m": time.Minute, "": 5 * time.Second}
	for in, want := range cases {
		if got := ParsePollInterval(in); got != want {
			t.Errorf("%v: got %v want %v", in, got, want)
		}
	}
}

func TestSourceName(t *testing.T) {
	if got := SourceName("My Bucket/logs/API--x"); got != "my-bucket-logs-api-x" {
		t.Fatalf("got %q", got)
	}
}
