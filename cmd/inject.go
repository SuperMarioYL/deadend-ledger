package cmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/deadend-ledger/internal/inject"
	"github.com/SuperMarioYL/deadend-ledger/internal/ledger"
)

const (
	maxTranscriptMessages  = 3
	maxTranscriptRunes     = 8000
	maxTranscriptLineBytes = 4 * 1024 * 1024
)

var injectFlags struct {
	context string
}

var injectCmd = &cobra.Command{
	Use:   "inject",
	Short: "Print the tombstone block for a task context (Claude Code hook entry point)",
	Long: `Reads the Claude Code hook payload on stdin (UserPromptSubmit prompt,
SessionStart transcript) or --context, scores it against live tombstones and
prints matched tombstones as a fixed block for planning context.

No match, no output. No ledger, no output. No model call, no network.`,
	SilenceUsage: true,
	RunE:         runInject,
}

func init() {
	injectCmd.Flags().StringVar(&injectFlags.context, "context", "", "task context text (default: read the hook payload on stdin)")
	rootCmd.AddCommand(injectCmd)
}

func runInject(cmd *cobra.Command, args []string) error {
	repo, err := repoRoot()
	if err != nil {
		return err
	}

	context := injectFlags.context
	if context == "" {
		if isTerminal(os.Stdin) {
			return errors.New("no task context: pass --context or pipe the Claude Code hook payload on stdin")
		}
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		context = hookContext(data, cmd.ErrOrStderr())
	}
	if strings.TrimSpace(context) == "" {
		return nil
	}

	// A hook must never break a session: unreadable ledger records are
	// reported once and skipped, so every readable tombstone still applies.
	entries, skipped := ledger.Open(repo).LoadBestEffort()
	for _, problem := range skipped {
		fmt.Fprintf(cmd.ErrOrStderr(), "deadend inject: skipping unreadable ledger record: %v\n", problem)
	}
	fmt.Fprint(cmd.OutOrStdout(), inject.Block(entries, context, time.Now()))
	return nil
}

// hookContext extracts the task context from a Claude Code hook payload:
// the prompt for UserPromptSubmit, the recent user messages for SessionStart.
// Anything unparseable degrades to raw text; anything that fails to yield
// context yields none — a hook must never break a session. Transcript read
// problems are reported to warn.
func hookContext(data []byte, warn io.Writer) string {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return ""
	}
	var payload struct {
		Prompt         string `json:"prompt"`
		TranscriptPath string `json:"transcript_path"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return capRunes(text, maxTranscriptRunes) // plain text, not a hook payload
	}
	if p := strings.TrimSpace(payload.Prompt); p != "" {
		return p
	}
	if payload.TranscriptPath != "" {
		return transcriptContext(payload.TranscriptPath, warn)
	}
	return ""
}

// transcriptContext pulls the last few user messages out of a Claude Code
// session transcript (JSONL). Best effort by design: a line over
// maxTranscriptLineBytes is skipped so it cannot hide later messages, and
// read failures are reported to warn once without failing the hook.
func transcriptContext(path string, warn io.Writer) string {
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(warn, "deadend inject: reading transcript %s: %v\n", path, err)
		return ""
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	ring := make([]string, 0, maxTranscriptMessages)
	lineNo := 0
	for {
		line, tooLong, err := readBoundedLine(reader, maxTranscriptLineBytes)
		if err == nil || len(line) > 0 || tooLong {
			lineNo++
			switch {
			case tooLong:
				fmt.Fprintf(warn, "deadend inject: skipping transcript %s line %d: longer than %d bytes\n",
					path, lineNo, maxTranscriptLineBytes)
			case len(line) > 0:
				if text := transcriptUserText(line); text != "" {
					ring = append(ring, capRunes(text, 2000))
					if len(ring) > maxTranscriptMessages {
						ring = ring[1:]
					}
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				fmt.Fprintf(warn, "deadend inject: reading transcript %s: %v\n", path, err)
			}
			break
		}
	}
	return capRunes(strings.Join(ring, "\n"), maxTranscriptRunes)
}

// readBoundedLine reads one line from r up to limit bytes. A line that
// exceeds limit is drained and reported as tooLong rather than stopping the
// reader, so one oversized transcript entry cannot hide the messages after it.
func readBoundedLine(r *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	var buf []byte
	for {
		chunk, isPrefix, readErr := r.ReadLine()
		if !tooLong {
			if len(buf)+len(chunk) > limit {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if !isPrefix {
			return buf, tooLong, readErr
		}
		if readErr != nil {
			return buf, tooLong, readErr
		}
	}
}

// transcriptUserText extracts the text of one transcript line when it is a
// user message.
func transcriptUserText(raw []byte) string {
	var line struct {
		Type    string `json:"type"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &line) != nil || line.Type != "user" {
		return ""
	}
	return userText(line.Message.Content)
}

// userText extracts plain text from a message content field, which Claude
// Code transcripts represent either as a string or as a block array.
func userText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(content, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return ""
	}
	var texts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			texts = append(texts, strings.TrimSpace(b.Text))
		}
	}
	return strings.Join(texts, "\n")
}

func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
