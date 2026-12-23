package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SuperMarioYL/deadend-ledger/internal/ledger"
)

// resetCommandFlags clears values left by a previous in-process invocation so
// each runCLI call sees only the flags it passed.
func resetCommandFlags() {
	initFlags.yes = false
	recordFlags.approach = ""
	recordFlags.scope = nil
	recordFlags.kind = ""
	recordFlags.locator = ""
	recordFlags.excerpt = ""
	recordFlags.file = ""
	recordFlags.observed = ""
	recordFlags.expires = ""
	recordFlags.reviveWhen = ""
	recordFlags.yes = false
	injectFlags.context = ""
	reviveFlags.reviveWhen = ""
}

// execCLI drives the real cobra tree in-process with fresh flags and explicit
// output writers.
func execCLI(out, errOut io.Writer, args ...string) error {
	resetCommandFlags()
	rootCmd.SetArgs(args)
	rootCmd.SetOut(out)
	rootCmd.SetErr(errOut)
	err := rootCmd.Execute()
	rootCmd.SetArgs(nil)
	rootCmd.SetOut(nil)
	rootCmd.SetErr(nil)
	return err
}

// runCLI drives the real cobra tree in-process and captures what a user sees.
func runCLI(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = execCLI(&out, &errOut, args...)
	return out.String(), errOut.String(), err
}

// runCLIWithStdin points os.Stdin at stdin for one in-process run.
func runCLIWithStdin(t *testing.T, stdin *os.File, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	old := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = old }()
	return runCLI(t, args...)
}

func stdinFile(t *testing.T, content string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, content); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func devNullFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// setupMatchingRepo initializes a temp repo and records tombstone #1 whose
// scope matches task contexts about client-side token refresh in token.go.
func setupMatchingRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, _, err := runCLI(t, "record",
		"--approach", "use client-side token refresh",
		"--scope", "internal/auth/token.go",
		"--locator", "go test ./internal/auth",
		"--yes",
	); err != nil {
		t.Fatalf("record: %v", err)
	}
	return dir
}

func TestCLILifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}

	out, _, err := runCLI(t, "record",
		"--approach", "use client-side token refresh",
		"--scope", "internal/auth/token.go",
		"--locator", "go test ./internal/auth",
		"--revive-when", "the auth backend accepts idempotent refresh",
		"--yes",
	)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if !strings.Contains(out, "tombstone #1 recorded") {
		t.Fatalf("record output: %q", out)
	}

	out, _, err = runCLI(t, "inject", "--context", "client side token refresh in internal auth")
	if err != nil {
		t.Fatalf("inject: %v", err)
	}
	if !strings.Contains(out, "[tombstone #1]") || !strings.Contains(out, "</deadend-ledger>") {
		t.Fatalf("matching task must inject tombstone #1, got %q", out)
	}

	out, _, err = runCLI(t, "review")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	for _, want := range []string{
		"1 tombstone(s): 1 injecting, 0 past due, 0 expired, 0 revived",
		"#1 [",
		"evidence: failing_test | go test ./internal/auth",
		"revive when: the auth backend accepts idempotent refresh",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("review missing %q:\n%s", want, out)
		}
	}

	id := ledger.NewID("use client-side token refresh", "go test ./internal/auth")
	out, _, err = runCLI(t, "revive", id)
	if err != nil {
		t.Fatalf("revive: %v", err)
	}
	if !strings.Contains(out, "tombstone #1 ("+id+") revived") {
		t.Fatalf("revive output: %q", out)
	}

	out, _, err = runCLI(t, "inject", "--context", "client side token refresh in internal auth")
	if err != nil {
		t.Fatalf("inject after revive: %v", err)
	}
	if out != "" {
		t.Fatalf("a revived tombstone must not inject, got %q", out)
	}

	out, _, err = runCLI(t, "review")
	if err != nil {
		t.Fatalf("review after revive: %v", err)
	}
	if !strings.Contains(out, "1 tombstone(s): 0 injecting, 0 past due, 0 expired, 1 revived") {
		t.Fatalf("review after revive:\n%s", out)
	}

	// The failure recurred: recording it again re-arms the same tombstone.
	out, _, err = runCLI(t, "record",
		"--approach", "use client-side token refresh",
		"--scope", "internal/auth/token.go",
		"--locator", "go test ./internal/auth",
		"--yes",
	)
	if err != nil {
		t.Fatalf("re-record: %v", err)
	}
	if !strings.Contains(out, "tombstone #1 re-armed") {
		t.Fatalf("re-record output: %q", out)
	}
	out, _, err = runCLI(t, "inject", "--context", "client side token refresh in internal auth")
	if err != nil {
		t.Fatalf("inject after re-arm: %v", err)
	}
	if !strings.Contains(out, "[tombstone #1]") {
		t.Fatalf("re-armed tombstone must inject again, got %q", out)
	}
}

func TestFixtureDemoEvidenceLocatorFails(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	script, err := filepath.Abs(filepath.Join("..", "examples", "fixture-demo.sh"))
	if err != nil {
		t.Fatal(err)
	}
	scriptText, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(scriptText), "--- FAIL") {
		t.Fatal("examples/fixture-demo.sh must not hard-code FAIL output; it must capture a real go test run")
	}

	work := t.TempDir()
	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(), "DEADEND_DEMO_WORK="+work)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("examples/fixture-demo.sh failed: %v\n%s", err, out)
	}

	fixture := filepath.Join(work, "authservice")
	locator := exec.Command("go", "test", "./internal/auth", "-run", "TestTokenRefresh", "-count=1")
	locator.Dir = fixture
	out, err := locator.CombinedOutput()
	if err == nil {
		t.Fatalf("the recorded evidence locator must fail on the materialized fixture:\n%s", out)
	}
	if !strings.Contains(string(out), "--- FAIL: TestTokenRefresh") {
		t.Fatalf("locator output missing the failing test line:\n%s", out)
	}
	location := regexp.MustCompile(`token_test\.go:\d+: [^\n]*`).FindString(string(out))
	if location == "" {
		t.Fatalf("locator output missing the failing location:\n%s", out)
	}

	results, err := os.ReadFile(filepath.Join("..", "docs", "demo-results.json"))
	if err != nil {
		t.Fatal(err)
	}
	transcript, err := os.ReadFile(filepath.Join("..", "demo", "fixture", "before_after.md"))
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{
		"docs/demo-results.json":       string(results),
		"demo/fixture/before_after.md": string(transcript),
	} {
		if !strings.Contains(doc, "--- FAIL: TestTokenRefresh") {
			t.Fatalf("%s must record the real FAIL output", name)
		}
		if !strings.Contains(doc, location) {
			t.Fatalf("%s must record the real failing location %q", name, location)
		}
	}
}

// TestDemoReproductionIsScripted guards the two terminal reproducers: init
// prompts for hook confirmation on a TTY, so both the fixture script and the
// recording tape must pass --yes, and the recorded input hash must match the
// shipped script.
func TestDemoReproductionIsScripted(t *testing.T) {
	scriptPath := filepath.Join("..", "examples", "fixture-demo.sh")
	script, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `"$BIN" init --yes`) {
		t.Fatal("examples/fixture-demo.sh must run init with --yes so a TTY never blocks on the hook prompt")
	}

	tape, err := os.ReadFile(filepath.Join("..", "docs", "demo.tape"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tape), "deadend init --yes") {
		t.Fatal("docs/demo.tape must run init with --yes so the rendered GIF does not stall at the hook prompt")
	}

	var recorded struct {
		Inputs []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"inputs"`
	}
	raw, err := os.ReadFile(filepath.Join("..", "docs", "demo-results.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(script))
	found := false
	for _, in := range recorded.Inputs {
		if in.Path == "examples/fixture-demo.sh" {
			found = true
			if in.SHA256 != sum {
				t.Fatalf("docs/demo-results.json input hash for %s is %s, want %s", in.Path, in.SHA256, sum)
			}
		}
	}
	if !found {
		t.Fatal("docs/demo-results.json must record the examples/fixture-demo.sh input hash")
	}
}

func TestInjectSurvivesCorruptLine(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, _, err := runCLI(t, "record",
		"--approach", "use client-side token refresh",
		"--scope", "internal/auth",
		"--locator", "go test ./internal/auth",
		"--yes",
	); err != nil {
		t.Fatalf("record: %v", err)
	}

	f, err := os.OpenFile(filepath.Join(dir, ".deadend", "ledger.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{\"id\":\"broken\"\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	out, errOut, err := runCLI(t, "inject", "--context", "client side token refresh in internal auth")
	if err != nil {
		t.Fatalf("a corrupt ledger line must not fail the hook: %v", err)
	}
	if !strings.Contains(out, "[tombstone #1]") {
		t.Fatalf("the readable tombstone must still inject, got %q", out)
	}
	if !strings.Contains(errOut, "line 2") {
		t.Fatalf("the skipped record must be reported on stderr, got %q", errOut)
	}
}

func TestReviewRendersStatusAndAge(t *testing.T) {
	today := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	entries := []ledger.Entry{
		{
			Ordinal: 1,
			Tombstone: ledger.Tombstone{
				ID:        "aaaaaaaa",
				Approach:  "use client-side token refresh",
				Scope:     []string{"internal/auth"},
				Evidence:  ledger.Evidence{Kind: ledger.KindFailingTest, Locator: "go test ./internal/auth", ObservedAt: "2026-11-10"},
				Status:    ledger.StatusActive,
				CreatedAt: "2026-11-10",
				ExpiresAt: "2026-12-01",
			},
		},
		{
			Ordinal: 2,
			Tombstone: ledger.Tombstone{
				ID:         "bbbbbbbb",
				Approach:   "bump the JWT library to v9",
				Scope:      []string{"go.mod"},
				Evidence:   ledger.Evidence{Kind: ledger.KindBuildLog, Locator: "go build ./...", ObservedAt: "2026-11-01"},
				Status:     ledger.StatusRevived,
				CreatedAt:  "2026-11-01",
				ReviveWhen: "the module graph accepts go 1.25",
			},
		},
	}
	var b strings.Builder
	renderReview(&b, entries, today)
	got := b.String()
	for _, want := range []string{
		"2 tombstone(s): 1 injecting, 0 past due, 0 expired, 1 revived",
		"#1 [aaaaaaaa] active · 10 days old · injecting",
		"#2 [bbbbbbbb] revived · 19 days old · not injecting — revived",
		"expires: 2026-12-01",
		"revive when: the module graph accepts go 1.25",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("review missing %q:\n%s", want, got)
		}
	}
}

func TestCLILifecycleInjectsUnicodeScope(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}
	out, _, err := runCLI(t, "record",
		"--approach", "rewrite the refresh logic",
		"--scope", "刷新逻辑.go",
		"--locator", "go test ./...",
		"--yes",
	)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if !strings.Contains(out, "tombstone #1 recorded") {
		t.Fatalf("record output: %q", out)
	}

	out, _, err = runCLI(t, "inject", "--context", "fix 刷新逻辑.go")
	if err != nil {
		t.Fatalf("inject: %v", err)
	}
	if !strings.Contains(out, "<deadend-ledger active-tombstones>") || !strings.Contains(out, "[tombstone #1]") {
		t.Fatalf("a Unicode scope must inject tombstone #1, got %q", out)
	}

	out, _, err = runCLI(t, "inject", "--context", "bump the cli dependency version")
	if err != nil {
		t.Fatalf("unrelated inject: %v", err)
	}
	if out != "" {
		t.Fatalf("an unrelated prompt must inject nothing, got %q", out)
	}
}

func TestCLIRecordFromSubdirWritesRepoLedger(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "internal", "auth")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)
	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}

	// Recording from a subdirectory must append to the repo-root ledger and
	// never create a detached ledger inside the subdirectory.
	t.Chdir(sub)
	out, _, err := runCLI(t, "record",
		"--approach", "use client-side token refresh",
		"--scope", "token.go",
		"--locator", "go test ./internal/auth",
		"--revive-when", "the auth backend accepts idempotent refresh",
		"--yes",
	)
	if err != nil {
		t.Fatalf("record from subdir: %v", err)
	}
	if !strings.Contains(out, "tombstone #1 recorded") {
		t.Fatalf("record output: %q", out)
	}

	raw, err := os.ReadFile(filepath.Join(dir, ".deadend", "ledger.jsonl"))
	if err != nil {
		t.Fatalf("read repo ledger: %v", err)
	}
	if lines := strings.Count(strings.TrimRight(string(raw), "\n"), "\n") + 1; lines != 1 {
		t.Fatalf("repo ledger has %d lines, want 1:\n%s", lines, raw)
	}
	if _, err := os.Stat(filepath.Join(sub, ".deadend")); !os.IsNotExist(err) {
		t.Fatalf("subdir record must not create internal/auth/.deadend, stat err = %v", err)
	}

	// From the repo root show and inject see the same tombstone.
	t.Chdir(dir)
	showOut, _, err := runCLI(t, "show")
	if err != nil {
		t.Fatalf("show from root: %v", err)
	}
	if !strings.Contains(showOut, "#1 [") {
		t.Fatalf("show from root did not list tombstone #1:\n%s", showOut)
	}
	injectOut, _, err := runCLI(t, "inject", "--context", "client side token refresh in token.go")
	if err != nil {
		t.Fatalf("inject from root: %v", err)
	}
	if !strings.Contains(injectOut, "[tombstone #1]") {
		t.Fatalf("inject from root did not emit tombstone #1:\n%s", injectOut)
	}

	// show, review, inject and revive from the subdirectory resolve the same ledger.
	t.Chdir(sub)
	if out, _, err := runCLI(t, "show"); err != nil || !strings.Contains(out, "#1 [") {
		t.Fatalf("show from subdir: err=%v out=%q", err, out)
	}
	if out, _, err := runCLI(t, "review"); err != nil || !strings.Contains(out, "1 tombstone(s): 1 injecting") {
		t.Fatalf("review from subdir: err=%v out=%q", err, out)
	}
	if out, _, err := runCLI(t, "inject", "--context", "client side token refresh in token.go"); err != nil || !strings.Contains(out, "[tombstone #1]") {
		t.Fatalf("inject from subdir: err=%v out=%q", err, out)
	}
	id := ledger.NewID("use client-side token refresh", "go test ./internal/auth")
	out, _, err = runCLI(t, "revive", id)
	if err != nil {
		t.Fatalf("revive from subdir: %v", err)
	}
	if !strings.Contains(out, "tombstone #1 ("+id+") revived") {
		t.Fatalf("revive from subdir output: %q", out)
	}
	if out, _, err := runCLI(t, "review"); err != nil || !strings.Contains(out, "0 injecting, 0 past due, 0 expired, 1 revived") {
		t.Fatalf("review after subdir revive: err=%v out=%q", err, out)
	}
}

func TestCLIRecordOutsideRepoUsesCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, _, err := runCLI(t, "init", "--yes"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, _, err := runCLI(t, "record",
		"--approach", "use client-side token refresh",
		"--scope", "internal/auth/token.go",
		"--locator", "go test ./internal/auth",
		"--yes",
	); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".deadend", "ledger.jsonl")); err != nil {
		t.Fatalf("a directory with no repo marker must keep using the current directory: %v", err)
	}
}

func TestInjectTranscriptSkipsOversizedLine(t *testing.T) {
	dir := setupMatchingRepo(t)
	userLine := `{"type":"user","message":{"content":"try the client side token refresh in internal/auth/token.go"}}` + "\n"

	writeTranscript := func(name, first string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(first+userLine), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	payload := func(path string) string {
		t.Helper()
		b, err := json.Marshal(map[string]string{"transcript_path": path})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("oversized first line is skipped with a warning", func(t *testing.T) {
		path := writeTranscript("huge.jsonl", strings.Repeat("x", maxTranscriptLineBytes+1)+"\n")
		out, errOut, err := runCLIWithStdin(t, stdinFile(t, payload(path)), "inject")
		if err != nil {
			t.Fatalf("inject must exit 0 despite an oversized line: %v", err)
		}
		if !strings.Contains(out, "<deadend-ledger active-tombstones>") || !strings.Contains(out, "[tombstone #1]") {
			t.Fatalf("the tombstone must inject after an oversized first line, got %q", out)
		}
		if !strings.Contains(errOut, "longer than") || !strings.Contains(errOut, path) {
			t.Fatalf("oversized line must be reported on stderr, got %q", errOut)
		}
	})

	for _, tc := range []struct {
		name string
		size int
	}{
		{"small first line", 64},
		{"3 MiB first line", 3 * 1024 * 1024},
	} {
		t.Run(tc.name+" still injects without warning", func(t *testing.T) {
			path := writeTranscript(strings.ReplaceAll(tc.name, " ", "_")+".jsonl", strings.Repeat("y", tc.size)+"\n")
			out, errOut, err := runCLIWithStdin(t, stdinFile(t, payload(path)), "inject")
			if err != nil {
				t.Fatalf("inject: %v", err)
			}
			if !strings.Contains(out, "[tombstone #1]") {
				t.Fatalf("the tombstone must inject, got %q", out)
			}
			if errOut != "" {
				t.Fatalf("no warning expected for a %s, got %q", tc.name, errOut)
			}
		})
	}
}

func TestInjectWarnsOnUnreadableLedger(t *testing.T) {
	t.Run("chmod 000 ledger warns and exits 0", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can read a chmod 000 file")
		}
		dir := setupMatchingRepo(t)
		ledgerPath := filepath.Join(dir, ".deadend", "ledger.jsonl")
		if err := os.Chmod(ledgerPath, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(ledgerPath, 0o644) })

		out, errOut, err := runCLI(t, "inject", "--context", "client side token refresh in internal/auth/token.go")
		if err != nil {
			t.Fatalf("an unreadable ledger must not fail the hook: %v", err)
		}
		if out != "" {
			t.Fatalf("an unreadable ledger must not inject, got %q", out)
		}
		if !strings.Contains(errOut, ledgerPath) {
			t.Fatalf("the warning must name the ledger path, got %q", errOut)
		}
		if _, _, err := runCLI(t, "show"); err == nil {
			t.Fatal("strict show on an unreadable ledger must still exit nonzero")
		}
	})

	t.Run(".deadend as a regular file warns and exits 0", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if err := os.WriteFile(filepath.Join(dir, ".deadend"), []byte("not a directory"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, errOut, err := runCLI(t, "inject", "--context", "client side token refresh in internal/auth/token.go")
		if err != nil {
			t.Fatalf("ENOTDIR ledger must not fail the hook: %v", err)
		}
		if out != "" {
			t.Fatalf("ENOTDIR ledger must not inject, got %q", out)
		}
		want := filepath.Join(dir, ".deadend", "ledger.jsonl")
		if !strings.Contains(errOut, want) {
			t.Fatalf("the warning must name the ledger path %s, got %q", want, errOut)
		}
	})

	t.Run("missing ledger stays silent", func(t *testing.T) {
		t.Chdir(t.TempDir())
		out, errOut, err := runCLI(t, "inject", "--context", "client side token refresh in internal/auth/token.go")
		if err != nil || out != "" || errOut != "" {
			t.Fatalf("missing ledger: err=%v out=%q errOut=%q, want silent exit 0", err, out, errOut)
		}
	})
}

func TestInjectReportsTranscriptOpenFailure(t *testing.T) {
	dir := setupMatchingRepo(t)

	payload := func(path string) string {
		t.Helper()
		b, err := json.Marshal(map[string]string{"transcript_path": path})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	missing := filepath.Join(dir, "does-not-exist.jsonl")
	out, errOut, err := runCLIWithStdin(t, stdinFile(t, payload(missing)), "inject")
	if err != nil {
		t.Fatalf("a missing transcript must not fail the hook: %v", err)
	}
	if out != "" {
		t.Fatalf("a missing transcript must not inject, got %q", out)
	}
	if !strings.Contains(errOut, missing) || !strings.Contains(errOut, "transcript") {
		t.Fatalf("a missing transcript must be reported on stderr, got %q", errOut)
	}

	if os.Geteuid() == 0 {
		t.Skip("root can read a chmod 000 file")
	}
	unreadable := filepath.Join(dir, "unreadable.jsonl")
	if err := os.WriteFile(unreadable, []byte(
		`{"type":"user","message":{"content":"client side token refresh in internal/auth/token.go"}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(unreadable, 0o600) })

	out, errOut, err = runCLIWithStdin(t, stdinFile(t, payload(unreadable)), "inject")
	if err != nil {
		t.Fatalf("an unreadable transcript must not fail the hook: %v", err)
	}
	if out != "" {
		t.Fatalf("an unreadable transcript must not inject, got %q", out)
	}
	if !strings.Contains(errOut, unreadable) {
		t.Fatalf("an unreadable transcript must be reported on stderr, got %q", errOut)
	}
}

func TestCLIHandlesDevNullStdin(t *testing.T) {
	t.Run("record with no flags fails fast on /dev/null", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		null := devNullFile(t)

		type result struct {
			out, errOut string
			err         error
		}
		old := os.Stdin
		os.Stdin = null
		done := make(chan result, 1)
		go func() {
			var out, errOut bytes.Buffer
			err := execCLI(&out, &errOut, "record")
			done <- result{out.String(), errOut.String(), err}
		}()
		defer func() { os.Stdin = old }()

		select {
		case r := <-done:
			if r.err == nil || !strings.Contains(r.err.Error(), "approach is required: pass --approach or run interactively in a terminal") {
				t.Fatalf("record </dev/null: err = %v, want approach is required", r.err)
			}
			if strings.Contains(r.out, "(required)") {
				t.Fatalf("record </dev/null must not print interactive prompts, got %q", r.out)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("record < /dev/null hung instead of treating stdin as non-TTY")
		}
		if _, err := os.Stat(filepath.Join(dir, ".deadend", "ledger.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("a failed record must not create a ledger file, stat err = %v", err)
		}
	})

	t.Run("fully flagged record on /dev/null matches an empty pipe", func(t *testing.T) {
		nullDir := t.TempDir()
		t.Chdir(nullDir)
		out, _, err := runCLIWithStdin(t, devNullFile(t), "record",
			"--approach", "a", "--scope", "s", "--locator", "l")
		if err != nil {
			t.Fatalf("flagged record </dev/null: %v", err)
		}
		if !strings.Contains(out, "tombstone #1 recorded") || strings.Contains(out, "(required)") {
			t.Fatalf("flagged record </dev/null output: %q", out)
		}

		pipeDir := t.TempDir()
		t.Chdir(pipeDir)
		pipeOut, _, err := runCLIWithStdin(t, stdinFile(t, ""), "record",
			"--approach", "a", "--scope", "s", "--locator", "l")
		if err != nil {
			t.Fatalf("empty-pipe record: %v", err)
		}
		if !strings.Contains(pipeOut, "tombstone #1 recorded") {
			t.Fatalf("empty-pipe record output: %q", pipeOut)
		}
		if out != pipeOut {
			t.Fatalf("record </dev/null output differs from empty pipe:\n/dev/null:\n%s\npipe:\n%s", out, pipeOut)
		}
	})

	t.Run("--yes record on /dev/null records tombstone #1", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		out, _, err := runCLIWithStdin(t, devNullFile(t), "record",
			"--yes", "--approach", "a", "--scope", "s", "--locator", "l")
		if err != nil {
			t.Fatalf("--yes record </dev/null: %v", err)
		}
		if !strings.Contains(out, "tombstone #1 recorded") {
			t.Fatalf("--yes record output: %q", out)
		}
	})

	t.Run("inject on /dev/null exits 0 with empty output", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		out, errOut, err := runCLIWithStdin(t, devNullFile(t), "inject")
		if err != nil || out != "" || errOut != "" {
			t.Fatalf("inject </dev/null: err=%v out=%q errOut=%q, want exit 0 with empty output", err, out, errOut)
		}
	})

	t.Run("hook payload on stdin still injects", func(t *testing.T) {
		setupMatchingRepo(t)
		payload := `{"prompt":"client side token refresh in internal/auth/token.go"}`
		out, errOut, err := runCLIWithStdin(t, stdinFile(t, payload), "inject")
		if err != nil {
			t.Fatalf("hook payload inject: %v", err)
		}
		if !strings.Contains(out, "[tombstone #1]") {
			t.Fatalf("hook payload must inject tombstone #1, got %q", out)
		}
		if errOut != "" {
			t.Fatalf("hook payload inject stderr: %q", errOut)
		}
	})
}

// markerWriter runs onSeen when the written output first contains marker, so a
// test can inspect the settings file at the exact moment the diff is printed.
type markerWriter struct {
	marker string
	seen   bool
	onSeen func()
	buf    bytes.Buffer
}

func (w *markerWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if !w.seen && strings.Contains(w.buf.String(), w.marker) {
		w.seen = true
		if w.onSeen != nil {
			w.onSeen()
		}
	}
	return n, err
}

func TestInitShowsDiffBeforeWriting(t *testing.T) {
	settings := `{
  "permissions": {"allow": ["Bash(go test:*)"]},
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "lint.sh"}]}]}
}`
	cases := []struct {
		name string
		args []string
	}{
		{"--yes scripted", []string{"init", "--yes"}},
		{"non-TTY scripted (</dev/null)", []string{"init"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			settingsPath := filepath.Join(dir, ".claude", "settings.json")
			if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(settingsPath, []byte(settings), 0o644); err != nil {
				t.Fatal(err)
			}

			w := &markerWriter{marker: "merging hook lines into .claude/settings.json:"}
			w.onSeen = func() {
				raw, err := os.ReadFile(settingsPath)
				if err != nil {
					t.Errorf("read settings while diff printed: %v", err)
					return
				}
				if string(raw) != settings {
					t.Errorf("settings.json was written before the diff was printed:\n%s", raw)
				}
			}

			old := os.Stdin
			os.Stdin = devNullFile(t)
			defer func() { os.Stdin = old }()
			var errOut bytes.Buffer
			if err := execCLI(w, &errOut, tc.args...); err != nil {
				t.Fatalf("init: %v (stderr %q)", err, errOut.String())
			}
			if !w.seen {
				t.Fatalf("init printed no hook diff:\n%s", w.buf.String())
			}
			out := w.buf.String()
			if !strings.Contains(out, "+ ") || !strings.Contains(out, "deadend inject") {
				t.Fatalf("diff must show the injected hook lines:\n%s", out)
			}
			raw, err := os.ReadFile(settingsPath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), `"SessionStart"`) || !strings.Contains(string(raw), `"UserPromptSubmit"`) {
				t.Fatalf("settings.json missing hook entries after init:\n%s", raw)
			}
		})
	}
}

func TestInitPreservesExistingSettings(t *testing.T) {
	original := `{
  "seed": 1234567890123456789,
  "permissions": {"allow": ["Bash(go test:*)"]},
  "unknownField": {"keep": [1, 2, 3]},
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "lint.sh", "unknownField": true}]}]}
}`

	t.Run("preserves large integers, permissions and unknown fields", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		path := filepath.Join(dir, ".claude", "settings.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"seed": 1234567890123456789`) {
			t.Fatalf("large integer must be preserved exactly:\n%s", raw)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var settings map[string]any
		if err := dec.Decode(&settings); err != nil {
			t.Fatal(err)
		}
		if seed, ok := settings["seed"].(json.Number); !ok || seed.String() != "1234567890123456789" {
			t.Fatalf("seed = %#v, want json.Number 1234567890123456789", settings["seed"])
		}
		if _, ok := settings["permissions"]; !ok {
			t.Fatal("permissions block was dropped")
		}
		if _, ok := settings["unknownField"]; !ok {
			t.Fatal("unknown top-level field was dropped")
		}
		hooksMap, ok := settings["hooks"].(map[string]any)
		if !ok {
			t.Fatal("hooks map missing")
		}
		if _, ok := hooksMap["SessionStart"]; !ok {
			t.Fatal("SessionStart hook missing")
		}
		if _, ok := hooksMap["UserPromptSubmit"]; !ok {
			t.Fatal("UserPromptSubmit hook missing")
		}
		pre := hooksMap["PreToolUse"].([]any)
		entry := pre[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		if _, ok := entry["unknownField"]; !ok {
			t.Fatal("unknown hook field was dropped")
		}
	})

	t.Run("read-only settings fails the write and stays byte-identical", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses read-only file permissions")
		}
		dir := t.TempDir()
		t.Chdir(dir)
		path := filepath.Join(dir, ".claude", "settings.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(original), 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0o644) })

		_, _, err := runCLI(t, "init", "--yes")
		if err == nil {
			t.Fatal("init must fail when settings.json cannot be written")
		}
		if !strings.Contains(err.Error(), path) {
			t.Fatalf("write error should name %s, got: %v", path, err)
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(raw) != original {
			t.Fatal("read-only settings.json must stay byte-identical")
		}
	})

	t.Run("fresh repo creates settings with both hooks", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		if _, _, err := runCLI(t, "init", "--yes"); err != nil {
			t.Fatalf("init: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"SessionStart", "UserPromptSubmit", "deadend inject"} {
			if !strings.Contains(string(raw), want) {
				t.Fatalf("fresh settings missing %q:\n%s", want, raw)
			}
		}
	})
}
