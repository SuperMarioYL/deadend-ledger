package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/deadend-ledger/internal/hooks"
	"github.com/SuperMarioYL/deadend-ledger/internal/ledger"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Create the ledger and install the Claude Code hook lines",
	Long: `Creates .deadend/ledger.jsonl and merges the SessionStart and
UserPromptSubmit hook lines into .claude/settings.json, showing the
diff before anything is written. Existing settings are preserved.`,
	RunE: runInit,
}

var initFlags struct {
	yes bool
}

func init() {
	initCmd.Flags().BoolVarP(&initFlags.yes, "yes", "y", false, "scripted mode: print the diff and write without prompting")
	rootCmd.AddCommand(initCmd)
}

func runInit(cmd *cobra.Command, args []string) error {
	repo, err := repoRoot()
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()

	store := ledger.Open(repo)
	created, err := store.Init()
	if err != nil {
		return err
	}
	if created {
		fmt.Fprintf(out, "created %s\n", ledger.RelativeLedgerPath())
	} else {
		fmt.Fprintf(out, "%s already exists — tombstones kept\n", ledger.RelativeLedgerPath())
	}

	plan, err := hooks.Prepare(repo)
	if err != nil {
		return err
	}
	if !plan.Modified {
		fmt.Fprintln(out, "hook lines already present in .claude/settings.json")
	} else {
		fmt.Fprintln(out, "merging hook lines into .claude/settings.json:")
		fmt.Fprintln(out, hooks.LineDiff(plan.Before, plan.After))

		// The diff is printed before settings.json is touched. An interactive
		// terminal confirms explicitly; --yes and non-TTY scripted input write
		// after the diff.
		write := true
		if isTerminal(os.Stdin) && !initFlags.yes {
			write = newPrompter(os.Stdin, out).confirm("Write these hook lines to .claude/settings.json?")
		}
		if write {
			if err := plan.Write(); err != nil {
				return fmt.Errorf("writing %s: %w", plan.Path, err)
			}
		} else {
			fmt.Fprintln(out, "aborted — .claude/settings.json unchanged")
		}
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "next: when the agent hits a dead end, capture it with `deadend record`")
	return nil
}
