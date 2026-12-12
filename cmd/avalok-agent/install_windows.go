//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/avalokhq/avalok/internal/agent"
)

const serviceDisplayName = "Avalok Agent"

func installService(o installOpts) error {
	if o.User != "" {
		fmt.Fprintln(os.Stderr, "avalok-agent: warning: --user is ignored on Windows (the service runs as LocalSystem)")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.Config.StateDir, 0o700); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connecting to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()

	args := []string{"run", "--config", o.ConfigPath}
	s, err := m.OpenService(serviceName)
	if err == nil {
		c, err := s.Config()
		if err != nil {
			s.Close()
			return err
		}
		parts := []string{syscall.EscapeArg(exe)}
		for _, a := range args {
			parts = append(parts, syscall.EscapeArg(a))
		}
		c.BinaryPathName = strings.Join(parts, " ")
		c.StartType = mgr.StartAutomatic
		c.DelayedAutoStart = true
		c.DisplayName = serviceDisplayName
		if err := s.UpdateConfig(c); err != nil {
			s.Close()
			return fmt.Errorf("updating service: %w", err)
		}
		fmt.Println("updated service", serviceName)
	} else {
		s, err = m.CreateService(serviceName, exe, mgr.Config{
			DisplayName:      serviceDisplayName,
			Description:      "Serves this machine's logs to Avalok over an outbound connection.",
			StartType:        mgr.StartAutomatic,
			DelayedAutoStart: true,
		}, args...)
		if err != nil {
			return fmt.Errorf("creating service: %w", err)
		}
		fmt.Println("created service", serviceName)
	}
	defer s.Close()
	err = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 2 * time.Minute},
	}, uint32((24 * time.Hour).Seconds()))
	if err == nil {
		err = s.SetRecoveryActionsOnNonCrashFailures(true)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "avalok-agent: warning: could not set service recovery actions:", err)
	}
	return nil
}

func waitState(s *mgr.Service, want svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service did not reach state %d within %s", want, timeout)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func startService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("service %s is not installed: %w", serviceName, err)
	}
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		if _, err := s.Control(svc.Stop); err == nil {
			_ = waitState(s, svc.Stopped, 30*time.Second)
		}
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("starting service: %w", err)
	}
	return nil
}

func uninstallService(cfgPath string, cfg *agent.Config, purge bool) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connecting to the service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err == nil {
		if st, qerr := s.Query(); qerr == nil && st.State != svc.Stopped {
			if _, cerr := s.Control(svc.Stop); cerr == nil {
				_ = waitState(s, svc.Stopped, 30*time.Second)
			}
		}
		derr := s.Delete()
		s.Close()
		if derr != nil {
			return fmt.Errorf("deleting service: %w", derr)
		}
		fmt.Println("service removed")
	} else if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return err
	}
	if !purge {
		return nil
	}
	stateDir := agent.DefaultStateDir()
	if cfg != nil {
		stateDir = cfg.StateDir
	}
	paths := []string{stateDir, cfgPath, filepath.Join(filepath.Dir(cfgPath), "logs")}
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
		fmt.Printf("removed %s\n", p)
	}
	// Remove the Avalok data directory if nothing else is left in it.
	_ = os.Remove(filepath.Dir(cfgPath))
	return nil
}

func serviceStatus() string {
	m, err := mgr.Connect()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return "not installed"
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	switch st.State {
	case svc.Running:
		return "running (Windows service)"
	case svc.Stopped:
		return "stopped (Windows service)"
	case svc.StartPending:
		return "starting (Windows service)"
	case svc.StopPending:
		return "stopping (Windows service)"
	}
	return fmt.Sprintf("state %d (Windows service)", st.State)
}

func fixStateOwnership(*agent.Config) error { return nil }
