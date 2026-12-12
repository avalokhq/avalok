//go:build linux

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/avalokhq/avalok/internal/agent"
	"github.com/avalokhq/avalok/internal/agent/install"
)

const (
	unitPath    = "/etc/systemd/system/avalok-agent.service"
	defaultUser = "avalok-agent"
)

func requireRoot() error {
	if os.Geteuid() != 0 {
		return errors.New("this command must run as root (sudo)")
	}
	return nil
}

func requireSystemd() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl not found: this host does not use systemd; run `avalok-agent run --config <file>` under your init system")
	}
	if fi, err := os.Stat("/run/systemd/system"); err != nil || !fi.IsDir() {
		return errors.New("systemd is not running (no /run/systemd/system); run `avalok-agent run --config <file>` under your init system")
	}
	return nil
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ensureUser returns uid/gid of the service user, creating avalok-agent when missing.
func ensureUser(name string) (int, int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		var unknown user.UnknownUserError
		if !errors.As(err, &unknown) || name != defaultUser {
			return 0, 0, fmt.Errorf("service user %q: %w", name, err)
		}
		shell := "/usr/sbin/nologin"
		if _, err := os.Stat(shell); err != nil {
			shell = "/sbin/nologin"
		}
		out, cerr := exec.Command("useradd", "--system", "--no-create-home", "--home-dir", "/var/lib/avalok-agent",
			"--shell", shell, "--comment", "Avalok agent", name).CombinedOutput()
		if cerr != nil {
			return 0, 0, fmt.Errorf("creating user %s: %v: %s (create it yourself or use --user root)", name, cerr, strings.TrimSpace(string(out)))
		}
		fmt.Printf("created system user %s\n", name)
		if u, err = user.Lookup(name); err != nil {
			return 0, 0, err
		}
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return uid, gid, nil
}

func installService(o installOpts) error {
	if err := requireRoot(); err != nil {
		return err
	}
	if err := requireSystemd(); err != nil {
		return err
	}
	cfg := o.Config
	if cfg.StateSecret != "" {
		return errors.New("state_secret is for cluster mode in Kubernetes; use the Helm chart there instead of `install`")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	name := o.User
	if name == "" {
		name = defaultUser
	}
	root := name == "root"
	uid, gid := 0, 0
	group := "root"
	if !root {
		if uid, gid, err = ensureUser(name); err != nil {
			return err
		}
		if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil {
			group = g.Name
		}
	}

	// Supplementary groups that exist on this host. docker is root-equivalent, so it is only
	// granted when the allow-list enables Docker.
	var groups []string
	want := []string{"adm", "systemd-journal"}
	if cfg.Allow.Docker {
		want = append(want, "docker")
	}
	for _, g := range want {
		if _, err := user.LookupGroup(g); err == nil {
			groups = append(groups, g)
		}
	}

	// State directory: owned by the service user, private.
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(cfg.StateDir, 0o700); err != nil {
		return err
	}
	if err := chownTree(cfg.StateDir, uid, gid); err != nil {
		return err
	}
	// Config: root-owned, readable by the service group.
	if cfgPath := o.ConfigPath; cfgPath != "" {
		if err := os.Chown(cfgPath, 0, gid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		_ = os.Chmod(cfgPath, 0o640)
	}

	unit, err := install.Unit(install.UnitParams{
		Binary:     exe,
		ConfigPath: o.ConfigPath,
		EnvFile:    filepath.Join(filepath.Dir(o.ConfigPath), "agent.env"),
		StateDir:   cfg.StateDir,
		User:       name,
		Group:      group,
		Groups:     strings.Join(groups, " "),
		Root:       root,
	})
	if err != nil {
		return err
	}
	if err := agent.WriteFileAtomic(unitPath, unit, 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if err := systemctl("enable", serviceName); err != nil {
		return err
	}
	fmt.Printf("installed %s (user %s", unitPath, name)
	if len(groups) > 0 {
		fmt.Printf(", groups %s", strings.Join(groups, ","))
	}
	fmt.Println(")")
	return nil
}

func chownTree(dir string, uid, gid int) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

func startService() error {
	if err := requireSystemd(); err != nil {
		return err
	}
	return systemctl("restart", serviceName)
}

func uninstallService(cfgPath string, cfg *agent.Config, purge bool) error {
	if err := requireRoot(); err != nil {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = systemctl("disable", "--now", serviceName)
	}
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = systemctl("daemon-reload")
	}
	fmt.Println("service removed")
	if !purge {
		return nil
	}
	stateDir := agent.DefaultStateDir()
	if cfg != nil {
		stateDir = cfg.StateDir
	}
	for _, p := range []string{stateDir, filepath.Dir(cfgPath)} {
		if p == "/" || p == "" || p == "/etc" {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
		fmt.Printf("removed %s\n", p)
	}
	return nil
}

func serviceStatus() string {
	out, err := exec.Command("systemctl", "is-active", serviceName).Output()
	s := strings.TrimSpace(string(out))
	if s == "" && err != nil {
		return "unknown (systemctl unavailable)"
	}
	if s == "inactive" {
		if exec.Command("systemctl", "cat", serviceName).Run() != nil {
			return "not installed"
		}
	}
	return s + " (systemd)"
}

// fixStateOwnership hands state.json written by root (enroll) to the owner of the state
// directory, i.e. the service user.
func fixStateOwnership(cfg *agent.Config) error {
	if os.Geteuid() != 0 || cfg.StateSecret != "" {
		return nil
	}
	fi, err := os.Stat(cfg.StateDir)
	if err != nil {
		return nil
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return nil
	}
	return chownTree(cfg.StateDir, int(st.Uid), int(st.Gid))
}
