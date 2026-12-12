//go:build !linux && !windows

package main

import (
	"errors"

	"github.com/avalokhq/avalok/internal/agent"
)

var errNoService = errors.New("service installation is supported on Linux (systemd) and Windows; run `avalok-agent run` under your init system")

func installService(installOpts) error                   { return errNoService }
func uninstallService(string, *agent.Config, bool) error { return errNoService }
func startService() error                                { return errNoService }
func serviceStatus() string                              { return "unknown (no service manager support on this OS)" }
func fixStateOwnership(*agent.Config) error              { return nil }
