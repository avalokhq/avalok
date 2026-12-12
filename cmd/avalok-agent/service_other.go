//go:build !windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
)

func isWindowsService() bool { return false }

func runService(func(context.Context) error) error {
	return errors.New("not a Windows service")
}

func serviceLogWriter() (io.Writer, error) { return os.Stderr, nil }
