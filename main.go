package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const usage = `satl

satl setup
satl register CHECKOUT | PROFILE.yaml [CHECKOUT]
satl list [--json]
satl PROJECT start | stop | terminate --yes | status
satl PROJECT use [REPOSITORY PATH | REPOSITORY --default]
satl PROJECT COMMAND [ARGS...]
satl PROJECT routes
satl PROJECT route LABEL PORT (dedicated cluster)
satl serve [127.0.0.1:PORT]
satl service install | uninstall`

func cli(args []string) error {
	if len(args) == 0 {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Println(usage)
		return nil
	case "setup":
		if len(args) != 1 {
			return errors.New("usage: satl setup")
		}
		return setupPlatform()
	case "register":
		if len(args) < 2 || len(args) > 3 {
			return errors.New("usage: satl register CHECKOUT | PROFILE.yaml [CHECKOUT]")
		}
		root := ""
		if len(args) == 3 {
			root = args[2]
		}
		return register(args[1], root)
	case "list":
		list, err := projects()
		if err != nil {
			return err
		}
		if len(args) == 2 && args[1] == "--json" {
			return json.NewEncoder(os.Stdout).Encode(list)
		}
		if len(args) != 1 {
			return errors.New("usage: satl list [--json]")
		}
		for _, p := range list {
			fmt.Printf("%s\t%s\n", p.ID, p.Root)
		}
		return nil
	case "serve":
		if len(args) > 2 {
			return errors.New("usage: satl serve [127.0.0.1:PORT]")
		}
		addr := "127.0.0.1:17640"
		if len(args) == 2 {
			addr = args[1]
		}
		return serveUI(addr)
	case "service":
		if len(args) != 2 {
			return errors.New("usage: satl service install | uninstall")
		}
		return service(args[1])
	}
	if len(args) < 2 || !labelPattern.MatchString(args[0]) {
		return errors.New(usage)
	}
	id, action := args[0], args[1]
	if action == "route" {
		if len(args) != 4 {
			return errors.New("usage: satl PROJECT route LABEL PORT")
		}
		port, err := strconv.Atoi(args[3])
		if err != nil {
			return err
		}
		return addRoute(id, args[2], port)
	}
	run := func() error {
		list, err := projects()
		if err != nil {
			return err
		}
		i, err := projectIndex(list, id)
		if err != nil {
			return err
		}
		p := list[i]
		execute := func() error { return runProject(p, action, args[2:]) }
		if len(p.Repositories) > 0 && p.Commands[action] != nil && action != "start" && action != "stop" && action != "terminate" {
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
