package kubernetes

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"sort"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	k8s "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"

	"github.com/avalokhq/avalok/internal/connector"
)

const (
	flushInterval     = 100 * time.Millisecond
	maxBatch          = 500
	maxLineBytes      = 256 << 10
	minHistoryPerPod  = 50
	historyParallel   = 8
	backoffMin        = time.Second
	backoffMax        = 30 * time.Second
	idleRecheck       = 30 * time.Second
	resyncInterval    = 30 * time.Second
	removeGrace       = 30 * time.Second
	failuresBeforeMsg = 3
	defaultContainer  = "kubectl.kubernetes.io/default-container"
)

// Tail implements connector.Tailer. It follows every pod the workload owns, as pods come and go.
func (w *workloadConnector) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	c := w.cluster
	cs, err := c.client(ctx)
	if err != nil {
		return err
	}
	match, err := resolveMatcher(ctx, cs, w.ref)
	if err != nil {
		return err
	}
	inf, rel, err := c.podInformer(ctx, cs, w.ref.Namespace)
	if err != nil {
		return err
	}
	defer rel()

	t := &tail{
		cs:      cs,
		ns:      w.ref.Namespace,
		ref:     w.ref,
		match:   match,
		lister:  inf.lister.Pods(w.ref.Namespace),
		slots:   c.slots,
		emit:    emit,
		start:   time.Now(),
		lines:   make(chan connector.Line, 4*maxBatch),
		dirty:   make(chan struct{}, 1),
		touched: map[types.UID]bool{},
		pods:    map[types.UID]*podFollow{},
	}
	return t.run(ctx, opts, inf.informer)
}

// tail is one running Tail call.
type tail struct {
	cs     k8s.Interface
	ns     string
	ref    workloadRef
	match  podMatcher
	lister corelisters.PodNamespaceLister
	slots  chan struct{}
	emit   connector.Emitter
	start  time.Time
	lines  chan connector.Line
	dirty  chan struct{}

	mu      sync.Mutex
	touched map[types.UID]bool // pods changed since the last reconcile
	all     bool               // poke every stream on the next reconcile

	pods     map[types.UID]*podFollow // owned by the run loop
	wg       sync.WaitGroup
	slotNote sync.Once
}

// podFollow holds the streams of one pod.
type podFollow struct {
	name    string
	cancel  context.CancelFunc
	streams []*stream
}

// stream follows one container of one pod. after/atAfter are the timestamp of the last line
// delivered and how many lines carried exactly that timestamp, used to resume without
// duplicates (SinceTime has second precision).
type stream struct {
	pod       string
	uid       types.UID
	container string
	instance  string
	after     time.Time
	atAfter   int
	tailZero  bool // first connect starts at the end of the log (live mode)
	wake      chan struct{}
}

func (t *tail) run(ctx context.Context, opts connector.TailOptions, informer cache.SharedIndexInformer) error {
	initial := t.list()
	var streams []*stream
	for _, p := range initial {
		pf := t.newPodFollow(p)
		t.pods[p.UID] = pf
		streams = append(streams, pf.streams...)
	}
	if opts.Mode == connector.TailRecent && opts.HistoryLines > 0 {
		t.history(ctx, streams, opts.HistoryLines)
	} else {
		for _, p := range initial {
			for _, s := range t.pods[p.UID].streams {
				// Running containers start at the end of their log; containers that have not
				// started yet are read from the tail start so their first lines are kept.
				_, started, _ := containerState(p, s.container)
				s.tailZero, s.after = started, t.start
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if opts.Mode == connector.TailRecent {
		t.emit.HistoryEnd()
	}
	if len(initial) == 0 {
		t.emit.Status("live", fmt.Sprintf("no pods of %s yet; waiting for them to start", t.ref))
	} else {
		t.emit.Status("live", fmt.Sprintf("following %d pods of %s", len(initial), t.ref))
	}

	runCtx, cancelAll := context.WithCancel(ctx)
	defer func() {
		cancelAll()
		t.wg.Wait()
	}()
	for _, p := range initial {
		t.startPod(runCtx, t.pods[p.UID])
	}

	reg, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    t.onPod,
		UpdateFunc: func(_, obj any) { t.onPod(obj) },
		DeleteFunc: t.onPod,
	})
	if err != nil {
		return fmt.Errorf("watching pods: %w", err)
	}
	defer func() { _ = informer.RemoveEventHandler(reg) }()

	flush := time.NewTicker(flushInterval)
	defer flush.Stop()
	resync := time.NewTicker(resyncInterval)
	defer resync.Stop()
	batch := make([]connector.Line, 0, maxBatch)
	send := func() {
		if len(batch) > 0 {
			t.emit.Lines(batch)
			batch = make([]connector.Line, 0, maxBatch)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case l := <-t.lines:
			batch = append(batch, l)
			if len(batch) >= maxBatch {
				send()
			}
		case <-flush.C:
			send()
		case <-t.dirty:
			t.reconcile(runCtx)
		case <-resync.C:
			t.mu.Lock()
			t.all = true
			t.mu.Unlock()
			t.reconcile(runCtx)
		}
	}
}

// onPod runs on the informer goroutine; it only records the change for the run loop.
func (t *tail) onPod(obj any) {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	p, ok := obj.(*corev1.Pod)
	if !ok {
		return
	}
	t.mu.Lock()
	t.touched[p.UID] = true
	t.mu.Unlock()
	select {
	case t.dirty <- struct{}{}:
	default:
	}
}

// list returns the pods currently belonging to the source.
func (t *tail) list() []*corev1.Pod {
	sel := t.match.selector
	if sel == nil || t.match.podName != "" {
		sel = labels.Everything()
	}
	all, err := t.lister.List(sel)
	if err != nil {
		return nil
	}
	out := all[:0]
	for _, p := range all {
		if t.match.matches(p) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// reconcile starts streams for new pods, stops those of departed pods and wakes the streams of
// changed pods so they notice restarts and terminations.
func (t *tail) reconcile(ctx context.Context) {
	t.mu.Lock()
	touched, all := t.touched, t.all
	t.touched, t.all = map[types.UID]bool{}, false
	t.mu.Unlock()

	current := t.list()
	seen := make(map[types.UID]bool, len(current))
	for _, p := range current {
		seen[p.UID] = true
		pf := t.pods[p.UID]
		if pf == nil {
			pf = t.newPodFollow(p)
			if p.CreationTimestamp.Time.Before(t.start) {
				// It existed before the tail started but only matches now: don't replay its log.
				for _, s := range pf.streams {
					s.after = t.start
				}
			}
			t.pods[p.UID] = pf
			t.startPod(ctx, pf)
			t.emit.Status("live", "pod "+p.Name+" started")
			continue
		}
		if all || touched[p.UID] {
			pf.poke()
		}
	}
	for uid, pf := range t.pods {
		if seen[uid] {
			continue
		}
		delete(t.pods, uid)
		// Let streams drain their last lines; they exit on their own once they see the pod gone.
		pf.poke()
		time.AfterFunc(removeGrace, pf.cancel)
		t.emit.Status("live", "pod "+pf.name+" terminated")
	}
}

func (pf *podFollow) poke() {
	for _, s := range pf.streams {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// newPodFollow picks the containers to read for a pod.
func (t *tail) newPodFollow(p *corev1.Pod) *podFollow {
	pf := &podFollow{name: p.Name, cancel: func() {}}
	names := containerNames(p, t.ref)
	total := len(p.Spec.Containers) + len(p.Spec.InitContainers)
	for _, c := range names {
		inst := p.Name
		if t.ref.AllContainers && total > 1 {
			inst = p.Name + "/" + c
		}
		pf.streams = append(pf.streams, &stream{pod: p.Name, uid: p.UID, container: c, instance: inst, wake: make(chan struct{}, 1)})
	}
	return pf
}

// containerNames returns the containers of p a source reads.
func containerNames(p *corev1.Pod, ref workloadRef) []string {
	has := func(name string) bool {
		for _, c := range p.Spec.Containers {
			if c.Name == name {
				return true
			}
		}
		for _, c := range p.Spec.InitContainers {
			if c.Name == name {
				return true
			}
		}
		return false
	}
	switch {
	case ref.Container != "":
		if has(ref.Container) {
			return []string{ref.Container}
		}
		return nil
	case ref.AllContainers:
		var out []string
		for _, c := range p.Spec.InitContainers {
			out = append(out, c.Name)
		}
		for _, c := range p.Spec.Containers {
			out = append(out, c.Name)
		}
		return out
	}
	if d := p.Annotations[defaultContainer]; d != "" && has(d) {
		return []string{d}
	}
	if len(p.Spec.Containers) > 0 {
		return []string{p.Spec.Containers[0].Name}
	}
	return nil
}

func (t *tail) startPod(ctx context.Context, pf *podFollow) {
	pctx, cancel := context.WithCancel(ctx)
	pf.cancel = cancel
	for _, s := range pf.streams {
		t.wg.Add(1)
		go t.follow(pctx, s)
	}
}

// getPod returns the stream's pod while it still exists and belongs to the source.
func (t *tail) getPod(s *stream) *corev1.Pod {
	p, err := t.lister.Get(s.pod)
	if err != nil || p.UID != s.uid || !t.match.matches(p) {
		return nil
	}
	return p
}

// containerState returns the container's ID and whether it has started / has terminated.
func containerState(p *corev1.Pod, name string) (id string, started, terminated bool) {
	for _, list := range [][]corev1.ContainerStatus{p.Status.ContainerStatuses, p.Status.InitContainerStatuses} {
		for _, cs := range list {
			if cs.Name != name {
				continue
			}
			switch {
			case cs.State.Running != nil:
				return cs.ContainerID, true, false
			case cs.State.Terminated != nil:
				return cs.ContainerID, true, true
			}
			return cs.ContainerID, false, false
		}
	}
	return "", false, false
}

// follow streams one container until its pod is gone or ctx ends, re-following restarts and
// reconnecting transient breaks with backoff.
func (t *tail) follow(ctx context.Context, s *stream) {
	defer t.wg.Done()
	delay := backoffMin
	failures := 0
	lastID := ""
	finished := false
	for ctx.Err() == nil {
		p := t.getPod(s)
		if p == nil {
			return
		}
		id, started, _ := containerState(p, s.container)
		if !started {
			if !wait(ctx, s.wake, idleRecheck) {
				return
			}
			continue
		}
		if finished && id == lastID {
			// Nothing more to read until the container restarts or the pod goes away.
			if !wait(ctx, s.wake, 0) {
				return
			}
			continue
		}
		if lastID != "" && id != lastID {
			t.emit.Status("live", "container "+s.pod+"/"+s.container+" restarted")
		}
		lastID, finished = id, false

		n, err := t.read(ctx, s)
		if ctx.Err() != nil {
			return
		}
		if n > 0 {
			delay, failures = backoffMin, 0
		}
		p = t.getPod(s)
		if p == nil {
			return
		}
		if nowID, _, term := containerState(p, s.container); err == nil && term && nowID == lastID {
			finished = true
			continue
		}
		// EOF on a running container, or an error: a transient break. Retry with backoff.
		if err != nil {
			failures++
			if failures == failuresBeforeMsg {
				t.emit.Status("reconnecting", fmt.Sprintf("%s/%s: %v", s.pod, s.container, err))
			}
		}
		if !wait(ctx, s.wake, jitter(delay)) {
			return
		}
		delay = min(delay*2, backoffMax)
	}
}

// wait blocks until woken, d elapses (d > 0) or ctx ends. It returns false when ctx ended.
func wait(ctx context.Context, wake <-chan struct{}, d time.Duration) bool {
	var timer <-chan time.Time
	if d > 0 {
		tm := time.NewTimer(d)
		defer tm.Stop()
		timer = tm.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-wake:
	case <-timer:
	}
	return true
}

func jitter(d time.Duration) time.Duration {
	return d/2 + rand.N(d/2+1)
}

// read opens one follow stream and delivers lines until it ends. It returns the number of
// lines delivered and nil on EOF.
func (t *tail) read(ctx context.Context, s *stream) (int, error) {
	select {
	case t.slots <- struct{}{}:
	default:
		t.slotNote.Do(func() {
			t.emit.Status("live", fmt.Sprintf("waiting for a free log stream (at most %d per cluster)", cap(t.slots)))
		})
		select {
		case t.slots <- struct{}{}:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	defer func() { <-t.slots }()

	// Drop wake-ups that happened before this connect.
	select {
	case <-s.wake:
	default:
	}
	o := &corev1.PodLogOptions{Container: s.container, Follow: true, Timestamps: true}
	filter, skip := false, 0
	if s.tailZero {
		zero := int64(0)
		o.TailLines = &zero
	} else if !s.after.IsZero() {
		since := metav1.NewTime(s.after)
		o.SinceTime = &since
		filter, skip = true, s.atAfter
	}
	rc, err := t.cs.CoreV1().Pods(t.ns).GetLogs(s.pod, o).Stream(ctx)
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	s.tailZero = false

	br := bufio.NewReaderSize(rc, 64<<10)
	n := 0
	for {
		raw, rerr := readLine(br, maxLineBytes)
		if rerr == nil || len(raw) > 0 {
			ts, text, ok := parseLine(raw)
			if ok {
				if filter {
					if ts.Before(s.after) {
						continue
					}
					if ts.Equal(s.after) && skip > 0 {
						skip--
						continue
					}
				}
				if ts.Equal(s.after) {
					s.atAfter++
				} else if ts.After(s.after) {
					s.after, s.atAfter = ts, 1
				}
			}
			select {
			case t.lines <- connector.Line{Time: ts, Instance: s.instance, Text: text}:
				n++
			case <-ctx.Done():
				return n, ctx.Err()
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return n, nil
			}
			return n, rerr
		}
	}
}

// history fetches the last lines of every stream, emits them merged by time and records where
// each stream must resume.
func (t *tail) history(ctx context.Context, streams []*stream, total int) {
	if len(streams) == 0 {
		return
	}
	per := max(total/len(streams), minHistoryPerPod)
	results := make([][]connector.Line, len(streams))
	sem := make(chan struct{}, historyParallel)
	var wg sync.WaitGroup
	for i, s := range streams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			results[i] = t.fetchHistory(ctx, s, int64(per))
		}()
	}
	wg.Wait()

	var merged []connector.Line
	for _, r := range results {
		merged = append(merged, r...)
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Time.Before(merged[j].Time) })
	if len(merged) > total {
		merged = merged[len(merged)-total:]
	}
	for len(merged) > 0 {
		n := min(len(merged), maxBatch)
		t.emit.Lines(merged[:n:n])
		merged = merged[n:]
	}
}

// fetchHistory reads the last n lines of one container and sets the stream's resume point.
func (t *tail) fetchHistory(ctx context.Context, s *stream, n int64) []connector.Line {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// Unless history succeeds, follow from the tail start rather than replaying the whole log.
	s.after, s.atAfter = t.start, 0
	rc, err := t.cs.CoreV1().Pods(t.ns).GetLogs(s.pod, &corev1.PodLogOptions{
		Container: s.container, Timestamps: true, TailLines: &n,
	}).Stream(ctx)
	if err != nil {
		return nil
	}
	defer rc.Close()
	var (
		out     []connector.Line
		last    time.Time
		atLast  int
		dated   bool
		br      = bufio.NewReaderSize(rc, 64<<10)
		readErr error
	)
	for readErr == nil {
		var raw []byte
		raw, readErr = readLine(br, maxLineBytes)
		if readErr != nil && len(raw) == 0 {
			break
		}
		ts, text, ok := parseLine(raw)
		if ok {
			dated = true
			if ts.Equal(last) {
				atLast++
			} else if ts.After(last) {
				last, atLast = ts, 1
			}
		}
		out = append(out, connector.Line{Time: ts, Instance: s.instance, Text: text})
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return out // partial: keep resuming from the tail start
	}
	switch {
	case dated:
		s.after, s.atAfter = last, atLast
	case len(out) == 0:
		// The log was empty: follow it from the beginning.
		s.after, s.atAfter = time.Time{}, 0
	}
	return out
}

// readLine reads one line without its line ending, keeping at most limit bytes of it.
func readLine(br *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if room := limit - len(buf); room > 0 {
			buf = append(buf, chunk[:min(len(chunk), room)]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		buf = bytes.TrimRight(buf, "\r\n")
		return buf, err
	}
}

// parseLine splits a kubelet log line ("<RFC3339Nano> <text>") into time and text. Lines
// without a valid timestamp keep their full text and get the receive time.
func parseLine(raw []byte) (time.Time, string, bool) {
	head, rest, found := bytes.Cut(raw, []byte{' '})
	if ts, err := time.Parse(time.RFC3339Nano, string(head)); err == nil {
		if !found {
			rest = nil
		}
		return ts, string(rest), true
	}
	return time.Now(), string(raw), false
}
