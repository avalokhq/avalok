//go:build windows

package sources

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// iisSource tails the newest W3C log file of an IIS site and browses its log directory.
//
// Config: site (site name or numeric id; optional when the server hosts exactly one site).
// The directory comes from %windir%\System32\inetsrv\config\applicationHost.config (the site's
// own <logFile directory>, else <siteDefaults>), defaulting to
// %SystemDrive%\inetpub\logs\LogFiles, plus \W3SVC<id>.
type iisSource struct {
	env    Env
	site   string
	logDir string
	guard  *pathGuard
}

type appHostConfig struct {
	Sites struct {
		Sites []struct {
			Name    string `xml:"name,attr"`
			ID      string `xml:"id,attr"`
			LogFile *struct {
				Directory string `xml:"directory,attr"`
			} `xml:"logFile"`
		} `xml:"site"`
		Defaults struct {
			LogFile struct {
				Directory string `xml:"directory,attr"`
			} `xml:"logFile"`
		} `xml:"siteDefaults"`
	} `xml:"system.applicationHost>sites"`
}

const iisDefaultLogRoot = `%SystemDrive%\inetpub\logs\LogFiles`

var winEnvRef = regexp.MustCompile(`%([A-Za-z0-9_()]+)%`)

// expandWinEnv expands %VAR% references.
func expandWinEnv(s string) string {
	return winEnvRef.ReplaceAllStringFunc(s, func(m string) string {
		if v := os.Getenv(strings.Trim(m, "%")); v != "" {
			return v
		}
		if strings.EqualFold(m, "%SystemDrive%") {
			return "C:"
		}
		return m
	})
}

// resolveIISLogDir finds the log directory of site (name or id) in applicationHost.config.
// It returns the site id too.
func resolveIISLogDir(r io.Reader, site string) (dir, id string, err error) {
	var cfg appHostConfig
	if err := xml.NewDecoder(r).Decode(&cfg); err != nil {
		return "", "", fmt.Errorf("parsing applicationHost.config: %w", err)
	}
	sites := cfg.Sites.Sites
	idx := -1
	switch {
	case site == "" && len(sites) == 1:
		idx = 0
	case site == "":
		names := make([]string, 0, len(sites))
		for _, s := range sites {
			names = append(names, s.Name)
		}
		return "", "", invalidConfig("site is required; this server hosts: %s", strings.Join(names, ", "))
	default:
		for i, s := range sites {
			if strings.EqualFold(s.Name, site) || s.ID == site {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return "", "", notFound("IIS site %q", site)
	}
	s := sites[idx]
	root := cfg.Sites.Defaults.LogFile.Directory
	if s.LogFile != nil && s.LogFile.Directory != "" {
		root = s.LogFile.Directory
	}
	if root == "" {
		root = iisDefaultLogRoot
	}
	return filepath.Join(expandWinEnv(root), "W3SVC"+s.ID), s.ID, nil
}

func newIISAt(cfgPath string, cfg map[string]any, env Env) (*iisSource, error) {
	site := strings.TrimSpace(cfgString(cfg, "site"))
	var dir string
	f, err := os.Open(cfgPath)
	switch {
	case err == nil:
		defer f.Close()
		if dir, _, err = resolveIISLogDir(f, site); err != nil {
			return nil, err
		}
	case site != "" && isNumeric(site):
		// Without access to applicationHost.config a numeric id still maps to the default layout.
		dir = filepath.Join(expandWinEnv(iisDefaultLogRoot), "W3SVC"+site)
	default:
		return nil, fmt.Errorf("cannot read %s (%v); give the site id instead of its name", cfgPath, err)
	}
	dir = filepath.Clean(dir)
	s := &iisSource{env: env, site: site, logDir: dir}
	s.guard = &pathGuard{
		permit:     func(p string, _ bool) bool { return under(dir, p) },
		permitReal: func(p string, _ bool) bool { return under(dir, p) },
	}
	return s, nil
}

func isNumeric(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func (s *iisSource) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	t := &tailSet{
		guard:    s.guard,
		max:      1,
		interval: 2 * time.Second,
		newDec:   func(p string) decoder { return plainDecoder(filepath.Base(p)) },
		resolve: func() ([]string, error) {
			return listFollowable(s.logDir, s.guard.permit, func(n string) bool {
				return strings.HasSuffix(strings.ToLower(n), ".log")
			}), nil
		},
	}
	if opts.Path != "" {
		p := opts.Path
		if !isAbs(p) {
			p = filepath.Join(s.logDir, p)
		}
		p = filepath.Clean(p)
		if !s.guard.permit(p, false) {
			return notAllowed("%s is outside the site's log directory", opts.Path)
		}
		t.max, t.interval = 0, 0
		t.resolve = func() ([]string, error) { return []string{p}, nil }
	}
	return t.run(ctx, opts, emit)
}

func (s *iisSource) Check(ctx context.Context) model.Status {
	if _, err := s.guard.resolveDir(s.logDir); err != nil {
		return statusDown(err)
	}
	files := listFollowable(s.logDir, s.guard.permit, nil)
	if len(files) == 0 {
		return statusDegraded("no log files in " + s.logDir + " yet")
	}
	return statusOK("logging to " + s.logDir)
}

func (s *iisSource) Browser() connector.Browser {
	return &fsBrowser{root: s.logDir, guard: s.guard}
}
