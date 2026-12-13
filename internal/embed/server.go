package embed

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/util"
)

// Server manages a llama-server child process dedicated to embeddings.
type Server struct {
	cfg *config.Config
}

// NewServer returns a manager for cfg.
func NewServer(cfg *config.Config) *Server { return &Server{cfg: cfg} }

type pidFile struct {
	PID     int    `json:"pid"`
	Started string `json:"started"`
	Binary  string `json:"binary"`
	Model   string `json:"model"`
}

func (s *Server) pidPath() string  { return filepath.Join(s.cfg.RunDir(), "llama-server.pid") }
func (s *Server) logPath() string  { return filepath.Join(s.cfg.LogDir(), "llama-server.log") }
func (s *Server) lockPath() string { return filepath.Join(s.cfg.RunDir(), "llama-server.lock") }

// Health reports whether the server answers /health with 200.
func (s *Server) Health(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.EmbeddingURL()+"/health", nil)
	if err != nil {
		return false
	}
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Status is a snapshot for `alkali server status` and `alkali status`.
type Status struct {
	Running   bool   `json:"running"`
	Healthy   bool   `json:"healthy"`
	PID       int    `json:"pid,omitempty"`
	URL       string `json:"url"`
	Model     string `json:"model"`
	MMProj    string `json:"mmproj,omitempty"`
	Log       string `json:"log"`
	TextBytes int64  `json:"text_model_bytes"`
	MMBytes   int64  `json:"mmproj_bytes"`
}

// Status inspects the process and health without starting anything.
func (s *Server) Status(ctx context.Context) Status {
	st := Status{
		URL:    s.cfg.EmbeddingURL(),
		Model:  s.cfg.Model.TextModel,
		MMProj: s.cfg.Model.MMProj,
		Log:    s.logPath(),
	}
	if fi, err := os.Stat(s.cfg.Model.TextModel); err == nil {
		st.TextBytes = fi.Size()
	}
	if s.cfg.Model.MMProj != "" {
		if fi, err := os.Stat(s.cfg.Model.MMProj); err == nil {
			st.MMBytes = fi.Size()
		}
	}
	if p, ok := s.readPID(); ok && s.ownsProcess(p) {
		st.Running = true
		st.PID = p.PID
	}
	st.Healthy = s.Health(ctx)
	if st.Healthy && !st.Running {
		// A compatible server was started outside Alkali; report it as running.
		st.Running = true
	}
	return st
}

// Ensure starts llama-server when needed and waits until it is healthy.
func (s *Server) Ensure(ctx context.Context) error {
	_, err := s.EnsureTracked(ctx)
	return err
}

// EnsureTracked is Ensure plus a report of whether this call started the
// server. A server that was already healthy, or that another process was
// starting, reports false.
func (s *Server) EnsureTracked(ctx context.Context) (bool, error) {
	if s.Health(ctx) {
		return false, nil
	}
	if !s.cfg.Model.AutoStart {
		return false, fmt.Errorf("embedding server is not running at %s (auto_start is off)", s.cfg.EmbeddingURL())
	}
	if err := s.cfg.EnsureDirs(); err != nil {
		return false, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		// Another process is starting it; wait for health instead.
		return false, s.waitHealthy(ctx)
	}
	defer unlock()

	if s.Health(ctx) {
		return false, nil
	}
	// A previous process may still be loading.
	if p, ok := s.readPID(); ok && s.ownsProcess(p) {
		if err := s.waitHealthy(ctx); err == nil {
			return false, nil
		}
		_ = s.kill(p.PID)
	}
	if s.portOpen() {
		return false, fmt.Errorf("port %d is in use by a process Alkali did not start; set model.port to a free port", s.cfg.Model.Port)
	}
	if err := s.start(ctx); err != nil {
		return false, err
	}
	if err := s.waitHealthy(ctx); err != nil {
		_ = s.Stop()
		return false, err
	}
	return true, nil
}

func (s *Server) start(ctx context.Context) error {
	if _, err := os.Stat(s.cfg.Model.Binary); err != nil {
		return fmt.Errorf("llama-server not found at %q: set model.binary or run 'alkali model install'", s.cfg.Model.Binary)
	}
	if _, err := os.Stat(s.cfg.Model.TextModel); err != nil {
		return fmt.Errorf("text model missing at %q: run 'alkali model install'", s.cfg.Model.TextModel)
	}
	args := []string{
		"-m", s.cfg.Model.TextModel,
		"--embeddings", "--pooling", "mean",
		"-c", strconv.Itoa(s.cfg.Model.Context),
		"-b", strconv.Itoa(s.cfg.Model.Batch),
		"-ub", strconv.Itoa(s.cfg.Model.UBatch),
		"-ngl", strconv.Itoa(s.cfg.Model.GPULayers),
		"--host", s.cfg.Model.Host,
		"--port", strconv.Itoa(s.cfg.Model.Port),
		"--parallel", strconv.Itoa(ResolveParallel(s.cfg)),
	}
	// The unified `llama` CLI exposes the server as `llama serve`; the
	// standalone `llama-server` binary takes the same flags directly.
	if base := filepath.Base(s.cfg.Model.Binary); base == "llama" || base == "llama.exe" {
		args = append([]string{"serve"}, args...)
	}
	if s.cfg.Model.MMProj != "" {
		if _, err := os.Stat(s.cfg.Model.MMProj); err == nil {
			args = append(args, "--mmproj", s.cfg.Model.MMProj)
		}
	}
	if s.cfg.Model.ImageMaxTokens > 0 {
		args = append(args, "--image-max-tokens", strconv.Itoa(s.cfg.Model.ImageMaxTokens))
	}
	args = append(args, s.cfg.Model.ExtraArgs...)

	logFile, err := os.OpenFile(s.logPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	binary := s.cfg.Model.Binary
	var cmd *exec.Cmd
	if s.cfg.Model.LowPriority && util.HasBinary("nice") {
		cmd = exec.Command("nice", append([]string{"-n", "19", binary}, args...)...)
	} else {
		cmd = exec.Command(binary, args...)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("start llama-server: %w", err)
	}
	_ = logFile.Close()
	p := pidFile{
		PID:     cmd.Process.Pid,
		Started: time.Now().Format(time.RFC3339),
		Binary:  s.cfg.Model.Binary,
		Model:   s.cfg.Model.TextModel,
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	if err := os.WriteFile(s.pidPath(), b, 0o644); err != nil {
		_ = s.kill(cmd.Process.Pid)
		return err
	}
	// Reap the child when it exits so no zombie remains.
	go func() { _ = cmd.Wait() }()
	return nil
}

func (s *Server) waitHealthy(ctx context.Context) error {
	timeout := time.Duration(s.cfg.Model.StartupTimeout) * time.Second
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		if s.Health(ctx) {
			return nil
		}
		p, ok := s.readPID()
		if ok && !s.ownsProcess(p) {
			return fmt.Errorf("llama-server exited during startup; see %s:\n%s", s.logPath(), s.tailLog(30))
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("llama-server did not become healthy within %s; see %s:\n%s", timeout, s.logPath(), s.tailLog(30))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (s *Server) readPID() (pidFile, bool) {
	b, err := os.ReadFile(s.pidPath())
	if err != nil {
		return pidFile{}, false
	}
	var p pidFile
	if json.Unmarshal(b, &p) != nil || p.PID <= 0 {
		return pidFile{}, false
	}
	return p, true
}

func (s *Server) ownsProcess(p pidFile) bool {
	if !alive(p.PID) {
		return false
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", p.PID))
	if err != nil {
		return false
	}
	line := strings.ReplaceAll(string(cmdline), "\x00", " ")
	return (strings.Contains(line, "llama-server") || strings.Contains(line, "llama serve")) &&
		strings.Contains(line, filepath.Base(s.cfg.Model.TextModel))
}

func (s *Server) portOpen() bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", s.cfg.Model.Host, s.cfg.Model.Port), 400*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// Stop terminates the managed server.
func (s *Server) Stop() error {
	p, ok := s.readPID()
	if !ok {
		return nil
	}
	if !s.ownsProcess(p) {
		_ = os.Remove(s.pidPath())
		return nil
	}
	if err := s.kill(p.PID); err != nil {
		return err
	}
	_ = os.Remove(s.pidPath())
	return nil
}

func (s *Server) kill(pid int) error {
	// Negative pid signals the process group created with Setpgid.
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 40; i++ {
		if !alive(pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return nil
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func (s *Server) tailLog(lines int) string {
	f, err := os.Open(s.logPath())
	if err != nil {
		return ""
	}
	defer f.Close()
	var all []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		all = append(all, sc.Text())
		if len(all) > lines {
			all = all[1:]
		}
	}
	return strings.Join(all, "\n")
}

// lock takes an exclusive advisory lock, waiting until ctx is done.
func (s *Server) lock(ctx context.Context) (func(), error) {
	f, err := os.OpenFile(s.lockPath(), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() {
				_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
				f.Close()
			}, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
