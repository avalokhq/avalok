//go:build windows

package sources

import (
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// winEvent is one <Event> from `wevtutil qe /f:RenderedXml`.
type winEvent struct {
	System struct {
		Provider struct {
			Name string `xml:"Name,attr"`
		} `xml:"Provider"`
		EventID     string `xml:"EventID"`
		Level       int    `xml:"Level"`
		TimeCreated struct {
			SystemTime string `xml:"SystemTime,attr"`
		} `xml:"TimeCreated"`
		EventRecordID uint64 `xml:"EventRecordID"`
		Channel       string `xml:"Channel"`
		Computer      string `xml:"Computer"`
	} `xml:"System"`
	EventData struct {
		Data []struct {
			Name  string `xml:"Name,attr"`
			Value string `xml:",chardata"`
		} `xml:"Data"`
	} `xml:"EventData"`
	Rendering struct {
		Message string `xml:"Message"`
		Level   string `xml:"Level"`
	} `xml:"RenderingInfo"`
}

// parseWinEvents decodes a stream of concatenated <Event> elements.
func parseWinEvents(r io.Reader) ([]winEvent, error) {
	d := xml.NewDecoder(r)
	d.Strict = false
	var out []winEvent
	for {
		var ev winEvent
		err := d.Decode(&ev)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, ev)
	}
}

var levelNames = map[int]string{0: "Information", 1: "Critical", 2: "Error", 3: "Warning", 4: "Information", 5: "Verbose"}

func (ev *winEvent) line() connector.Line {
	lvl := ev.Rendering.Level
	if lvl == "" {
		lvl = levelNames[ev.System.Level]
	}
	msg := strings.TrimSpace(strings.ReplaceAll(ev.Rendering.Message, "\r\n", "\n"))
	if msg == "" {
		var parts []string
		for _, d := range ev.EventData.Data {
			if d.Name != "" {
				parts = append(parts, d.Name+"="+d.Value)
			} else if d.Value != "" {
				parts = append(parts, d.Value)
			}
		}
		msg = strings.Join(parts, " ")
	}
	l := connector.Line{
		Instance: ev.System.Channel,
		Text:     truncate(fmt.Sprintf("[%s] %s (%s): %s", lvl, ev.System.Provider.Name, ev.System.EventID, msg)),
	}
	if t, err := time.Parse(time.RFC3339Nano, ev.System.TimeCreated.SystemTime); err == nil {
		l.Time = t
	} else {
		l.Time = time.Now()
	}
	if ev.System.Level >= 1 && ev.System.Level <= 2 {
		l.Stream = "stderr"
	}
	return l
}

// eventLevel maps a level name or number to the most verbose level to include (1..5).
func eventLevel(s string) (int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return 0, true
	case "critical", "1":
		return 1, true
	case "error", "2":
		return 2, true
	case "warning", "warn", "3":
		return 3, true
	case "information", "info", "4":
		return 4, true
	case "verbose", "5":
		return 5, true
	}
	return 0, false
}

// eventXPath builds the wevtutil query.
func eventXPath(afterID uint64, provider string, maxLevel int) string {
	var conds []string
	if afterID > 0 {
		conds = append(conds, "(EventRecordID>"+strconv.FormatUint(afterID, 10)+")")
	}
	if provider != "" {
		conds = append(conds, "Provider[@Name='"+provider+"']")
	}
	if maxLevel > 0 {
		lv := []string{}
		if maxLevel >= 4 {
			lv = append(lv, "Level=0")
		}
		for i := 1; i <= maxLevel; i++ {
			lv = append(lv, "Level="+strconv.Itoa(i))
		}
		conds = append(conds, "("+strings.Join(lv, " or ")+")")
	}
	if len(conds) == 0 {
		return "*"
	}
	return "*[System[" + strings.Join(conds, " and ") + "]]"
}

// validEventName rejects names that could inject wevtutil options or XPath.
func validEventName(s string) bool {
	return !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "-") &&
		!strings.ContainsAny(s, "'\"[]<>\x00\r\n")
}
