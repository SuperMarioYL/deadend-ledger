package cmd

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/SuperMarioYL/deadend-ledger/internal/ledger"
)

var rootCmd = &cobra.Command{
	Use:   "deadend",
	Short: "Tombstones for failed coding-agent approaches",
	Long: `deadend-ledger records failed approaches as tombstones with machine-checkable
evidence, and injects them into planning context when a similar task starts,
so the coding agent skips the dead end instead of re-walking it.

One binary, one append-only JSONL file (.deadend/ledger.jsonl), zero daemons.
The ledger holds negative results only — no facts, no preferences, no prose memory.`,
	SilenceUsage: true,
}

// Execute runs the CLI; version comes from main (VERSION file / release ldflags).
func Execute(version string) {
	rootCmd.Version = version
	rootCmd.SetVersionTemplate("deadend {{.Version}}\n")
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// isTerminal reports whether f is attached to an interactive terminal. A
// real isatty check (not just a character device) keeps /dev/null, which
// stat reports as a char device, on the scripted non-interactive path.
func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

// repoRoot resolves the repository root for the current working directory:
// the nearest directory, starting at cwd and walking up, that contains `.git`
// or an existing `.deadend/ledger.jsonl`. Every command shares the one ledger
// the hook reads instead of creating a detached ledger in a subdirectory.
// Directories with neither marker keep the current directory.
func repoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		if _, err := os.Stat(ledger.LedgerPath(dir)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd, nil
		}
	}
}

// silentExec runs a command in dir and returns its stdout; stderr is dropped
// so suggestions (e.g. changed files) never pollute command output.
func silentExec(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}
