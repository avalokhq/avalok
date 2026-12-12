package ssh

import "testing"

func TestJournalLine(t *testing.T) {
	l, cur, ok := journalLine(`{"__CURSOR":"s=1","__REALTIME_TIMESTAMP":"1700000000000000","SYSLOG_IDENTIFIER":"sshd","MESSAGE":[104,105]}`)
	if !ok || cur != "s=1" || l.Text != "hi" || l.Instance != "sshd" || l.Time.IsZero() {
		t.Fatalf("journalLine = %+v %q %v", l, cur, ok)
	}
}

func TestParseTS(t *testing.T) {
	l := parseTS("2024-01-02T15:04:05.123456789Z hello world", "stderr", "api")
	if l.Text != "hello world" || l.Stream != "stderr" || l.Time.IsZero() {
		t.Fatalf("parseTS = %+v", l)
	}
	if l := parseTS("no timestamp", "stdout", "api"); l.Text != "no timestamp" || !l.Time.IsZero() {
		t.Fatalf("parseTS plain = %+v", l)
	}
}

func TestStripRotation(t *testing.T) {
	for in, want := range map[string]string{"app.log.1": "app.log", "app.log.2.gz": "app.log", "syslog-20240101.gz": "syslog", "app.log": "app.log"} {
		if got := stripRotation(in); got != want {
			t.Errorf("stripRotation(%q) = %q, want %q", in, got, want)
		}
	}
}
