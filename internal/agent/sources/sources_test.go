package sources

import (
	"runtime"
	"strings"
	"testing"
)

func TestFileAllowedGlobs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix paths")
	}
	a := &Allow{Files: []string{"/var/log/**", "/opt/app/logs/*.log"}}
	a.Normalize()
	cases := map[string]bool{
		"/var/log/syslog":            true,
		"/var/log/nginx/access.log":  true,
		"/var/log/../../etc/shadow":  false,
		"/opt/app/logs/a.log":        true,
		"/opt/app/logs/sub/a.log":    false,
		"/opt/app/logs/a.txt":        false,
		"/etc/passwd":                false,
		"relative/var/log/x":         false,
		"/var/logs/not-the-same-dir": false,
	}
	for p, want := range cases {
		if got := a.FileAllowed(p); got != want {
			t.Errorf("FileAllowed(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestLastLinesRange(t *testing.T) {
	data := "a\nbb\nccc\ndddd\n"
	r := strings.NewReader(data)
	start, end, err := lastLinesRange(r, int64(len(data)), 2, true, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if got := data[start:end]; got != "ccc\ndddd\n" {
		t.Fatalf("last 2 lines = %q", got)
	}
	// Partial trailing line is excluded when complete=true.
	data2 := data + "partial"
	r2 := strings.NewReader(data2)
	start, end, err = lastLinesRange(r2, int64(len(data2)), 1, true, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if got := data2[start:end]; got != "dddd\n" {
		t.Fatalf("last complete line = %q", got)
	}
}

func TestCRIDecoderJoinsPartials(t *testing.T) {
	dec := criDecoder("pod/c")
	if _, ok := dec("2026-01-02T03:04:05.000000001Z stdout P hello ", true); ok {
		t.Fatal("partial line emitted")
	}
	l, ok := dec("2026-01-02T03:04:05.000000002Z stdout F world", true)
	if !ok || l.Text != "hello world" || l.Stream != "stdout" || l.Instance != "pod/c" {
		t.Fatalf("got %+v ok=%v", l, ok)
	}
}

func TestParseJournalLine(t *testing.T) {
	l, cursor, ok := parseJournalLine([]byte(`{"__CURSOR":"c1","__REALTIME_TIMESTAMP":"1700000000000000","MESSAGE":[104,105],"_SYSTEMD_UNIT":"nginx.service"}`))
	if !ok || cursor != "c1" || l.Text != "hi" || l.Instance != "nginx.service" || l.Time.Unix() != 1700000000 {
		t.Fatalf("got %+v cursor=%q ok=%v", l, cursor, ok)
	}
}

func TestUnitAllowed(t *testing.T) {
	a := &Allow{Journald: JournaldAllow{Units: []string{"nginx", "app-*.service"}}}
	for unit, want := range map[string]bool{
		"nginx":           true,
		"nginx.service":   true,
		"app-x.service":   true,
		"sshd.service":    false,
		"nginx-x.service": false,
	} {
		if got := a.UnitAllowed(unit); got != want {
			t.Errorf("UnitAllowed(%q) = %v, want %v", unit, got, want)
		}
	}
}
