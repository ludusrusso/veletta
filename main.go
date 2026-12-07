package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

//go:embed llm.txt
var llmGuide string

const usage = `vlt

vlt llm
vlt setup
vlt register CHECKOUT | PROFILE.yaml [CHECKOUT]
vlt list [--json]
vlt PROJECT start | stop | terminate --yes | status
vlt PROJECT use [REPOSITORY PATH | REPOSITORY --default]
vlt PROJECT COMMAND [ARGS...]
vlt PROJECT routes
vlt PROJECT route LABEL PORT (dedicated cluster)
vlt serve [127.0.0.1:PORT]
vlt service install | uninstall`

func cli(args []string) error {
	if len(args) == 0 {
		fmt.Println(usage)
		return nil
	}
	if len(args) == 1 && args[0] == "llm" {
		_, err := fmt.Fprint(os.Stdout, llmGuide)
		return err
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Println(usage)
		return nil
	case "setup":
		if len(args) != 1 {
			return errors.New("usage: vlt setup")
		}
		return setupPlatform()
	case "register":
		if len(args) < 2 || len(args) > 3 {
			return errors.New("usage: vlt register CHECKOUT | PROFILE.yaml [CHECKOUT]")
		}
		root := ""
		if len(args) == 3 {
			root = args[2]
		}
		return register(args[1], root)
	case "list":
		list, err := activeProjects()
		if err != nil {
			return err
		}
		if len(args) == 2 && args[1] == "--json" {
			return json.NewEncoder(os.Stdout).Encode(list)
		}
		if len(args) != 1 {
			return errors.New("usage: vlt list [--json]")
		}
		for _, p := range list {
			fmt.Printf("%s\t%s\n", p.ID, p.Root)
		}
		return nil
	case "serve":
		if len(args) > 2 {
			return errors.New("usage: vlt serve [127.0.0.1:PORT]")
		}
		addr := "127.0.0.1:17640"
		if len(args) == 2 {
			addr = args[1]
		}
		return serveUI(addr)
	case "service":
		if len(args) != 2 {
			return errors.New("usage: vlt service install | uninstall")
		}
		return service(args[1])
	}
	if len(args) < 2 || !labelPattern.MatchString(args[0]) {
		return errors.New(usage)
	}
	id, action := args[0], args[1]
	if action == "route" {
		if len(args) != 4 {
			return errors.New("usage: vlt PROJECT route LABEL PORT")
		}
		port, err := strconv.Atoi(args[3])
		if err != nil {
			return err
		}
		return addRoute(id, args[2], port)
	}
	run := func() error {
		list, err := registeredProjects()
		if err != nil {
			return err
		}
		i, err := projectIndex(list, id)
		if err != nil {
			return err
		}
		p := list[i]
		execute := func() error { return runProject(p, action, args[2:]) }
		if len(p.Repositories) > 0 && p.Commands[action] != nil {
			return withLockMode("project-"+id, syscall.LOCK_SH, execute)
		}
		return execute()
	}
	if (action == "use" && len(args) > 2) || action == "start" || action == "stop" || action == "terminate" {
		return withLock("project-"+id, run)
	}
	return run()
}

func main() {
	if err := cli(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
