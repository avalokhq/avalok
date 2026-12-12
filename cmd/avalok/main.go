// Command avalok is the Avalok server. One binary (and one container image) runs every role:
//
//	avalok run                 start the server (role from AVALOK_ROLE, default "all")
//	avalok migrate             apply database migrations (Helm runs this as an init container)
//	avalok doctor              check configuration, database, broker and networking
//	avalok healthcheck         exit 0 when the local server answers (container HEALTHCHECK)
//	avalok admin ...           emergency administration (reset-password, rotate-kek)
//	avalok import-v1 FILE...   import an Avalok v1 avalok.yaml or server export
//
// Configuration comes from AVALOK_* environment variables and, optionally, a YAML file
// (--config or AVALOK_CONFIG). See docs/content/docs/configuration.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/avalokhq/avalok/internal/version"
)

func main() {
	if err := newRoot().Execute(); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			os.Exit(int(ee))
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// exitError exits with a code without printing (the command already explained the problem).
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

var configPath string

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "avalok",
		Short:         "Avalok: live logs from every server, cluster and bucket, in one place",
		Version:       version.Get().Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		// no subcommand = run (the container's default)
		RunE: func(cmd *cobra.Command, args []string) error { return runServer(cmd.Context()) },
	}
	root.PersistentFlags().StringVarP(&configPath, "config", "c", "", "YAML config file (default: $AVALOK_CONFIG; env vars override it)")
	root.AddCommand(runCmd(), migrateCmd(), doctorCmd(), healthcheckCmd(), adminCmd(), importCmd(), versionCmd())
	return root
}

// signalContext is cancelled on SIGINT/SIGTERM.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Run: func(cmd *cobra.Command, _ []string) {
			v := version.Get()
			fmt.Fprintf(cmd.OutOrStdout(), "avalok %s (commit %s, built %s)\n", v.Version, v.Commit, v.BuildDate)
		},
	}
}
