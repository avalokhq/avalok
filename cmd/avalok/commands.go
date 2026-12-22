package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/avalokhq/avalok/internal/app"
	"github.com/avalokhq/avalok/internal/authn"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
)

func asErr[T any](err error, target *T) bool { return errors.As(err, target) }

func migrateCmd() *cobra.Command {
	var wait time.Duration
	c := &cobra.Command{
		Use:   "migrate",
		Short: "Create or upgrade the database schema",
		Long: `Applies pending database migrations and exits. Safe to run from many pods at once.
The Helm chart runs this as an init container; Docker and Podman installs (role "all")
migrate automatically on start.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			ctx, stop := signalContext()
			defer stop()
			st, err := openStore(ctx, cfg, wait)
			if err != nil {
				return err
			}
			defer st.Close()
			before, latest, _ := st.MigrationStatus(ctx)
			if err := st.Migrate(ctx); err != nil {
				return err
			}
			if before >= latest {
				fmt.Fprintf(cmd.OutOrStdout(), "Database schema is up to date (version %d).\n", latest)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Database schema upgraded from version %d to %d.\n", before, latest)
			}
			return nil
		},
	}
	c.Flags().DurationVar(&wait, "wait", 2*time.Minute, "how long to wait for the database to accept connections")
	return c
}

func healthcheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "healthcheck [URL]",
		Short: "Exit 0 if the server answers (used by container health checks)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			url := "http://127.0.0.1:8080/healthz"
			if len(args) == 1 {
				url = args[0]
			} else if addr := os.Getenv("AVALOK_SERVER_INTERNAL_ADDR"); addr != "" {
				// prefer readiness on the internal port: it also checks database and broker
				url = "http://127.0.0.1" + addr[strings.LastIndex(addr, ":"):] + "/readyz"
			}
			client := &http.Client{Timeout: 4 * time.Second}
			resp, err := client.Get(url)
			if err != nil {
				fmt.Fprintln(os.Stderr, "unhealthy:", err)
				return exitError(1)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
				fmt.Fprintf(os.Stderr, "unhealthy: %s %s\n", resp.Status, strings.TrimSpace(string(b)))
				return exitError(1)
			}
			return nil
		},
	}
}

func adminCmd() *cobra.Command {
	c := &cobra.Command{Use: "admin", Short: "Emergency administration"}

	var password string
	var resetMFA bool
	reset := &cobra.Command{
		Use:   "reset-password",
		Short: `Reset the built-in "admin" password and re-enable local sign-in for it`,
		Long: `Sets a new password for the built-in "admin" account (a random one unless --password is
given) and signs out its sessions. Use it when you are locked out, e.g. SSO is broken.

  Docker:     docker compose exec avalok /avalok admin reset-password
  Kubernetes: kubectl -n avalok exec deploy/avalok -- /avalok admin reset-password

Local sign-in must also be enabled (AVALOK_AUTH_LOCAL=true, the default).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			if password != "" {
				if err := authn.ValidatePassword(password); err != nil {
					return fmt.Errorf("--password: %w", err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			st, box, err := app.Open(ctx, cfg, cliLogger())
			if err != nil {
				return err
			}
			defer st.Close()
			if err := app.WaitMigrated(ctx, st, cliLogger(), 0); err != nil {
				return err
			}
			svc := authn.New(cfg, st, box, cliLogger())
			pw, err := svc.ResetLocalAdmin(ctx, password)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, `The "admin" password was reset.`)
			if resetMFA {
				if _, err := svc.ResetMFAByUsername(ctx, authn.LocalAdminUsername); err != nil {
					return err
				}
				fmt.Fprintln(out, "Two-factor authentication was turned off; set it up again after signing in.")
			}
			if password == "" {
				fmt.Fprintf(out, "\n  New password: %s\n\nYou will be asked to change it after signing in.\n", pw)
			}
			if !cfg.Auth.Local {
				fmt.Fprintln(out, "\nNote: local sign-in is disabled (AVALOK_AUTH_LOCAL=false). Enable it to use this password.")
			}
			return nil
		},
	}
	reset.Flags().StringVar(&password, "password", "", "use this password instead of a random one (at least 12 characters)")
	reset.Flags().BoolVar(&resetMFA, "reset-mfa", false, "also turn off two-factor authentication (lost authenticator device)")

	resetMFACmd := &cobra.Command{
		Use:   "reset-mfa <username-or-email>",
		Short: "Turn off two-factor authentication for a local user who lost their device",
		Long: `Turns off two-factor authentication for a local user and clears their lockout, so they can
sign in with their password and set up a new authenticator. Admins can also do this in
Admin → Users; use this command when no admin can sign in.

  Kubernetes: kubectl -n avalok exec deploy/avalok -- /avalok admin reset-mfa admin`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			st, box, err := app.Open(ctx, cfg, cliLogger())
			if err != nil {
				return err
			}
			defer st.Close()
			if err := app.WaitMigrated(ctx, st, cliLogger(), 0); err != nil {
				return err
			}
			u, err := authn.New(cfg, st, box, cliLogger()).ResetMFAByUsername(ctx, args[0])
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("no local user %q (use the username or email of a local account)", args[0])
			} else if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Two-factor authentication is off for %s. They can sign in with their password and set it up again.\n", u.Email)
			return nil
		},
	}

	rotate := &cobra.Command{
		Use:   "rotate-kek",
		Short: "Re-encrypt stored credentials with a new encryption key",
		Long: `Rotates the key-encryption key (KEK) that protects stored credentials:

  1. Generate a new key:   openssl rand -base64 32
  2. Set AVALOK_SECRETS_KEK to the NEW key and AVALOK_SECRETS_PREVIOUS_KEKS to the OLD one.
  3. Restart Avalok (it can now read both), then run: avalok admin rotate-kek
  4. When it reports success, remove AVALOK_SECRETS_PREVIOUS_KEKS and restart again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			if len(cfg.Secrets.PreviousKEKs) == 0 {
				return errors.New("AVALOK_SECRETS_PREVIOUS_KEKS is empty; set it to the old key (see `avalok admin rotate-kek --help`)")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			st, _, err := app.Open(ctx, cfg, cliLogger())
			if err != nil {
				return err
			}
			defer st.Close()
			n, err := st.RewrapSecrets(ctx)
			if err != nil {
				return fmt.Errorf("rotation stopped: %w\nNothing was lost: every credential is readable with one of the configured keys. Fix the problem and run the command again", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Re-encrypted %d stored credentials with the new key.\nYou can now remove AVALOK_SECRETS_PREVIOUS_KEKS and restart.\n", n)
			return nil
		},
	}
	c.AddCommand(reset, resetMFACmd, rotate, genKeyCmd())
	return c
}

func genKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "generate-key",
		Short: "Print a new random encryption key for AVALOK_SECRETS_KEK",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), secrets.GenerateKEK())
			return nil
		},
	}
}
