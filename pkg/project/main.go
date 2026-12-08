package project

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

//go:embed llm.txt
var llmGuide string

func Execute(args []string) error {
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
	for _, action := range project.Actions() {
		cmd.AddCommand(newProjectAction(project.ID, action.Usage, action.Description, action.Profile))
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
