package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/rune-task-runner/rune/internal/cli"
)

// newAffectedCmd builds `affected` (spec 065). The name hides a Runefile
// task named affected, which is run with `rune -- affected`.
func newAffectedCmd(opts *cli.Options) *cobra.Command {
	var flags cli.AffectedFlags
	cmd := &cobra.Command{
		Use:   "affected [flags] TASK [ARG...] [NAME=VALUE...] [TASK [ARG...]]...",
		Short: "Run the named tasks that the change in the working tree reaches",
		Long: `Run those of the named tasks that the change reaches, each as 'rune TASK'
runs it, and say why each runs or is skipped.

The change is what is staged, unstaged and untracked against HEAD. With
--base, it also holds what was committed since REV and HEAD diverged.
Nothing in the repository is changed and nothing is fetched.

A task runs when a changed path matches the [cache(inputs=[...])] of the
task or of a task its run includes: a dependency or a hook. A task with no
declared inputs always runs. A group, a task with dependencies and no body,
hook or [confirm], stands for its dependencies, which are judged one by one.

When the change cannot be read, or a file of the Runefile's load changed,
every named task runs, and the report says why.

A task marked [affected("go", packages="NAME")] runs only the Go packages
the change reaches, through the parameter NAME.

--dry-run prints the selection and runs nothing; --json prints it as one
JSON document.

A Runefile task named 'affected' is run with 'rune -- affected'.

Exit status: as 'rune TASK' exits for the tasks that run, 0 when none
does, 2 for a usage error and 3 when the Runefile fails analysis.`,
		Example: `  rune affected test lint
  rune affected --base origin/main test
  rune affected --dry-run --json test`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := fileFlag(cmd, opts); err != nil {
				return err
			}
			if cmd.Flags().Changed("base") && flags.Base == "" {
				return &cli.UsageError{Err: errors.New("--base needs a revision")}
			}
			if err := checkReuseFlags(cmd, opts); err != nil {
				return err
			}
			return cli.Affected(*opts, flags, args)
		},
	}
	// Flags after the first task belong to it.
	cmd.Flags().SetInterspersed(false)
	f := cmd.Flags()
	f.StringVar(&flags.Base, "base", "", "also count what was committed since `REV` and HEAD diverged")
	f.BoolVar(&flags.DryRun, "dry-run", false, "print the selection and run nothing")
	f.BoolVar(&flags.JSON, "json", false, "with --dry-run: print the selection as one JSON document")
	f.StringVarP(&opts.File, "file", "f", "", "use this Runefile instead of the one found from the working directory")
	f.BoolVar(&opts.Yes, "yes", false, "approve [confirm] tasks without prompting")
	f.BoolVar(&opts.Quiet, "quiet", false, "suppress command echo")
	reuseFlags(f, opts)
	return cmd
}
