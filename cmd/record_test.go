package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SuperMarioYL/deadend-ledger/internal/ledger"
)

// The interactive default scope is the tombstone's matching key, so it must be
// a real path that a task prompt can reproduce: not git's C-quoted escape for a
// non-ASCII name, and not the tool's own bookkeeping directories.
func TestSuggestScopeUnquotedPathsAndStateDirs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")

	for _, f := range []string{
		".deadend/ledger.jsonl",
		".claude/settings.json",
		"internal/auth/token.go",
		"刷新逻辑.go",
	} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := suggestScope(dir)
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "刷新逻辑.go") {
		t.Fatalf("non-ASCII path must be suggested verbatim, got %q", got)
	}
	for _, p := range got {
		if strings.HasPrefix(p, ".deadend") || strings.HasPrefix(p, ".claude") {
			t.Fatalf("state path %q must not be offered as a scope key, got %q", p, got)
		}
	}
}

func TestRecordRejectsPastExpiry(t *testing.T) {
	today := time.Now()
	todayStr := today.Format(ledger.DateFormat)
	yesterday := today.AddDate(0, 0, -1).Format(ledger.DateFormat)
	futureObserved := today.AddDate(0, 0, 30).Format(ledger.DateFormat)
	futureExpires := today.AddDate(0, 0, 10).Format(ledger.DateFormat)

	t.Run("past expiries are rejected before any write", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		cases := [][]string{
			{"--approach", "use client auth", "--scope", "internal/auth", "--locator", "go test ./internal/auth", "--expires", "2020-01-01", "--yes"},
			{"--approach", "use client auth", "--scope", "internal/auth", "--locator", "go test ./internal/auth", "--expires", yesterday, "--yes"},
			{"--approach", "use client auth", "--scope", "internal/auth", "--locator", "go test ./internal/auth", "--observed-at", futureObserved, "--expires", futureExpires, "--yes"},
		}
		for _, args := range cases {
			_, _, err := runCLI(t, append([]string{"record"}, args...)...)
			if err == nil || !strings.Contains(err.Error(), "expires_at") {
				t.Fatalf("record %v: err = %v, want an expires_at rejection", args, err)
			}
		}
		raw, err := os.ReadFile(filepath.Join(dir, ".deadend", "ledger.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) != 0 {
			t.Fatalf("rejected records must write nothing, ledger has %d bytes:\n%s", len(raw), raw)
		}
		out, _, err := runCLI(t, "review")
		if err != nil {
			t.Fatalf("review: %v", err)
		}
		if !strings.Contains(out, "ledger is empty") {
			t.Fatalf("review must list 0 tombstones after rejections:\n%s", out)
		}
	})

	for _, expires := range []string{todayStr, "2099-01-01"} {
		t.Run("expires "+expires+" records and injects", func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			if _, _, err := runCLI(t, "init", "--yes"); err != nil {
				t.Fatalf("init: %v", err)
			}
			out, _, err := runCLI(t, "record",
				"--approach", "use client auth",
				"--scope", "internal/auth",
				"--locator", "go test ./internal/auth",
				"--expires", expires,
				"--yes",
			)
			if err != nil {
				t.Fatalf("record --expires %s: %v", expires, err)
			}
			if !strings.Contains(out, "tombstone #1 recorded") || !strings.Contains(out, "the next matching session starts with it") {
				t.Fatalf("record output must promise injection:\n%s", out)
			}
			out, _, err = runCLI(t, "inject", "--context", "client auth internal/auth")
			if err != nil {
				t.Fatalf("inject: %v", err)
			}
			if !strings.Contains(out, "[tombstone #1]") {
				t.Fatalf("live tombstone must inject, got %q", out)
			}
			out, _, err = runCLI(t, "review")
			if err != nil {
				t.Fatalf("review: %v", err)
			}
			if !strings.Contains(out, "1 tombstone(s): 1 injecting, 0 past due, 0 expired, 0 revived") {
				t.Fatalf("review:\n%s", out)
			}
		})
	}

	t.Run("existing past-due record still loads and reviews as past due", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		past := ledger.Tombstone{
			Approach:  "use client auth",
			Scope:     []string{"internal/auth"},
			Evidence:  ledger.Evidence{Kind: ledger.KindFailingTest, Locator: "go test ./internal/auth", ObservedAt: "2020-01-01"},
			Status:    ledger.StatusActive,
			CreatedAt: "2020-01-01",
			ExpiresAt: "2020-01-02",
		}
		if err := ledger.Open(dir).Append(&past); err != nil {
			t.Fatalf("an existing past-due record must still load: %v", err)
		}
		out, _, err := runCLI(t, "review")
		if err != nil {
			t.Fatalf("review: %v", err)
		}
		for _, want := range []string{
			"1 tombstone(s): 0 injecting, 1 past due, 0 expired, 0 revived",
			"not injecting — past due (2020-01-02)",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("review missing %q:\n%s", want, out)
			}
		}
		out, _, err = runCLI(t, "inject", "--context", "client auth internal/auth")
		if err != nil {
			t.Fatalf("inject: %v", err)
		}
		if out != "" {
			t.Fatalf("a past-due tombstone must not inject, got %q", out)
		}
		out, _, err = runCLI(t, "show")
		if err != nil {
			t.Fatalf("show: %v", err)
		}
		if !strings.Contains(out, "#1 [") || !strings.Contains(out, "not injected: past due (2020-01-02)") {
			t.Fatalf("show must keep rendering the past-due tombstone:\n%s", out)
		}
	})
}

func TestRecordPastExpiryLeavesLedgerUnchanged(t *testing.T) {
	t.Run("existing ledger keeps its bytes and lines", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		if _, _, err := runCLI(t, "record",
			"--approach", "use client auth",
			"--scope", "internal/auth",
			"--locator", "go test ./internal/auth",
			"--yes",
		); err != nil {
			t.Fatalf("control record: %v", err)
		}
		ledgerPath := filepath.Join(dir, ".deadend", "ledger.jsonl")
		before, err := os.ReadFile(ledgerPath)
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Count(string(before), "\n"); lines != 1 {
			t.Fatalf("control ledger has %d lines, want 1", lines)
		}

		_, _, err = runCLI(t, "record",
			"--approach", "cache tokens on disk",
			"--scope", "internal/auth/store.go",
			"--locator", "go test ./internal/auth -run TestTokenRefresh",
			"--expires", "2020-01-01",
			"--yes",
		)
		if err == nil || !strings.Contains(err.Error(), "expires_at") {
			t.Fatalf("past expiry error = %v, want expires_at", err)
		}
		after, err := os.ReadFile(ledgerPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Fatalf("ledger changed after a rejected record:\nbefore:\n%s\nafter:\n%s", before, after)
		}
		out, _, err := runCLI(t, "review")
		if err != nil {
			t.Fatalf("review: %v", err)
		}
		if !strings.Contains(out, "1 tombstone(s): 1 injecting, 0 past due, 0 expired, 0 revived") {
			t.Fatalf("review after rejected record:\n%s", out)
		}
	})

	t.Run("fresh ledger stays empty", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		_, _, err := runCLI(t, "record",
			"--approach", "use client auth",
			"--scope", "internal/auth",
			"--locator", "go test ./internal/auth",
			"--expires", "2020-01-01",
			"--yes",
		)
		if err == nil || !strings.Contains(err.Error(), "expires_at") {
			t.Fatalf("past expiry error = %v, want expires_at", err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, ".deadend", "ledger.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) != 0 {
			t.Fatalf("fresh ledger has %d bytes after rejected record, want 0", len(raw))
		}
	})
}

func TestRecordOversizedLeavesLedgerReadable(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, _, err := runCLI(t, "record",
		"--approach", "use client auth",
		"--scope", "internal/auth",
		"--locator", "go test ./internal/auth",
		"--yes",
	); err != nil {
		t.Fatalf("control record: %v", err)
	}
	ledgerPath := filepath.Join(dir, ".deadend", "ledger.jsonl")
	before, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}

	tooMany := make([]string, ledger.MaxScopeEntries+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("scope-%d.go", i)
	}
	cases := []struct {
		name string
		want string
		args []string
	}{
		{
			name: "oversized locator",
			want: "evidence.locator",
			args: []string{"record", "--approach", "a", "--scope", "s", "--locator", strings.Repeat("x", ledger.MaxLocatorBytes+1), "--yes"},
		},
		{
			name: "too many scope entries",
			want: "scope",
			args: []string{"record", "--approach", "b", "--scope", strings.Join(tooMany, ","), "--locator", "l", "--yes"},
		},
		{
			name: "oversized scope entry",
			want: "scope",
			args: []string{"record", "--approach", "c", "--scope", strings.Repeat("y", ledger.MaxScopeEntryBytes+1), "--locator", "l", "--yes"},
		},
		{
			name: "oversized revive_when",
			want: "revive_when",
			args: []string{"record", "--approach", "d", "--scope", "s", "--locator", "l", "--revive-when", strings.Repeat("z", ledger.MaxReviveBytes+1), "--yes"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runCLI(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("record error = %v, want error naming %q", err, tc.want)
			}
			after, err := os.ReadFile(ledgerPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatalf("rejected record changed the ledger:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}

	out, _, err := runCLI(t, "show")
	if err != nil || !strings.Contains(out, "#1 [") {
		t.Fatalf("show after rejected records: err=%v out=%q", err, out)
	}
	out, _, err = runCLI(t, "review")
	if err != nil || !strings.Contains(out, "1 tombstone(s): 1 injecting") {
		t.Fatalf("review after rejected records: err=%v out=%q", err, out)
	}
	out, _, err = runCLI(t, "inject", "--context", "client auth internal/auth")
	if err != nil || !strings.Contains(out, "[tombstone #1]") {
		t.Fatalf("inject after rejected records: err=%v out=%q", err, out)
	}
}

func TestRepoRootResolutionFromSubdir(t *testing.T) {
	resolve := func(t *testing.T, p string) string {
		t.Helper()
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return p
		}
		return r
	}

	t.Run("git marker resolves the repo root", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(dir, "internal", "auth")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(sub)
		got, err := repoRoot()
		if err != nil {
			t.Fatal(err)
		}
		if resolve(t, got) != resolve(t, dir) {
			t.Fatalf("repoRoot() = %q, want %q", got, dir)
		}
	})

	t.Run("existing ledger resolves the root without git", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "pkg", "deep")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, ".deadend"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ledger.LedgerPath(dir), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Chdir(sub)
		got, err := repoRoot()
		if err != nil {
			t.Fatal(err)
		}
		if resolve(t, got) != resolve(t, dir) {
			t.Fatalf("repoRoot() = %q, want %q", got, dir)
		}
	})

	t.Run("no marker keeps the current directory", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		got, err := repoRoot()
		if err != nil {
			t.Fatal(err)
		}
		if resolve(t, got) != resolve(t, dir) {
			t.Fatalf("repoRoot() = %q, want current directory %q", got, dir)
		}
	})
}

func TestIsTerminalRejectsCharDeviceNull(t *testing.T) {
	if isTerminal(devNullFile(t)) {
		t.Fatal("/dev/null must not be treated as an interactive terminal")
	}
	f, err := os.CreateTemp(t.TempDir(), "input")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("a regular file must not be treated as an interactive terminal")
	}
}

func TestPromptRequiredReturnsOnEOF(t *testing.T) {
	p := newPrompter(strings.NewReader(""), io.Discard)
	if _, err := p.required("approach"); err == nil || !strings.Contains(err.Error(), "input ended") {
		t.Fatalf("required on EOF: err = %v, want input-ended error", err)
	}
	if _, err := p.scope(nil); err == nil || !strings.Contains(err.Error(), "input ended") {
		t.Fatalf("scope on EOF: err = %v, want input-ended error", err)
	}

	p = newPrompter(strings.NewReader("value\n"), io.Discard)
	got, err := p.required("approach")
	if err != nil || got != "value" {
		t.Fatalf("required with input: got %q, err %v", got, err)
	}
}
