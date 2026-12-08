package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/ludusrusso/veletta/pkg/dashboard"
	"github.com/ludusrusso/veletta/pkg/project"
	"github.com/ludusrusso/veletta/pkg/swiftbar"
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
			RunE:  func(_ *cobra.Command, _ []string) error { return project.SetupPlatform() },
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
				return project.Register(args[0], checkout)
			},
		},
		newListCommand(),
		&cobra.Command{
			Use:   "serve [127.0.0.1:PORT]",
			Short: "Run the dashboard in the foreground",
			Args:  cobra.MaximumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				addr := dashboard.DefaultAddr
				if len(args) != 0 {
					addr = args[0]
				}
				return dashboard.Serve(addr)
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
			projects, err := project.List()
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
		RunE:  func(cmd *cobra.Command, _ []string) error { return swiftbar.Write(cmd.OutOrStdout()) },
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
			RunE:  func(_ *cobra.Command, _ []string) error { return dashboard.Service(action.name) },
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
	projects, err := project.List()
	if err != nil {
		projects = nil
	}
	for _, p := range projects {
		if !project.ValidID(p.ID) {
			continue
		}
		switch existing := reserved[p.ID]; {
		case existing == nil:
			cmd := newProjectCommand(p)
			root.AddCommand(cmd)
			reserved[p.ID] = cmd
		case p.ID == "llm", p.ID == "completion":
			mergeProjectCommand(existing, newProjectCommand(p))
		}
	}
	if len(args) > 0 && project.ValidID(args[0]) && reserved[args[0]] == nil {
		// Keep the runtime's lookup and errors for missing or retired projects.
		cmd := newProjectCommand(project.Project{ID: args[0]})
		cmd.RunE = func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("unknown project %q (see vlt list)", cmd.Name())
			}
			return project.RunAction(cmd.Name(), args[0], args[1:])
		}
		root.AddCommand(cmd)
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

func newProjectCommand(p project.Project) *cobra.Command {
	cmd := &cobra.Command{
		Use:                p.ID,
		Short:              "Manage project " + p.ID,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || projectHelpRequested(args) {
				return cmd.Help()
			}
			return project.RunAction(p.ID, args[0], args[1:])
		},
	}
	for _, action := range p.Actions() {
		cmd.AddCommand(newProjectAction(p.ID, action.Usage, action.Description, action.Profile))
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
			return project.RunAction(id, cmd.Name(), args)
		},
	}
}

func projectHelpRequested(args []string) bool {
	return len(args) == 1 && (args[0] == "--help" || args[0] == "-h")
}
