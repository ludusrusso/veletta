package dashboard

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	kservice "github.com/kardianos/service"
	"github.com/ludusrusso/veletta/pkg/project"
)

const (
	serviceID   = "localhost.stacked.satl"
	DefaultAddr = "127.0.0.1:17640"
)

func Service(action string) error {
	config := &kservice.Config{
		Name:        serviceID,
		DisplayName: "Veletta dashboard",
		Description: "Veletta dashboard",
		Arguments:   []string{"serve"},
		Option: kservice.KeyValue{
			"UserService": true,
			"RunAtLoad":   true,
			"KeepAlive":   true,
		},
	}

	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return errors.New("the dashboard service requires macOS launchd or Linux systemd")
	}
	if runtime.GOOS == "linux" && kservice.Platform() != "linux-systemd" {
		return errors.New("the dashboard service requires systemd with a user session on Linux")
	}
	path, err := dashboardServicePath()
	if err != nil {
		return err
	}
	_, err = os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	installed := err == nil

	// The service manager runs the normal foreground command directly.
	manager, err := kservice.New(nil, config)
	if err != nil {
		return err
	}
	state, err := dashboardServiceState(installed)
	if err != nil {
		return err
	}
	switch action {
	case "status":
		fmt.Printf("Dashboard service: %s\nURL: http://%s\n", state, DefaultAddr)
		return nil
	case "install":
		if runtime.GOOS == "darwin" && !installed && state != "not installed" {
			return errors.New("launch agent is loaded without its plist; run vlt service uninstall before reinstalling")
		}
		if runtime.GOOS == "darwin" && installed {
			if err := checkLaunchAgentSettings(path); err != nil {
				return err
			}
			if state == "running" {
				return nil
			}
		}
		if !installed {
			if err := configureDashboardService(config); err != nil {
				return err
			}
			if err := manager.Install(); err != nil {
				return err
			}
		} else if runtime.GOOS == "linux" {
			// A previous attempt may have written the unit before enable or reload failed.
			if _, err := runServiceCommand("systemctl", "--user", "enable", path); err != nil {
				return err
			}
			if _, err := runServiceCommand("systemctl", "--user", "daemon-reload"); err != nil {
				return err
			}
		}
		if runtime.GOOS == "darwin" {
			if state != "not installed" && state != "unloaded" {
				_, err := runServiceCommand("launchctl", "kickstart", launchdDomain()+"/"+serviceID)
				return err
			}
			_, err := runServiceCommand("launchctl", "bootstrap", launchdDomain(), path)
			return err
		}
		return manager.Start()
	case "uninstall":
		if runtime.GOOS == "darwin" {
			if state != "not installed" && state != "unloaded" {
				if _, err := runServiceCommand("launchctl", "bootout", launchdDomain()+"/"+serviceID); err != nil {
					return err
				}
			}
			if installed {
				return os.Remove(path)
			}
			return nil
		}
		if !installed {
			return nil
		}
		if err := manager.Stop(); err != nil {
			return err
		}
		return manager.Uninstall()
	default:
		return errors.New("usage: vlt service install | uninstall | status")
	}
}

// Use the same user service locations as kardianos/service. The existing macOS
// job keeps its original label and plist so it can be started or removed in place.
func dashboardServicePath() (string, error) {
	home, err := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		if current, userErr := user.Current(); userErr == nil {
			home, err = current.HomeDir, nil
		}
		return filepath.Join(home, "Library", "LaunchAgents", serviceID+".plist"), err
	}
	return filepath.Join(home, ".config", "systemd", "user", serviceID+".service"), err
}

func configureDashboardService(config *kservice.Config) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.Contains(bin, "/go-build") {
		return errors.New("install the vlt binary before installing the dashboard service")
	}
	state, err := project.StateDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	config.Executable = bin
	config.EnvVars = map[string]string{
		"PATH":      os.Getenv("PATH"),
		"SATL_HOME": state,
	}
	config.Option["LogDirectory"] = state
	if runtime.GOOS == "linux" {
		config.Option["SystemdScript"] = fmt.Sprintf(`[Unit]
Description=Veletta dashboard

[Service]
ExecStart=:%s serve
Environment=%s
Environment=%s
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`, quoteSystemdValue(bin), quoteSystemdValue("PATH="+config.EnvVars["PATH"]),
			quoteSystemdValue("SATL_HOME="+state))
	}
	return nil
}

func checkLaunchAgentSettings(path string) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	state, err := project.StateDir()
	if err != nil {
		return err
	}
	settings := []struct{ key, value string }{
		{"ProgramArguments.0", bin},
		{"ProgramArguments.1", "serve"},
		{"EnvironmentVariables.PATH", os.Getenv("PATH")},
		{"EnvironmentVariables.SATL_HOME", state},
	}
	for _, setting := range settings {
		output, err := runServiceCommand("plutil", "-extract", setting.key, "raw", "-o", "-", path)
		if err != nil || strings.TrimSuffix(output, "\n") != setting.value {
			return fmt.Errorf("launch agent setting %s differs; run vlt service uninstall before reinstalling", setting.key)
		}
	}
	return nil
}

// Percent signs expand specifiers even in quoted values. Escape braces so a
// path supplied by the user cannot become a directive in the service template.
func quoteSystemdValue(value string) string {
	value = strconv.Quote(strings.ReplaceAll(value, "%", "%%"))
	return strings.ReplaceAll(value, "{", `\x7b`)
}

func launchdDomain() string {
	return fmt.Sprintf("gui/%d", os.Getuid())
}

func dashboardServiceState(installed bool) (string, error) {
	if runtime.GOOS == "darwin" {
		out, err := runServiceCommand("launchctl", "print", launchdDomain()+"/"+serviceID)
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return "", err
			}
			if exit.ExitCode() == 112 {
				return "", fmt.Errorf("the dashboard service requires a macOS GUI login session: %w", err)
			}
			if exit.ExitCode() != 113 {
				return "", err
			}
			if installed {
				return "unloaded", nil
			}
			return "not installed", nil
		}
		for _, line := range strings.Split(out, "\n") {
			if state, ok := strings.CutPrefix(line, "\tstate = "); ok {
				return state, nil
			}
		}
		return "loaded", nil
	}
	out, err := runServiceCommand("systemctl", "--user", "show", "--property=LoadState,ActiveState", serviceID+".service")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	// systemctl may return a nonzero exit status for a missing unit while
	// still reporting its load state.
	for _, line := range lines {
		if line != "LoadState=not-found" {
			continue
		}
		if installed {
			return "unloaded", nil
		}
		return "not installed", nil
	}
	if err != nil {
		return "", err
	}
	for _, line := range lines {
		if state, ok := strings.CutPrefix(line, "ActiveState="); ok {
			switch state {
			case "active":
				return "running", nil
			case "inactive":
				return "stopped", nil
			default:
				return state, nil
			}
		}
	}
	return "", errors.New("systemd did not report the dashboard service state")
}

func runServiceCommand(command string, args ...string) (string, error) {
	out, err := exec.Command(command, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w (%s)", command, args[0], err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
