package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

//go:embed llm.txt
var llmGuide string

func cli(args []string) error {
	root := newRootCommand(args)
	root.SetArgs(append([]string{}, args...))
	return root.Execute()
}

func newRootCommand(args []string) *cobra.Command {
	root := &cobra.Command{
		Use:           "vlt",
		Short:         "Manage Veletta projects and the dashboard",
		Long:          "Manage Veletta projects and the dashboard.\n\nRun vlt PROJECT --help to see commands for a registered project.",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE:          func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.AddCommand(
		&cobra.Command{
			Use:   "llm",
			Short: "Print the bundled agent guide",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				_, err := fmt.Fprint(cmd.OutOrStdout(), llmGuide)
				return err
			},
		},
		&cobra.Command{
			Use:   "setup",
			Short: "Set up the shared Kind cluster",
			Args:  cobra.NoArgs,
			RunE:  func(_ *cobra.Command, _ []string) error { return setupPlatform() },
		},
		&cobra.Command{
			Use:   "register CHECKOUT | PROFILE.yaml [CHECKOUT]",
			Short: "Register a checkout or profile",
			Args:  cobra.RangeArgs(1, 2),
			RunE: func(_ *cobra.Command, args []string) error {
				checkout := ""
				if len(args) == 2 {
					checkout = args[1]
				}
				return register(args[0], checkout)
			},
		},
		newListCommand(),
		&cobra.Command{
			Use:   "serve [127.0.0.1:PORT]",
			Short: "Run the dashboard in the foreground",
			Args:  cobra.MaximumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				addr := dashboardAddr
				if len(args) != 0 {
					addr = args[0]
				}
				return serveUI(addr)
			},
		},
		newServiceCommand(),
	)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	addProjectCommands(root, args)
	return root
}

func newListCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List registered projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projects, err := managedProjects()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(out).Encode(projects)
			}
			for _, project := range projects {
				if _, err := fmt.Fprintf(out, "%s\t%s\n", project.ID, project.Root); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print projects as JSON")
	return cmd
}

func newServiceCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Manage the dashboard login service",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "swiftbar",
		Short: "Print the SwiftBar menu for active projects",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return writeSwiftBar(cmd.OutOrStdout()) },
	})
	for _, action := range []struct{ name, description string }{
		{"install", "Install and start the dashboard login service"},
		{"uninstall", "Stop and remove the dashboard login service"},
		{"status", "Show whether the dashboard login service is installed and loaded"},
	} {
		cmd.AddCommand(&cobra.Command{
			Use:   action.name,
			Short: action.description,
			Args:  cobra.NoArgs,
			RunE:  func(_ *cobra.Command, _ []string) error { return service(action.name) },
		})
	}
	return cmd
}

func addProjectCommands(root *cobra.Command, args []string) {
	reserved := map[string]*cobra.Command{}
	for _, cmd := range root.Commands() {
		reserved[cmd.Name()] = cmd
	}

	// Registry errors are reported by commands that require it. Help and
	// unrelated commands can still run when the registry cannot be read.
	projects, err := managedProjects()
	if err != nil {
		projects = nil
	}
	for _, project := range projects {
		if !labelPattern.MatchString(project.ID) {
			continue
		}
		switch existing := reserved[project.ID]; {
		case existing == nil:
			cmd := newProjectCommand(project)
			root.AddCommand(cmd)
			reserved[project.ID] = cmd
		case project.ID == "llm", project.ID == "completion":
			mergeProjectCommand(existing, newProjectCommand(project))
		}
	}
	if len(args) > 0 && labelPattern.MatchString(args[0]) && reserved[args[0]] == nil {
		// Keep the runtime's lookup and errors for missing or retired projects.
		project := newProjectCommand(Project{ID: args[0]})
		project.RunE = func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("unknown project %q (see vlt list)", project.Name())
			}
			return runProjectAction(project.Name(), args[0], args[1:])
		}
		root.AddCommand(project)
	}
}

func mergeProjectCommand(existing, project *cobra.Command) {
	for _, action := range project.Commands() {
		for _, subcommand := range existing.Commands() {
			if subcommand.Name() == action.Name() {
				existing.RemoveCommand(subcommand)
				break
			}
		}
		project.RemoveCommand(action)
		existing.AddCommand(action)
	}
	run := existing.RunE
	existing.Args = cobra.ArbitraryArgs
	existing.DisableFlagParsing = true
	existing.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 && run != nil {
			return run(cmd, args)
		}
		return project.RunE(cmd, args)
	}
}

func newProjectCommand(project Project) *cobra.Command {
	cmd := &cobra.Command{
		Use:                project.ID,
		Short:              "Manage project " + project.ID,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || projectHelpRequested(args) {
				return cmd.Help()
			}
			return runProjectAction(project.ID, args[0], args[1:])
		},
	}
	actions := map[string]bool{}
	for _, action := range []struct{ usage, description string }{
		{"fork NAME", "Clone this shared environment and its persistent volumes"},
		{"start", "Start the project"},
		{"stop", "Stop the project"},
		{"terminate --yes", "Delete the project's cluster data"},
		{"status [--json]", "Show project status"},
		{"use [REPOSITORY PATH | REPOSITORY --default]", "Show or select repository checkouts"},
		{"routes", "List project route URLs"},
		{"route LABEL PORT", "Add a route to a dedicated cluster"},
	} {
		name, _, _ := strings.Cut(action.usage, " ")
		// Dedicated profiles can define routes, and profiles without
		// repositories can define use. In either case their flags pass through.
		if (name == "fork" && (project.Namespace == "" || project.Parent != "")) || (name == "route" && project.Namespace != "") ||
			(name == "routes" && project.Namespace == "") ||
			(name == "use" && len(project.Repositories) == 0 && project.Commands[name] != nil) {
			continue
		}
		cmd.AddCommand(newProjectAction(project.ID, action.usage, action.description, false))
		actions[name] = true
	}
	for name := range project.Commands {
		if name != "route" && name != "fork" && !actions[name] && labelPattern.MatchString(name) {
			cmd.AddCommand(newProjectAction(project.ID, name+" [ARGS...]", "Run the "+name+" profile command", true))
		}
	}
	return cmd
}

func newProjectAction(id, usage, description string, passthrough bool) *cobra.Command {
	return &cobra.Command{
		Use:                usage,
		Short:              description,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !passthrough && projectHelpRequested(args) {
				return cmd.Help()
			}
			return runProjectAction(id, cmd.Name(), args)
		},
	}
}

func projectHelpRequested(args []string) bool {
	return len(args) == 1 && (args[0] == "--help" || args[0] == "-h")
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
