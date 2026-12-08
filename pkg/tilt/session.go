package tilt

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Session struct {
	Root string
	Port int
}

// The Tilt API identifies both the loaded Tiltfile and the session process.
// Refuse to signal a different checkout even when its port matches the manifest.
func (r Session) PID() (int, error) {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(r.Port))
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	conn.Close()
	get := func(resource, path string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		args := append([]string{"get"}, strings.Fields(resource)...)
		args = append(args, "--port", strconv.Itoa(r.Port), "-o", "jsonpath="+path)
		c := exec.CommandContext(ctx, "tilt", args...)
		c.Dir = r.Root
		out, err := c.Output()
		return strings.TrimSpace(string(out)), err
	}
	path, err := get("tiltfile", "{.items[0].spec.path}")
	if err != nil {
		return 0, fmt.Errorf("cannot identify service on port %d: %w", r.Port, err)
	}
	owner, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	expected, err := os.Stat(filepath.Join(r.Root, "Tiltfile"))
	if err != nil {
		return 0, err
	}
	if !os.SameFile(owner, expected) {
		return 0, fmt.Errorf("port %d serves another checkout: %s", r.Port, path)
	}
	value, err := get("session Tiltfile", "{.status.pid}")
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(value)
	if err != nil || pid <= 1 {
		return 0, fmt.Errorf("invalid Tilt PID %q", value)
	}
	return pid, nil
}

func (r Session) Owns(dir string, pid int) (bool, error) {
	marker, err := os.ReadFile(filepath.Join(dir, "tilt.pid"))
	return err == nil && pid > 0 && string(marker) == strconv.Itoa(pid), err
}
func (r Session) RequireOwner(dir string, pid int) error {
	if ok, _ := r.Owns(dir, pid); !ok {
		return errors.New("Tilt process does not belong to this project")
	}
	return nil
}
func (r Session) Stop(dir string, pid int) error {
	if pid == 0 {
		return nil
	}
	if err := r.RequireOwner(dir, pid); err != nil {
		return err
	}
	var err error
	if pid != 0 {
		if err = syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		deadline := time.Now().Add(30 * time.Second)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				return errors.New("Tilt did not stop in 30s")
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	return nil
}
func (r Session) Start(dir string, c *exec.Cmd) error {
	logPath := filepath.Join(dir, "tilt.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Stdout = f
	c.Stderr = f
	if err = c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return fmt.Errorf("Tilt exited during startup; see %s", logPath)
		case <-time.After(200 * time.Millisecond):
		}
		if pid, err := r.PID(); err == nil && pid > 0 {
			if err = os.WriteFile(filepath.Join(dir, "tilt.pid"), []byte(strconv.Itoa(pid)), 0600); err == nil {
				return nil
			}
			_ = c.Process.Signal(syscall.SIGTERM)
			return err
		}
	}
	_ = c.Process.Signal(syscall.SIGTERM)
	return fmt.Errorf("Tilt API did not become available; see %s", logPath)
}
