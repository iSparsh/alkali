package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/api"
	"github.com/sparsh/alkali/internal/core"
)

func newGUICmd() *cobra.Command {
	var uiDir string
	cmd := &cobra.Command{
		Use:   "gui",
		Short: "Open the Quickshell desktop window",
		Long: "Starts a loopback-only API for the UI and launches the Quickshell\n" +
			"window. The UI is a separate QML layer that talks to the HTTP API.",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if err := cfg.EnsureDirs(); err != nil {
				return err
			}
			qpath, err := exec.LookPath("quickshell")
			if err != nil {
				return errors.New("quickshell not found; install quickshell to use `alkali gui`")
			}
			ui, err := resolveUIDir(uiDir, cfg.Index.DataDir)
			if err != nil {
				return err
			}
			token, err := api.LoadOrCreateToken(cfg)
			if err != nil {
				return err
			}

			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return err
			}
			server := api.New(core.New(cfg), api.Options{Token: token, Version: version})
			defer server.Close()
			httpServer := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 5 * time.Second}
			go func() { _ = httpServer.Serve(listener) }()
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_ = httpServer.Shutdown(ctx)
			}()
			url := "http://" + listener.Addr().String()

			fmt.Fprintf(cmd.OutOrStdout(), "Alkali GUI: %s\n", url)
			qcmd := exec.CommandContext(cmd.Context(), qpath, "-p", ui)
			qcmd.Env = append(os.Environ(), "ALKALI_API_URL="+url, "ALKALI_API_TOKEN="+token)
			qcmd.Stdin = os.Stdin
			qcmd.Stdout = cmd.OutOrStdout()
			qcmd.Stderr = cmd.ErrOrStderr()
			qcmd.Cancel = func() error { return qcmd.Process.Signal(syscall.SIGTERM) }
			qcmd.WaitDelay = 2 * time.Second
			if err := qcmd.Run(); err != nil {
				if cmd.Context().Err() != nil {
					return nil
				}
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&uiDir, "ui", "", "Quickshell config directory (default: ui/ next to the binary or cwd)")
	return cmd
}

func resolveUIDir(flag, dataDir string) (string, error) {
	check := func(dir string) (string, bool) {
		if dir == "" {
			return "", false
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", false
		}
		if _, err := os.Stat(filepath.Join(abs, "shell.qml")); err == nil {
			return abs, true
		}
		return "", false
	}
	if flag != "" {
		if dir, ok := check(flag); ok {
			return dir, nil
		}
		return "", fmt.Errorf("no shell.qml in %s", flag)
	}
	if dir, ok := check("ui"); ok {
		return dir, nil
	}
	if dir, ok := check(filepath.Join(dataDir, "ui")); ok {
		return dir, nil
	}
	if exe, err := os.Executable(); err == nil {
		if dir, ok := check(filepath.Join(filepath.Dir(exe), "..", "ui")); ok {
			return dir, nil
		}
	}
	return "", fmt.Errorf("cannot find ui/shell.qml; install it with the Alkali installer or pass --ui /path/to/alkali/ui")
}
