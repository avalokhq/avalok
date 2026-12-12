package sources

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// journalEntry is the subset of `journalctl -o json` fields the agent uses.
type journalEntry struct {
	Cursor     string          `json:"__CURSOR"`
	Realtime   string          `json:"__REALTIME_TIMESTAMP"`
	Message    json.RawMessage `json:"MESSAGE"`
	Unit       string          `json:"_SYSTEMD_UNIT"`
	UserUnit   string          `json:"_SYSTEMD_USER_UNIT"`
	Identifier string          `json:"SYSLOG_IDENTIFIER"`
	Comm       string          `json:"_COMM"`
	Priority   string          `json:"PRIORITY"`
	Transport  string          `json:"_TRANSPORT"`
}

// parseJournalLine decodes one JSON line. MESSAGE may be a string, a byte array (binary or
// non-UTF-8 messages) or null.
func parseJournalLine(b []byte) (connector.Line, string, bool) {
	var e journalEntry
	if err := json.Unmarshal(b, &e); err != nil {
		return connector.Line{}, "", false
	}
	l := connector.Line{Text: truncate(journalMessage(e.Message))}
	if us, err := strconv.ParseInt(e.Realtime, 10, 64); err == nil {
		l.Time = time.UnixMicro(us)
	} else {
		l.Time = time.Now()
	}
	switch {
	case e.Unit != "":
		l.Instance = e.Unit
	case e.UserUnit != "":
		l.Instance = e.UserUnit
	case e.Identifier != "":
		l.Instance = e.Identifier
	default:
		l.Instance = e.Comm
	}
	if e.Transport == "stdout" {
		l.Stream = "stdout"
	}
	return l, e.Cursor, true
}

func journalMessage(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var nums []int
	if json.Unmarshal(raw, &nums) == nil {
		bs := make([]byte, len(nums))
		for i, n := range nums {
			bs[i] = byte(n)
		}
		return strings.ToValidUTF8(string(bs), "�")
	}
	return string(raw)
}

// journalPriority accepts a syslog level name or number ("err", "3", "warning").
func journalPriority(p string) (string, bool) {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" {
		return "", true
	}
	names := []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
	alias := map[string]string{"error": "err", "warn": "warning", "critical": "crit", "emergency": "emerg"}
	if a, ok := alias[p]; ok {
		p = a
	}
	for i, n := range names {
		if p == n || p == strconv.Itoa(i) {
			return strconv.Itoa(i), true
		}
	}
	return "", false
}

// validJournalArg rejects values that journalctl could read as options.
func validJournalArg(s string) bool {
	return !strings.HasPrefix(s, "-") && !strings.ContainsAny(s, "\x00\n")
}
