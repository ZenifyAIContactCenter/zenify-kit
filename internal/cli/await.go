package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/brokerclient"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/spf13/cobra"
)

// awaitKinds are the only human gates an unattended run may stop at.
var awaitKinds = []string{"spec", "plan", "data-write", "irreversible", "needs-human", "question", "handoff"}

// awaitRecord is what the worker host picks up from $ZENIFY_HOME/await/.
type awaitRecord struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Summary   string    `json:"summary"`
	Files     []string  `json:"files"`
	Command   string    `json:"command"`
	Task      string    `json:"task"`
	Repo      string    `json:"repo"`
	Branch    string    `json:"branch"`
	Cwd       string    `json:"cwd"`
	CreatedAt time.Time `json:"created_at"`
	// Questions is set only for kind "question"; zenie reads it.
	Questions []awaitQuestion `json:"questions,omitempty"`
	// To is set only for kind "handoff": who takes the work (name or @username); zenie reads it.
	To string `json:"to,omitempty"`
}

// awaitOption is one answer a person can tap: a short label, what it means,
// and what follows from choosing it.
type awaitOption struct {
	Label       string `json:"label"`
	Detail      string `json:"detail"`
	Consequence string `json:"consequence"`
}

// awaitQuestion is the one structured question put to people. Recommended is
// the required index of the option the agent suggests; DefaultIfSilent is the index
// applied when nobody answers in time, or nil to apply none. Audience is
// "business", "technical" or "reporter" (the person who reported the item; the
// host picks who that is).
type awaitQuestion struct {
	Text            string        `json:"text"`
	Situation       string        `json:"situation"`
	Options         []awaitOption `json:"options"`
	Recommended     *int          `json:"recommended"`
	DefaultIfSilent *int          `json:"default_if_silent"`
	Audience        string        `json:"audience"`
}

const (
	maxAwaitQuestions = 1
	minAwaitOptions   = 2
	maxAwaitOptions   = 4
	maxLabelRunes     = 24
	maxTextRunes      = 300
	maxSituationRunes = 600
	maxDetailRunes    = 200
)

// loadAwaitQuestions reads and validates the --questions file.
func loadAwaitQuestions(path string) ([]awaitQuestion, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304 -- path is the caller's own --questions flag
	if err != nil {
		return nil, fmt.Errorf("--questions %s: %w", path, err)
	}
	var qs []awaitQuestion
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&qs); err != nil {
		return nil, fmt.Errorf("--questions %s: want a JSON array of one {text, situation, options[{label,detail,consequence}], recommended, default_if_silent, audience}: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("--questions %s: unexpected data after the JSON array", path)
	}
	if len(qs) != maxAwaitQuestions {
		return nil, fmt.Errorf("--questions: want exactly %d question, got %d", maxAwaitQuestions, len(qs))
	}
	q := &qs[0]
	if strings.TrimSpace(q.Text) == "" {
		return nil, fmt.Errorf("--questions: question 1 text is empty")
	}
	if n := utf8.RuneCountInString(q.Text); n > maxTextRunes {
		return nil, fmt.Errorf("--questions: question 1 text has %d characters, want at most %d", n, maxTextRunes)
	}
	if strings.TrimSpace(q.Situation) == "" {
		return nil, fmt.Errorf("--questions: question 1 situation is empty")
	}
	if n := utf8.RuneCountInString(q.Situation); n > maxSituationRunes {
		return nil, fmt.Errorf("--questions: question 1 situation has %d characters, want at most %d", n, maxSituationRunes)
	}
	if len(q.Options) < minAwaitOptions || len(q.Options) > maxAwaitOptions {
		return nil, fmt.Errorf("--questions: question 1 options has %d entries, want %d-%d", len(q.Options), minAwaitOptions, maxAwaitOptions)
	}
	for i, o := range q.Options {
		if strings.TrimSpace(o.Label) == "" {
			return nil, fmt.Errorf("--questions: question 1 option %d label is empty", i+1)
		}
		if n := utf8.RuneCountInString(o.Label); n > maxLabelRunes {
			return nil, fmt.Errorf("--questions: question 1 option %d label has %d characters, want at most %d", i+1, n, maxLabelRunes)
		}
		if strings.TrimSpace(o.Detail) == "" {
			return nil, fmt.Errorf("--questions: question 1 option %d detail is empty", i+1)
		}
		if n := utf8.RuneCountInString(o.Detail); n > maxDetailRunes {
			return nil, fmt.Errorf("--questions: question 1 option %d detail has %d characters, want at most %d", i+1, n, maxDetailRunes)
		}
		if strings.TrimSpace(o.Consequence) == "" {
			return nil, fmt.Errorf("--questions: question 1 option %d consequence is empty", i+1)
		}
		if n := utf8.RuneCountInString(o.Consequence); n > maxDetailRunes {
			return nil, fmt.Errorf("--questions: question 1 option %d consequence has %d characters, want at most %d", i+1, n, maxDetailRunes)
		}
	}
	if q.Recommended == nil {
		return nil, fmt.Errorf("--questions: question 1 recommended is required")
	}
	if *q.Recommended < 0 || *q.Recommended >= len(q.Options) {
		return nil, fmt.Errorf("--questions: question 1 recommended %d, want 0-%d", *q.Recommended, len(q.Options)-1)
	}
	if d := q.DefaultIfSilent; d != nil && (*d < 0 || *d >= len(q.Options)) {
		return nil, fmt.Errorf("--questions: question 1 default_if_silent %d, want null or 0-%d", *d, len(q.Options)-1)
	}
	if q.Audience != "business" && q.Audience != "technical" && q.Audience != "reporter" {
		return nil, fmt.Errorf("--questions: question 1 audience %q, want business, technical or reporter", q.Audience)
	}
	return qs, nil
}

func awaitDir() string {
	return filepath.Join(zenifyHome(os.Getenv, os.UserHomeDir), "await")
}

// maxCommandFile caps --command-file: a lead command is one short chain.
const maxCommandFile = 8 * 1024

// awaitEndTurnLine is printed instead of exiting 8 when ZNF_AWAIT=end-turn: a
// session that cannot exit (self-hosted) ends its turn on seeing it.
const awaitEndTurnLine = "await recorded: end your turn now and do nothing else"

func newAwaitCmd() *cobra.Command {
	var summary, command, commandFile, questions, to string
	var files []string
	cmd := &cobra.Command{
		Use:   "await <kind>",
		Short: "Dừng chạy không người ở một cổng cần người duyệt (thoát mã 8)", //znf:allow-lang
		Long:  "Các kind hợp lệ: " + strings.Join(awaitKinds, ", "),            //znf:allow-lang
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if commandFile != "" {
				if command != "" {
					return exitcode.New(exitcode.BadArgs, fmt.Errorf("use --command or --command-file, not both"))
				}
				if args[0] != "data-write" {
					return exitcode.New(exitcode.BadArgs, fmt.Errorf("--command-file is only for data-write"))
				}
				f, err := os.Open(commandFile) //nolint:gosec // G304 -- the agent names its own command file
				if err != nil {
					return exitcode.New(exitcode.BadArgs, fmt.Errorf("--command-file %s: %w", commandFile, err))
				}
				defer func() { _ = f.Close() }()
				b, err := io.ReadAll(io.LimitReader(f, maxCommandFile+1))
				if err != nil {
					return exitcode.New(exitcode.BadArgs, fmt.Errorf("--command-file %s: %w", commandFile, err))
				}
				if len(b) > maxCommandFile {
					return exitcode.New(exitcode.BadArgs, fmt.Errorf("--command-file %s: command file too large (max %d bytes)", commandFile, maxCommandFile))
				}
				command = strings.TrimSpace(string(b))
			}
			id, err := awaitNow(args[0], summary, command, questions, to, files)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), id)
			if os.Getenv("ZNF_AWAIT") == "end-turn" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), awaitEndTurnLine)
				return nil
			}
			return exitcode.New(exitcode.Awaiting, fmt.Errorf("awaiting human: %s (%s)", args[0], id))
		},
	}
	cmd.Flags().StringVar(&summary, "summary", "", "tóm tắt điều cần người quyết định")                   //znf:allow-lang
	cmd.Flags().StringArrayVar(&files, "file", nil, "file người cần xem (lặp được)")                      //znf:allow-lang
	cmd.Flags().StringVar(&command, "command", "", "lệnh người cần chạy (data-write)")                    //znf:allow-lang
	cmd.Flags().StringVar(&commandFile, "command-file", "", "file chứa lệnh người cần chạy (data-write)") //znf:allow-lang
	cmd.Flags().StringVar(&questions, "questions", "", "file JSON một câu hỏi có khuôn (question)")       //znf:allow-lang
	cmd.Flags().StringVar(&to, "to", "", "tên hoặc @username người nhận việc (handoff)")                  //znf:allow-lang
	cmd.AddCommand(newAwaitShowCmd())
	return cmd
}

func newAwaitShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "In bản ghi await theo id", //znf:allow-lang
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if id == "" || filepath.Base(id) != id || strings.HasPrefix(id, ".") {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("invalid await id %q", id))
			}
			b, err := os.ReadFile(filepath.Join(awaitDir(), id+".json")) //nolint:gosec // G304 -- id is validated as a bare file name above
			if err != nil {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("no await record %q", id))
			}
			_, _ = cmd.OutOrStdout().Write(b)
			return nil
		},
	}
}

// awaitNow builds and writes one await record and returns its id. An invalid
// request (not autonomous, unknown kind, empty summary, …) is BadArgs.
func awaitNow(kind, summary, command, questionsPath, to string, files []string) (string, error) {
	rec, err := buildAwaitRecord(kind, summary, command, questionsPath, to, files)
	if err != nil {
		return "", exitcode.New(exitcode.BadArgs, err)
	}
	if err := writeAwaitRecord(rec); err != nil {
		return "", err
	}
	return rec.ID, nil
}

func buildAwaitRecord(kind, summary, command, questionsPath, to string, files []string) (awaitRecord, error) {
	if os.Getenv("ZNF_AUTONOMOUS") != "1" {
		return awaitRecord{}, fmt.Errorf("zenify await only works in autonomous mode (ZNF_AUTONOMOUS=1)")
	}
	valid := false
	for _, k := range awaitKinds {
		valid = valid || k == kind
	}
	if !valid {
		return awaitRecord{}, fmt.Errorf("unknown kind %q, want one of: %s", kind, strings.Join(awaitKinds, ", "))
	}
	if strings.TrimSpace(summary) == "" {
		return awaitRecord{}, fmt.Errorf("--summary is required: what the person must decide")
	}
	if kind == "data-write" && !strings.Contains(command, "zenify data run --prd --write") {
		return awaitRecord{}, fmt.Errorf("data-write needs --command or --command-file with the `zenify data run --prd --write` command a lead runs")
	}
	var questions []awaitQuestion
	switch {
	case kind == "question":
		if questionsPath == "" {
			return awaitRecord{}, fmt.Errorf("question needs --questions <file> with a JSON array of one {text, situation, options[{label,detail,consequence}], recommended, default_if_silent, audience}")
		}
		qs, err := loadAwaitQuestions(questionsPath)
		if err != nil {
			return awaitRecord{}, err
		}
		questions = qs
	case questionsPath != "":
		return awaitRecord{}, fmt.Errorf("--questions is only for kind question")
	}
	to = strings.TrimSpace(to)
	switch {
	case kind == "handoff" && to == "":
		return awaitRecord{}, fmt.Errorf("handoff needs --to <name or @username>")
	case kind != "handoff" && to != "":
		return awaitRecord{}, fmt.Errorf("--to is only for kind handoff")
	case utf8.RuneCountInString(to) > 100 || strings.IndexFunc(to, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0:
		return awaitRecord{}, fmt.Errorf("--to must be one name or @username: at most 100 characters, printable characters only")
	}
	abs := make([]string, 0, len(files))
	for _, f := range files {
		a, err := filepath.Abs(f)
		if err != nil {
			return awaitRecord{}, err
		}
		if _, err := os.Stat(a); err != nil {
			return awaitRecord{}, fmt.Errorf("--file %s: %w", f, err)
		}
		abs = append(abs, a)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return awaitRecord{}, err
	}
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return awaitRecord{}, err
	}
	now := time.Now().UTC()
	rec := awaitRecord{
		ID:        fmt.Sprintf("%s-%s-%s", kind, now.Format("20060102T150405Z"), hex.EncodeToString(rnd[:])),
		Kind:      kind,
		Summary:   summary,
		Files:     abs,
		Command:   command,
		Cwd:       cwd,
		CreatedAt: now,
		Questions: questions,
		To:        to,
	}
	if task, ok := brokerclient.TaskHeader(); ok {
		rec.Task = task
	}
	// Outside a git repo (or on an unborn branch) these stay empty.
	r := gitx.ExecRunner()
	if b, err := r.Run(cwd, "rev-parse", "--show-toplevel"); err == nil {
		rec.Repo = strings.TrimSpace(string(b))
	}
	if b, err := r.Run(cwd, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		rec.Branch = strings.TrimSpace(string(b))
	}
	return rec, nil
}

func writeAwaitRecord(rec awaitRecord) error {
	dir := awaitDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	// Written to .<id>.json.tmp then renamed, so the host never reads half a record.
	tmp := filepath.Join(dir, "."+rec.ID+".json.tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304 -- rec.ID is generated by buildAwaitRecord
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, rec.ID+".json")); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
