package winrm

import "testing"

func TestCleanPath(t *testing.T) {
	ok := map[string]string{
		`c:/logs/app.log`:           `C:\logs\app.log`,
		`C:\logs\.\app.log`:         `C:\logs\app.log`,
		`C:\`:                       `C:\`,
		`\\srv\share\x.log`:         `\\srv\share\x.log`,
		`//srv/share/x.log`:         `\\srv\share\x.log`,
		`D:\inetpub\logs\LogFiles\`: `D:\inetpub\logs\LogFiles`,
	}
	for in, want := range ok {
		got, err := cleanPath(in)
		if err != nil || got != want {
			t.Errorf("cleanPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "logs\app.log", `C:logs`, `C:\a\..\b`, `\srv`, `\srv\share\x.log`, `\\srv`, `C:\a|b`, `C:\file.txt:stream`} {
		if _, err := cleanPath(bad); err == nil {
			t.Errorf("cleanPath(%q) accepted", bad)
		}
	}
}

func TestScope(t *testing.T) {
	s, err := newScope(`C:\logs\*.log`)
	if err != nil || s.raw != `C:\logs` || s.filter != "*.log" {
		t.Fatalf("newScope wildcard = %+v, %v", s, err)
	}
	if _, err := newScope(`C:\*\app.log`); err == nil {
		t.Error("wildcard in folder accepted")
	}
	if !matchName("*.LOG", "u_ex240101.log") || matchName("*.log", "x.txt") {
		t.Error("matchName")
	}
	if !under(`C:\Logs\a\b.log`, `c:\logs`) || under(`C:\logs2\x`, `C:\logs`) || !under(`C:\x`, `C:\`) {
		t.Error("under")
	}
	if parentOf(`C:\x`) != `C:\` || baseOf(`C:\a\b.log`) != "b.log" {
		t.Error("parentOf/baseOf")
	}
}

func TestEventLine(t *testing.T) {
	rid, l, ok := eventLine("42 1700000000000 2 1000 QXBw aGVsbG8NCndvcmxk")
	if !ok || rid != 42 || l.Instance != "App" || l.Text != "[Error] App (event 1000): hello\nworld" || l.Time.IsZero() {
		t.Fatalf("eventLine = %d %+v %v", rid, l, ok)
	}
}
