package sources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/avalokhq/avalok/internal/model"
)

func TestPodBase(t *testing.T) {
	cases := map[string]string{
		"checkout-7d9f8c6b5-x2k9p": "checkout", // Deployment
		"fluentd-x7k2p":            "fluentd",  // DaemonSet
		"postgres-0":               "postgres", // StatefulSet
		"migrate-28374651-abcde":   "migrate",  // CronJob
		"standalone":               "standalone",
	}
	for pod, want := range cases {
		if got := podBase(pod); got != want {
			t.Errorf("podBase(%q) = %q, want %q", pod, got, want)
		}
	}
}

func TestRotatedNames(t *testing.T) {
	for name, want := range map[string]bool{
		"syslog": false, "app.log": false, "syslog.1": true, "syslog.2.gz": true,
		"app.log-20261219": true, "app.log-20261219.gz": true, "old.gz": true, "access_log": false,
	} {
		if got := rotated.MatchString(name); got != want {
			t.Errorf("rotated(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSourceName(t *testing.T) {
	for in, want := range map[string]string{"nginx.service": "nginx", "Access.LOG": "access", "my app.log": "my-app"} {
		if got := sourceName(in); got != want {
			t.Errorf("sourceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExploreFilesStaysInAllowList(t *testing.T) {
	root := t.TempDir()
	logs := filepath.Join(root, "logs")
	secret := filepath.Join(root, "secret")
	for _, d := range []string{filepath.Join(logs, "nginx"), secret} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(logs, "app.log"), filepath.Join(logs, "app.log.1"), filepath.Join(secret, "key")} {
		if err := os.WriteFile(f, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &Allow{Files: []string{filepath.Join(logs, "**")}}
	a.Normalize()
	ctx := context.Background()

	cats, err := Explore(ctx, a, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) == 0 || cats[0].Path != "files" {
		t.Fatalf("root = %+v, want the files category first", cats)
	}

	roots, err := Explore(ctx, a, "files")
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0].Path != "files:"+logs {
		t.Fatalf("file roots = %+v, want only %s", roots, logs)
	}

	items, err := Explore(ctx, a, "files:"+logs)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
		if it.Leaf && (it.Suggested == nil || it.Suggested.Kind != model.SourceFile) {
			t.Errorf("%s: leaf without a file source suggestion", it.Name)
		}
	}
	want := []string{"Newest file in logs", "nginx", "app.log"} // app.log.1 is a rotated copy
	if len(names) != len(want) {
		t.Fatalf("items = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("items = %v, want %v", names, want)
		}
	}

	if _, err := Explore(ctx, a, "files:"+secret); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("listing a folder outside the allow-list: err = %v, want ErrNotAllowed", err)
	}
	if _, err := Explore(ctx, a, "journald"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("journald without allow.journald: err = %v, want ErrNotAllowed", err)
	}
}

func TestExploreEventLogChannels(t *testing.T) {
	if runtime.GOOS != "windows" {
		a := &Allow{EventLog: []string{"*", "application", "Microsoft-Windows-PowerShell/Operational"}}
		items := exploreEventLog(a)
		if len(items) != 4 { // Application, System, Setup, PowerShell (application de-duplicated)
			t.Fatalf("channels = %+v", items)
		}
	}
}
