package project

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type Action struct {
	Usage, Description string
	Profile            bool
}

func (p Project) builtin(name string) bool {
	switch name {
	case "fork":
		return p.Namespace != "" && p.Parent == ""
	case "route":
		return p.Namespace == ""
	case "routes":
		return p.Namespace != ""
	case "use":
		return len(p.Repositories) > 0 || p.Commands[name] == nil
	default:
		return slices.Contains(lifecycleCommands, name)
	}
}
func (p Project) Actions() []Action {
	var actions []Action
	for _, a := range []struct{ usage, description string }{
		{"fork NAME", "Clone this shared environment and its persistent volumes"},
		{"start", "Start the project"},
		{"stop", "Stop the project"},
		{"terminate --yes", "Delete the project's cluster data"},
		{"status [--json]", "Show project status"},
		{"use [REPOSITORY PATH | REPOSITORY --default]", "Show or select repository checkouts"},
		{"routes", "List project route URLs"},
		{"route LABEL PORT", "Add a route to a dedicated cluster"},
	} {
		name, _, _ := strings.Cut(a.usage, " ")
		if p.builtin(name) {
			actions = append(actions, Action{Usage: a.usage, Description: a.description})
		}
	}
	for name := range p.Commands {
		if !p.builtin(name) && name != "route" && name != "fork" && labelPattern.MatchString(name) {
			actions = append(actions, Action{Usage: name + " [ARGS...]", Description: "Run the " + name + " profile command", Profile: true})
		}
	}
	return actions
}
func runProjectAction(id, action string, args []string) error {
	if action == "route" {
		if len(args) != 2 {
			return errors.New("usage: vlt PROJECT route LABEL PORT")
		}
		port, err := strconv.Atoi(args[1])
		if err != nil {
			return err
		}
		return addRoute(id, args[0], port)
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
		execute := func() error { return runProject(p, action, args) }
		if action == "fork" {
			if len(args) != 1 {
				return errors.New("usage: vlt PROJECT fork NAME")
			}
			return forkProject(p, args[0])
		}
		if action == "terminate" && p.Parent != "" {
			if err := execute(); err != nil {
				return err
			}
			return removeFork(p)
		}
		if p.Commands[action] != nil && action != "use" {
			return withLockMode("project-"+id, syscall.LOCK_SH, execute)
		}
		return execute()
	}
	if action == "fork" || (action == "use" && len(args) != 0) || action == "start" || action == "stop" || action == "terminate" {
		return withLock("project-"+id, run)
	}
	return run()
}
