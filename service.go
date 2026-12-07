package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const serviceID = "localhost.stacked.satl"

func xmlString(s string) string {
	var buf bytes.Buffer
	xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func service(action string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("login service requires macOS")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, "Library", "LaunchAgents", serviceID+".plist")
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	target := domain + "/" + serviceID
	loaded := func() bool { return exec.Command("launchctl", "print", target).Run() == nil }
	launch := func(args ...string) error {
		cmd := exec.Command("launchctl", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	switch action {
	case "uninstall":
		if loaded() {
			if err = launch("bootout", target); err != nil {
				return err
			}
		}
		err = os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	case "install":
	default:
		return errors.New("usage: satl service install | uninstall")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	state, err := stateDir()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(state, 0700); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>serve</string></array>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>EnvironmentVariables</key><dict><key>PATH</key><string>%s</string><key>SATL_HOME</key><string>%s</string></dict>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, serviceID, xmlString(bin), xmlString(os.Getenv("PATH")), xmlString(state), xmlString(filepath.Join(state, "dashboard.log")))
	if previous, err := os.ReadFile(path); err == nil {
		if string(previous) != plist {
			return errors.New("launch agent has different settings; run satl service uninstall before reinstalling")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if strings.Contains(bin, "/go-build") {
			return errors.New("install the satl binary before installing the login service")
		}
		if err = os.WriteFile(path, []byte(plist), 0600); err != nil {
			return err
		}
	} else {
		return err
	}
	if loaded() {
		return nil
	}
	return launch("bootstrap", domain, path)
}
