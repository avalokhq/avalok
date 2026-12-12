package main

import "github.com/avalokhq/avalok/internal/agent"

// installOpts configure `avalok-agent install`.
type installOpts struct {
	ConfigPath string
	Config     *agent.Config
	// User is the Linux service user ("" = avalok-agent, "root" = root with CAP_DAC_READ_SEARCH).
	User    string
	NoStart bool
}
