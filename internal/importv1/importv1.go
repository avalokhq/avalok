// Package importv1 imports Avalok v1 configuration into the v2 catalog.
//
// v1 described logs as a workspace YAML (avalok.yaml): a list of services (provider + config)
// and environments whose targets (ssh, winrm, kubernetes, local) run those services. The v1
// server stored the same workspaces in its database and served them as JSON. This package
// accepts both shapes, maps them to v2 connections, services and sources, and either reports
// the plan (dry run) or writes it. Writing is idempotent: anything whose name already exists
// is skipped, so the import can be run again after fixing warnings.
package importv1

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/avalokhq/avalok/internal/store"
)

// File is one uploaded v1 config file.
type File struct {
	Name string
	Data []byte
}

// ParseError reports an unreadable input file. Its message is shown to users as is.
type ParseError struct {
	File string
	Line int // 0 when unknown
	Msg  string
}

func (e *ParseError) Error() string {
	name := e.File
	if name == "" {
		name = "the uploaded file"
	}
	if e.Line > 0 {
		return fmt.Sprintf("%s, line %d: %s", name, e.Line, e.Msg)
	}
	return fmt.Sprintf("%s: %s", name, e.Msg)
}

// Item actions.
const (
	ActionCreate = "create"
	ActionSkip   = "skip"
	ActionError  = "error"
)

// Item is the plan (or outcome) for one object.
type Item struct {
	Type    string `json:"type"` // connection | service | source
	Name    string `json:"name"`
	Action  string `json:"action"` // create | skip | error
	Message string `json:"message,omitempty"`
}

// Result summarises an import. Counts are objects to create (dry run) or created (applied).
type Result struct {
	Applied     bool     `json:"applied"`
	Connections int      `json:"connections"`
	Services    int      `json:"services"`
	Sources     int      `json:"sources"`
	Skipped     int      `json:"skipped"`
	Items       []Item   `json:"items"`
	Warnings    []string `json:"warnings"`
}

// Detected formats.
const (
	FormatWorkspace    = "workspace"
	FormatServerExport = "server-export"
)

// Detect reports the v1 format of data: "workspace" for an avalok.yaml workspace (YAML),
// "server-export" for JSON returned or stored by the v1 server, or "" when unrecognised.
func Detect(data []byte) string {
	format, _, err := decode("", data)
	if err != nil {
		return ""
	}
	return format
}

// Run parses files, plans the v2 objects and, when apply is true, writes them.
func Run(ctx context.Context, st *store.Store, files []File, apply bool) (*Result, error) {
	if len(files) == 0 {
		return nil, &ParseError{Msg: "no files to import"}
	}
	var docs []*document
	for _, f := range files {
		_, d, err := decode(f.Name, f.Data)
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}

	p := newPlanner()
	p.addDocuments(docs)
	if err := p.resolveExisting(ctx, st); err != nil {
		return nil, err
	}
	if apply {
		p.apply(ctx, st)
	}
	return p.result(apply), nil
}

// Summary renders the result for the CLI.
func (r *Result) Summary() string {
	var b strings.Builder
	verb := "Would create"
	if r.Applied {
		verb = "Created"
	}
	fmt.Fprintf(&b, "%s %d connection%s, %d service%s and %d source%s.\n",
		verb, r.Connections, plural(r.Connections), r.Services, plural(r.Services), r.Sources, plural(r.Sources))
	if r.Skipped > 0 {
		fmt.Fprintf(&b, "Skipped %d object%s that already exist.\n", r.Skipped, plural(r.Skipped))
	}
	failed := 0
	for _, it := range r.Items {
		if it.Action == ActionError {
			failed++
		}
	}
	if len(r.Items) > 0 {
		b.WriteString("\n")
		for _, it := range r.Items {
			line := fmt.Sprintf("  %-6s %-10s %s", it.Action, it.Type, it.Name)
			if it.Message != "" {
				line += "  (" + it.Message + ")"
			}
			b.WriteString(strings.TrimRight(line, " ") + "\n")
		}
	}
	if failed > 0 {
		fmt.Fprintf(&b, "\n%d object%s could not be imported; see the messages above.\n", failed, plural(failed))
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, w := range r.Warnings {
			b.WriteString("  - " + w + "\n")
		}
	}
	if !r.Applied {
		b.WriteString("\nRun again with --apply to write these changes.\n")
	}
	return b.String()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// isConflict reports whether err is a unique-name violation from the store.
func isConflict(err error) bool { return errors.Is(err, store.ErrConflict) }
