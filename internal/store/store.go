// Package store persists Avalok's catalog, identities and audit log in PostgreSQL.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/avalokhq/avalok/internal/secrets"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Errors callers map to HTTP statuses.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
	// ErrInUse is wrapped by *InUseError.
	ErrInUse = errors.New("in use")
	// ErrAgentRevoked: the machine's agent was revoked and may not enroll again with the same
	// token until the revoked agent is deleted.
	ErrAgentRevoked = errors.New("agent revoked")
)

// InUseError says what still references an object being deleted.
type InUseError struct {
	What  string
	Count int
}

func (e *InUseError) Error() string { return fmt.Sprintf("still used by %d %s", e.Count, e.What) }
func (e *InUseError) Unwrap() error { return ErrInUse }

// Store is the PostgreSQL-backed store.
type Store struct {
	pool *pgxpool.Pool
	box  *secrets.Box
	log  *slog.Logger
}

// Options configures Open.
type Options struct {
	URL      string
	MaxConns int
	// Wait keeps retrying the first connection for this long (containers often start before
	// the database is ready).
	Wait time.Duration
	Log  *slog.Logger
	Box  *secrets.Box
}

// Open connects to PostgreSQL, retrying with backoff for up to opts.Wait. Errors carry a
// plain-language hint (see Diagnose).
func Open(ctx context.Context, opts Options) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(opts.URL)
	if err != nil {
		return nil, fmt.Errorf("invalid database URL: %w", err)
	}
	if opts.MaxConns > 0 {
		cfg.MaxConns = int32(opts.MaxConns)
	}
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	cfg.MaxConnIdleTime = 5 * time.Minute
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}

	deadline := time.Now().Add(opts.Wait)
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err == nil {
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err = pool.Ping(pctx)
			cancel()
			if err == nil {
				return &Store{pool: pool, box: opts.Box, log: log}, nil
			}
			pool.Close()
		}
		if time.Now().After(deadline) || !retryable(err) {
			return nil, &ConnectError{Err: err, Host: cfg.ConnConfig.Host, Port: cfg.ConnConfig.Port}
		}
		log.Warn("waiting for database", "attempt", attempt, "host", cfg.ConnConfig.Host, "error", err.Error(), "hint", Diagnose(err, cfg.ConnConfig.Host))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

// ConnectError is a database connection failure with a hint.
type ConnectError struct {
	Err  error
	Host string
	Port uint16
}

func (e *ConnectError) Error() string {
	return fmt.Sprintf("cannot connect to PostgreSQL at %s:%d: %v\nhint: %s", e.Host, e.Port, e.Err, Diagnose(e.Err, e.Host))
}
func (e *ConnectError) Unwrap() error { return e.Err }

func retryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// 57P03 = cannot_connect_now (starting up); everything else (auth, missing db) is final.
		return pgErr.Code == "57P03"
	}
	return true
}

// Diagnose turns a connection error into an actionable hint. It encodes the networking
// mistakes people hit most: using localhost inside a container, or a database on the host.
func Diagnose(err error, host string) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "28P01", "28000":
			return "The database rejected the username/password. If you reused an old Postgres volume, it still has the old password: " +
				"either set AVALOK_DATABASE_PASSWORD to that password, or reset the database (install.sh --reset-db deletes the data)."
		case "3D000":
			return "The database does not exist. Create it (CREATE DATABASE avalok OWNER avalok;) or fix AVALOK_DATABASE_NAME."
		case "42501":
			return "The database user lacks privileges. It must own the database (ALTER DATABASE avalok OWNER TO avalok;)."
		}
	}
	isLocal := host == "localhost" || host == "127.0.0.1" || host == "::1"
	switch {
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "server misbehaving"):
		return fmt.Sprintf("The hostname %q could not be resolved. With docker/podman compose use the service name (postgres) and keep both containers in the same compose project; "+
			"on Kubernetes use the Service name (e.g. avalok-postgresql). A database on the Docker host is reachable as host.docker.internal (podman: host.containers.internal).", host)
	case strings.Contains(msg, "connection refused"):
		if isLocal {
			return "Connection refused on localhost. Inside a container, localhost is the container itself, not your machine. " +
				"Use the compose service name (postgres), or host.docker.internal (podman: host.containers.internal) for a database on the host. " +
				"In a podman pod, 127.0.0.1 works only if Postgres runs in the same pod."
		}
		return "The host is reachable but nothing accepts connections on that port. Check Postgres is running, listens on all interfaces (listen_addresses='*'), and the port is right."
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "i/o timeout") || strings.Contains(msg, "deadline exceeded"):
		return "The connection timed out. A firewall, security group or NetworkPolicy is probably blocking port 5432 between Avalok and the database."
	case strings.Contains(msg, "no pg_hba.conf entry"):
		return "Postgres refused this client in pg_hba.conf. Allow Avalok's network (e.g. host all all 0.0.0.0/0 scram-sha-256) or use sslmode=require if the server only accepts TLS."
	case strings.Contains(msg, "ssl") || strings.Contains(msg, "tls") || strings.Contains(msg, "certificate"):
		return "TLS negotiation failed. Managed databases (RDS, Azure, Cloud SQL) usually need AVALOK_DATABASE_SSLMODE=require; local containers need sslmode=disable."
	}
	return "Run `avalok doctor` for a full check, and see the troubleshooting guide: Database connection."
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Pool exposes the pool for advisory locks and health checks.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Ping checks connectivity.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// migrationLockID is the advisory lock key guarding migrations ("avalokmg").
const migrationLockID = 0x6176616c6f6b6d67

// Migrate applies pending migrations. Safe to run concurrently from many pods: a session-level
// advisory lock serialises them and late arrivals find nothing to do.
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(migrationLockID)); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", int64(migrationLockID)) //nolint:errcheck

	db := stdlib.OpenDBFromPool(s.pool)
	defer db.Close()
	goose.SetBaseFS(migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// MigrationStatus returns the applied and latest available migration versions.
func (s *Store) MigrationStatus(ctx context.Context) (current, latest int64, err error) {
	db := stdlib.OpenDBFromPool(s.pool)
	defer db.Close()
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return 0, 0, err
	}
	current, err = goose.GetDBVersionContext(ctx, db)
	if err != nil {
		return 0, 0, err
	}
	ms, err := goose.CollectMigrations("migrations", 0, goose.MaxVersion)
	if err != nil {
		return current, 0, err
	}
	if last, err := ms.Last(); err == nil {
		latest = last.Version
	}
	return current, latest, nil
}

// ServerVersion returns the PostgreSQL version string.
func (s *Store) ServerVersion(ctx context.Context) (string, error) {
	var v string
	err := s.pool.QueryRow(ctx, "SHOW server_version").Scan(&v)
	return v, err
}

// NewID returns a new random ID with a type prefix ("src_...").
func NewID(prefix string) string {
	return prefix + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
}

// querier is satisfied by the pool and transactions.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Store) tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, fn)
}

// mapErr converts pgx errors into store errors.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("%w: %s", ErrConflict, conflictField(pgErr))
		case "23503":
			return fmt.Errorf("%w: referenced by other objects", ErrInUse)
		}
	}
	return err
}

func conflictField(e *pgconn.PgError) string {
	switch {
	case strings.Contains(e.ConstraintName, "name"):
		return "an object with this name already exists"
	case strings.Contains(e.ConstraintName, "discovery_key"):
		return "this source is already in the catalog"
	}
	return e.Detail
}

// Page parameters.
type PageReq struct {
	Limit  int
	Cursor string
}

func (p PageReq) limit() int {
	switch {
	case p.Limit <= 0:
		return 50
	case p.Limit > 500:
		return 500
	}
	return p.Limit
}

// Cursors are opaque base64 JSON arrays of the sort key values.
func encodeCursor(vals ...any) string {
	b, _ := json.Marshal(vals)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(c string, dst ...any) bool {
	if c == "" {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return false
	}
	raw := []json.RawMessage{}
	if json.Unmarshal(b, &raw) != nil || len(raw) != len(dst) {
		return false
	}
	for i := range dst {
		if json.Unmarshal(raw[i], dst[i]) != nil {
			return false
		}
	}
	return true
}

// jsonb helpers.
func toJSON(v any) []byte {
	if v == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return []byte("{}")
	}
	return b
}

// sqlBuilder accumulates WHERE clauses with positional args.
type sqlBuilder struct {
	where []string
	args  []any
}

func (b *sqlBuilder) arg(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *sqlBuilder) add(clause string) { b.where = append(b.where, clause) }

func (b *sqlBuilder) clause() string {
	if len(b.where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(b.where, " AND ")
}
