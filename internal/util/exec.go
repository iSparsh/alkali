// Package util has small process and filesystem helpers.
package util

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Run executes name with args and returns stdout. stderr is included in the
// error, truncated, so a failing media file does not dump a wall of text.
func Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return RunEnv(ctx, nil, name, args...)
}

// RunEnv is Run with extra environment variables.
func RunEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s: %w", name, ctx.Err())
		}
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 600 {
			msg = msg[:600] + "…"
		}
		return nil, fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return out.Bytes(), nil
}

// RunLimited runs with a per-command timeout.
func RunLimited(parent context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	return Run(ctx, name, args...)
}

// RunEnvLimited is RunEnv with a timeout.
func RunEnvLimited(parent context.Context, timeout time.Duration, env []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	return RunEnv(ctx, env, name, args...)
}

// HasBinary reports whether name is on PATH.
func HasBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// ParseFloat parses a decimal that ffprobe prints, tolerating "N/A".
func ParseFloat(s string) float64 {
	var f float64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%f", &f)
	if err != nil {
		return 0
	}
	return f
}
