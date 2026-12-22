package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/trackstats"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/update"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/version"
	"github.com/spf13/cobra"
)

const trackSep = " · "

// trackMerged asks whether a PR is merged; a test replaces it at the gh boundary.
var trackMerged trackstats.MergedFunc = trackstats.GhMerged

// trackPRStatus fetches an open PR's review state; a test replaces it at the gh boundary.
var trackPRStatus trackstats.PRStatusFunc = trackstats.GhPRStatus

// trackPRTitle fetches a PR title; a test replaces it at the gh boundary.
var trackPRTitle = trackstats.GhPRTitle

// trackReview fetches a merged PR's review data; a test replaces it at the gh boundary.
var trackReview trackstats.ReviewFunc = trackstats.GhReview

// reviewsPerCycle caps the review snapshots one stats run takes, so a backlog of merged PRs
// costs a few gh calls per recheck window instead of one long pass.
const reviewsPerCycle = 5

// mergedRecheck is how long a gh merged check stays fresh before stats asks again.
const mergedRecheck = 5 * time.Minute

var (
	trackIDRe     = regexp.MustCompile(`^(cook|fix|hotfix|task)-\d{6}-[0-9a-f]{4}$`)
	trackKinds    = []string{"cook", "fix", "hotfix", "task"}
	trackSteps    = []string{"lint", "build", "contract", "behaviour", "review"}
	trackFindings = regexp.MustCompile(`^\d+,\d+,\d+,\d+$`)
	trackTasksRe  = regexp.MustCompile(`^Task \d+: complete`)
)

func newTrackCmd() *cobra.Command {
	var ws string
	c := &cobra.Command{
		Use:   "track",
		Short: "Ghi và báo cáo các lượt cook/fix/hotfix cho pane dev track", //znf:allow-lang
		Long: "Ghi các dòng start/est/ship/fix/ci/end/plan vào <workspace>/.zenify/track/log.md và in số liệu\n" + //znf:allow-lang
			"cho pane. Mặc định bật; tắt bằng `zenify feature track off` — khi tắt, mọi lệnh ghi in `track: off` và\n" + //znf:allow-lang
			"không ghi gì.", //znf:allow-lang
	}
	c.PersistentFlags().StringVar(&ws, "workspace", "", "workspace root (default: resolved from the current directory)")
	c.AddCommand(
		newTrackStartCmd(&ws), newTrackEstCmd(&ws), newTrackShipCmd(&ws),
		newTrackFixCmd(&ws), newTrackCICmd(&ws), newTrackEndCmd(&ws), newTrackStatsCmd(&ws),
		newTrackBacklogCmd(&ws), newTrackOnboardCmd(&ws), newTrackPlanCmd(&ws),
		newTrackCloseDayCmd(&ws),
	)
	return c
}

// trackWorkspace resolves the workspace and whether the track feature is on.
func trackWorkspace(flag string) (string, bool, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", false, exitcode.New(exitcode.Fail, err)
	}
	ws, _, ok := resolveWorkspace(cwd, flag, os.Getenv, os.UserHomeDir)
	if !ok {
		return "", false, exitcode.New(exitcode.BadArgs, errors.New("no workspace found; pass --workspace"))
	}
	feats, err := manifest.ReadFeatures(filepath.Join(ws, ".zenify-overlay.yaml"))
	if err != nil {
		return "", false, exitcode.New(exitcode.Fail, err)
	}
	return ws, feats["track"], nil
}

func badTrack(format string, a ...any) error {
	return exitcode.New(exitcode.BadArgs, fmt.Errorf(format, a...))
}

// trackRow builds one validated log row for a writing subcommand.
type trackRow func(args []string) (kind string, fields []string, needStarted bool, err error)

// runTrackWrite is the shared flow of every writing subcommand: feature gate,
// validation, started/ended checks, then one append.
func runTrackWrite(w io.Writer, flag string, nargs int, args []string, build trackRow) error {
	ws, on, err := trackWorkspace(flag)
	if err != nil {
		return err
	}
	if !on {
		_, err = fmt.Fprintln(w, "track: off")
		return err
	}
	if len(args) != nargs {
		return badTrack("expected %d argument(s), got %d", nargs, len(args))
	}
	kind, fields, needStarted, err := build(args)
	if err != nil {
		return err
	}
	logPath := filepath.Join(ws, ".zenify", "track", "log.md")
	unlock, err := lockTrackLog(logPath)
	if err != nil {
		return err
	}
	defer releaseTrackLock(os.Stderr, logPath, unlock)
	if needStarted {
		if err := checkTrackID(logPath, args[0], kind == "end"); err != nil {
			return err
		}
	}
	if err := appendTrackRow(logPath, kind, fields); err != nil {
		return err
	}
	if kind == "end" {
		// The hook unbinds the session only on this line, so a failed end keeps the binding.
		_, err = fmt.Fprintf(w, "track: ended %s\n", args[0])
	}
	return err
}

func appendTrackRow(logPath, kind string, fields []string) error {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o750); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	line := time.Now().UTC().Format(time.RFC3339) + trackSep + kind + trackSep + strings.Join(fields, trackSep) + "\n"
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644) //nolint:gosec // G302/G304 -- path is computed from the resolved workspace
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	if _, err := f.Write([]byte(line)); err != nil {
		_ = f.Close()
		return exitcode.New(exitcode.Fail, err)
	}
	if err := f.Close(); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	return nil
}

// checkTrackID fails unless id has a start row, and (for end) no end row yet.
func checkTrackID(logPath, id string, forEnd bool) error {
	f, err := os.Open(logPath) //nolint:gosec // G304 -- computed from the resolved workspace
	if errors.Is(err, os.ErrNotExist) {
		return badTrack("id %s was never started", id)
	}
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	defer f.Close() //nolint:errcheck // read-only
	started, ended := false, false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), trackSep)
		if len(p) < 3 || p[2] != id {
			continue
		}
		switch p[1] {
		case "start":
			started = true
		case "end":
			ended = true
		}
	}
	if err := sc.Err(); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	if !started {
		return badTrack("id %s was never started", id)
	}
	if forEnd && ended {
		return badTrack("id %s already ended", id)
	}
	return nil
}

func validTrackID(id string) error {
	if !trackIDRe.MatchString(id) {
		return badTrack("invalid track id %q", id)
	}
	return nil
}

func validTrackText(name, v string) error {
	if v == "" || strings.ContainsAny(v, "\r\n") || strings.Contains(v, trackSep) {
		return badTrack("invalid %s %q", name, v)
	}
	return nil
}

func oneOf(name, v string, allowed ...string) error {
	if !slices.Contains(allowed, v) {
		return badTrack("--%s must be one of %s, got %q", name, strings.Join(allowed, "|"), v)
	}
	return nil
}

func newTrackID(kind string, now time.Time) (string, error) {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return kind + "-" + now.Format("060102") + "-" + hex.EncodeToString(b[:]), nil
}

// unusedTrackID draws ids until one has no start row in the log (FR-7.2: ids never repeat).
func unusedTrackID(logPath, kind string, now time.Time) (string, error) {
	for range 16 {
		id, err := newTrackID(kind, now)
		if err != nil {
			return "", err
		}
		used, err := trackIDStarted(logPath, id)
		if err != nil {
			return "", err
		}
		if !used {
			return id, nil
		}
	}
	return "", fmt.Errorf("no unused %s id left for %s after 16 draws", kind, now.Format("060102"))
}

// trackIDStarted reports whether log.md already has a start row for id.
func trackIDStarted(logPath, id string) (bool, error) {
	b, err := os.ReadFile(logPath) //nolint:gosec // G304 -- computed from the resolved workspace
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.Contains(string(b), trackSep+"start"+trackSep+id+trackSep), nil
}

// trackIDShipped reports whether log.md has a ship row for id.
func trackIDShipped(logPath, id string) (bool, error) {
	b, err := os.ReadFile(logPath) //nolint:gosec // G304 -- computed from the resolved workspace
	if err != nil {
		return false, err
	}
	return strings.Contains(string(b), trackSep+"ship"+trackSep+id+trackSep), nil
}

func newTrackStartCmd(ws *string) *cobra.Command {
	var kind, repo, est, from string
	c := &cobra.Command{
		Use:   "start --kind cook|fix|hotfix|task --repo <repo> --est S|M|L|- [--from <bid|issue url|sdd id>]",
		Short: "Mở một lượt theo dõi và in id của nó", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			w := cmd.OutOrStdout()
			wsDir, on, err := trackWorkspace(*ws)
			if err != nil {
				return err
			}
			if !on {
				_, err = fmt.Fprintln(w, "track: off")
				return err
			}
			if err := oneOf("kind", kind, trackKinds...); err != nil {
				return err
			}
			if err := oneOf("est", est, "S", "M", "L", "-"); err != nil {
				return err
			}
			if err := validTrackText("--repo", repo); err != nil {
				return err
			}
			if from != "" {
				// Resolve before the log lock: stats read the log and may wait on gh.
				if from, err = resolveRef(cmd.ErrOrStderr(), filepath.Dir(trackLogPath(wsDir)), wsDir, from, scopeBacklog, time.Now()); err != nil {
					return err
				}
			}
			id, err := runTrackStart(cmd.ErrOrStderr(), trackLogPath(wsDir), kind, repo, est, from)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(w, "track: %s\n", id)
			return err
		},
	}
	c.Flags().StringVar(&kind, "kind", "", "cook|fix|hotfix|task")
	c.Flags().StringVar(&repo, "repo", "", "target repo name")
	c.Flags().StringVar(&est, "est", "-", "size estimate S|M|L, or - when not known yet")
	c.Flags().StringVar(&from, "from", "", "backlog id, issue URL or SDD id (repos/<...>/progress.md:<line>) this run takes; fails when another item already took it")
	return c
}

// runTrackStart validates --from, picks an id and appends the start row, all
// under one log lock.
func runTrackStart(errW io.Writer, logPath, kind, repo, est, from string) (string, error) {
	unlock, err := lockTrackLog(logPath)
	if err != nil {
		return "", err
	}
	defer releaseTrackLock(errW, logPath, unlock)
	if from != "" {
		if err := checkStartFrom(logPath, from); err != nil {
			return "", err
		}
	}
	id, err := unusedTrackID(logPath, kind, time.Now().UTC())
	if err != nil {
		return "", exitcode.New(exitcode.Fail, err)
	}
	fields := []string{id, kind, repo, est}
	if from != "" {
		fields = append(fields, from)
	}
	if err := appendTrackRow(logPath, "start", fields); err != nil {
		return "", err
	}
	return id, nil
}

// errLockHeld means another open file description holds the log lock.
var errLockHeld = errors.New("lock held")

// releaseTrackLock releases the log lock and warns on stderr when it cannot.
func releaseTrackLock(errW io.Writer, logPath string, unlock func() error) {
	if err := unlock(); err != nil {
		fmt.Fprintf(errW, "track: unlock %s: %v\n", filepath.Join(filepath.Dir(logPath), "log.lock"), err)
	}
}

// Package vars so tests can shrink them; production values are the defaults.
var (
	trackLockTimeout = 2 * time.Second
	trackLockPoll    = 50 * time.Millisecond
)

// lockTrackLog takes an OS advisory lock on <track dir>/log.lock, retrying every
// trackLockPoll for up to trackLockTimeout. The OS frees the lock when its holder
// dies, so there is no stale case. The returned func unlocks and closes the file;
// it keeps the file on disk.
func lockTrackLog(logPath string) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o750); err != nil {
		return nil, exitcode.New(exitcode.Fail, err)
	}
	lock := filepath.Join(filepath.Dir(logPath), "log.lock")
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G304 -- computed from the resolved workspace
	if err != nil {
		return nil, exitcode.New(exitcode.Fail, err)
	}
	deadline := time.Now().Add(trackLockTimeout)
	for {
		err := tryLockFile(f)
		if err == nil {
			return func() error {
				return errors.Join(unlockFile(f), f.Close())
			}, nil
		}
		if !errors.Is(err, errLockHeld) {
			return nil, exitcode.New(exitcode.Fail, errors.Join(err, f.Close()))
		}
		if time.Now().After(deadline) {
			return nil, exitcode.New(exitcode.Fail, errors.Join(errors.New("track: log is locked (another track command is running)"), f.Close()))
		}
		time.Sleep(trackLockPoll)
	}
}

func newTrackEstCmd(ws *string) *cobra.Command {
	return &cobra.Command{
		Use:   "est <id> S|M|L",
		Short: "Đặt size ước lượng cho lượt đã start (dòng est sau cùng thắng)", //znf:allow-lang
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTrackWrite(cmd.OutOrStdout(), *ws, 2, args, func(a []string) (string, []string, bool, error) {
				if err := validTrackID(a[0]); err != nil {
					return "", nil, false, err
				}
				if err := oneOf("size", a[1], "S", "M", "L"); err != nil {
					return "", nil, false, err
				}
				return "est", []string{a[0], a[1]}, true, nil
			})
		},
	}
}

func newTrackShipCmd(ws *string) *cobra.Command {
	var outcome, step, findings string
	var rounds int
	c := &cobra.Command{
		Use:   "ship <id> --outcome shipped|blocked [--blocked-step <step>] --findings C,H,M,L|- --rounds N",
		Short: "Ghi kết quả một lần chạy znf:ship", //znf:allow-lang
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTrackWrite(cmd.OutOrStdout(), *ws, 1, args, func(a []string) (string, []string, bool, error) {
				if err := validTrackID(a[0]); err != nil {
					return "", nil, false, err
				}
				if err := oneOf("outcome", outcome, "shipped", "blocked"); err != nil {
					return "", nil, false, err
				}
				switch {
				case outcome == "blocked":
					if step == "" {
						return "", nil, false, badTrack("--blocked-step is required when --outcome blocked")
					}
					if err := oneOf("blocked-step", step, trackSteps...); err != nil {
						return "", nil, false, err
					}
				case step != "":
					return "", nil, false, badTrack("--blocked-step is only valid with --outcome blocked")
				default:
					step = "-"
				}
				if findings != "-" && !trackFindings.MatchString(findings) {
					return "", nil, false, badTrack("--findings must be - or four non-negative integers C,H,M,L, got %q", findings)
				}
				if rounds < 0 {
					return "", nil, false, badTrack("--rounds must be >= 0")
				}
				return "ship", []string{a[0], outcome, step, findings, strconv.Itoa(rounds)}, true, nil
			})
		},
	}
	c.Flags().StringVar(&outcome, "outcome", "", "shipped|blocked")
	c.Flags().StringVar(&step, "blocked-step", "", "lint|build|contract|behaviour|review (required when blocked)")
	c.Flags().StringVar(&findings, "findings", "-", "C,H,M,L finding counts, or -")
	c.Flags().IntVar(&rounds, "rounds", 0, "fix rounds the review took")
	return c
}

func newTrackFixCmd(ws *string) *cobra.Command {
	var path, regression string
	var round int
	c := &cobra.Command{
		Use:   "fix <id> --round N --path narrow|wide --regression test|no-seam|-",
		Short: "Ghi một vòng fix của lượt fix/hotfix", //znf:allow-lang
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTrackWrite(cmd.OutOrStdout(), *ws, 1, args, func(a []string) (string, []string, bool, error) {
				if err := validTrackID(a[0]); err != nil {
					return "", nil, false, err
				}
				if round < 1 {
					return "", nil, false, badTrack("--round must be >= 1")
				}
				if err := oneOf("path", path, "narrow", "wide"); err != nil {
					return "", nil, false, err
				}
				if err := oneOf("regression", regression, "test", "no-seam", "-"); err != nil {
					return "", nil, false, err
				}
				return "fix", []string{a[0], strconv.Itoa(round), path, regression}, true, nil
			})
		},
	}
	c.Flags().IntVar(&round, "round", 0, "fix round number, from 1")
	c.Flags().StringVar(&path, "path", "", "narrow|wide")
	c.Flags().StringVar(&regression, "regression", "-", "test|no-seam|-")
	return c
}

func newTrackCICmd(ws *string) *cobra.Command {
	var result string
	c := &cobra.Command{
		Use:   "ci <id> --result green|red",
		Short: "Ghi kết quả CI của commit đang được watch", //znf:allow-lang
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTrackWrite(cmd.OutOrStdout(), *ws, 1, args, func(a []string) (string, []string, bool, error) {
				if err := validTrackID(a[0]); err != nil {
					return "", nil, false, err
				}
				if err := oneOf("result", result, "green", "red"); err != nil {
					return "", nil, false, err
				}
				return "ci", []string{a[0], result}, true, nil
			})
		},
	}
	c.Flags().StringVar(&result, "result", "", "green|red")
	return c
}

func newTrackEndCmd(ws *string) *cobra.Command {
	var prs []string
	var branch, ledger string
	var rollback, cancelled, done, noShip bool
	var rounds int
	c := &cobra.Command{
		Use:   "end <id> (--pr <url>... [--no-ship] | --branch <name> | --rollback | --cancelled | --done) [--ledger <path>] --rounds N",
		Short: "Đóng một lượt theo dõi", //znf:allow-lang
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			err := runTrackWrite(cmd.OutOrStdout(), *ws, 1, args, func(a []string) (string, []string, bool, error) {
				if err := validTrackID(a[0]); err != nil {
					return "", nil, false, err
				}
				chosen := 0
				for _, set := range []bool{len(prs) > 0, branch != "", rollback, cancelled, done} {
					if set {
						chosen++
					}
				}
				if chosen != 1 {
					return "", nil, false, badTrack("pass exactly one of --pr, --branch, --rollback, --cancelled, --done")
				}
				var outcome string
				switch {
				case len(prs) > 0:
					for _, p := range prs {
						if !strings.HasPrefix(p, "http") || strings.ContainsAny(p, ", \r\n") {
							return "", nil, false, badTrack("--pr must be a URL starting with http, got %q", p)
						}
					}
					outcome = strings.Join(prs, ",")
				case branch != "":
					if err := validTrackText("--branch", branch); err != nil {
						return "", nil, false, err
					}
					outcome = "branch:" + branch
				case rollback:
					outcome = "rollback"
				case done:
					outcome = "done"
				default:
					outcome = "cancelled"
				}
				if rounds < 0 {
					return "", nil, false, badTrack("--rounds must be >= 0")
				}
				if noShip && len(prs) == 0 {
					return "", nil, false, badTrack("--no-ship goes with --pr")
				}
				if len(prs) > 0 && !noShip {
					if err := refuseEndWithoutShip(*ws, a[0]); err != nil {
						return "", nil, false, err
					}
				}
				tasks, plan := 0, ""
				if ledger != "" {
					n, p, hasPlanPrefix, err := readLedger(ledger)
					tasks, plan = n, p
					switch {
					case err != nil:
						fmt.Fprintf(cmd.ErrOrStderr(), "track: read --ledger %s: %v; end row written without tasks or plan\n", ledger, err)
						tasks, plan = 0, ""
					case plan == "" && hasPlanPrefix:
						fmt.Fprintf(cmd.ErrOrStderr(), "track: ledger %s has an empty plan path; end row written without the plan\n", ledger)
					case plan == "":
						fmt.Fprintf(cmd.ErrOrStderr(), "track: ledger %s has no \"# SDD ledger — plan:\" first line; end row written without the plan\n", ledger)
					case strings.Contains(plan, trackSep) || strings.ContainsAny(plan, "\r\n"):
						fmt.Fprintf(cmd.ErrOrStderr(), "track: plan path %q holds the field separator; end row written without the plan\n", plan)
						plan = ""
					}
				}
				// "end" is the row kind; checkTrackID also rejects a second end.
				fields := []string{a[0], outcome, strconv.Itoa(tasks), strconv.Itoa(rounds)}
				if plan != "" {
					fields = append(fields, plan)
				}
				return "end", fields, true, nil
			})
			if err == nil && ledger != "" && len(args) == 1 {
				copyEndLedger(cmd.ErrOrStderr(), *ws, args[0], ledger)
			}
			return err
		},
	}
	c.Flags().StringArrayVar(&prs, "pr", nil, "pull request URL (repeatable)")
	c.Flags().BoolVar(&noShip, "no-ship", false, "with --pr: the PR deliberately skipped znf:ship")
	c.Flags().StringVar(&branch, "branch", "", "pushed branch name (hotfix; the human opens the PR)")
	c.Flags().BoolVar(&rollback, "rollback", false, "the run ended in a rollback")
	c.Flags().BoolVar(&cancelled, "cancelled", false, "the run was cancelled")
	c.Flags().BoolVar(&done, "done", false, "the work is finished with no PR (ops work)")
	c.Flags().StringVar(&ledger, "ledger", "", "SDD ledger file; its `Task <N>: complete` lines are counted and its first-line plan path is kept")
	c.Flags().IntVar(&rounds, "rounds", 0, "fix rounds of the review in znf:ship")
	return c
}

// copyEndLedger keeps a copy of the ledger at .zenify/track/ledgers/<id>.md.
// A failure goes to w and never fails the end: the end row is already written.
func copyEndLedger(w io.Writer, flag, id, ledger string) {
	wsDir, on, err := trackWorkspace(flag)
	if err != nil {
		fmt.Fprintf(w, "track: copy --ledger %s: %v\n", ledger, err)
		return
	}
	if !on {
		return
	}
	b, err := os.ReadFile(ledger) //nolint:gosec // G304 -- a CLI flag naming a local ledger
	if err == nil {
		dir := filepath.Join(wsDir, ".zenify", "track", "ledgers")
		if err = os.MkdirAll(dir, 0o750); err == nil {
			err = writeFileAtomic(filepath.Join(dir, id+".md"), b, 0o644)
		}
	}
	if err != nil {
		fmt.Fprintf(w, "track: copy --ledger %s: %v\n", ledger, err)
	}
}

// refuseEndWithoutShip is the error of ending id with a PR while log.md has no ship row for it.
// An id that never started is left to checkTrackID, whose error names that.
func refuseEndWithoutShip(flag, id string) error {
	wsDir, _, err := trackWorkspace(flag)
	if err != nil {
		return err
	}
	logPath := filepath.Join(wsDir, ".zenify", "track", "log.md")
	started, err := trackIDStarted(logPath, id)
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	if !started {
		return nil
	}
	shipped, err := trackIDShipped(logPath, id)
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	if !shipped {
		return badTrack("%s has no ship row: open the PR through znf:ship, or pass --no-ship when the PR deliberately skipped it", id)
	}
	return nil
}

const ledgerPlanPrefix = "# SDD ledger — plan: "

// readLedger counts the completed tasks and returns the plan path from the
// first line; plan is "" when that line does not have the SDD ledger shape.
// hasPlanPrefix tells a first line with the prefix and an empty path from no such line.
func readLedger(path string) (tasks int, plan string, hasPlanPrefix bool, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304 -- a CLI flag naming a local ledger
	if err != nil {
		return 0, "", false, err
	}
	for i, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		// The line is trimmed, so an empty path leaves the prefix without its trailing space.
		if i == 0 && (l == strings.TrimSpace(ledgerPlanPrefix) || strings.HasPrefix(l, ledgerPlanPrefix)) {
			hasPlanPrefix = true
			plan = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(l, strings.TrimSpace(ledgerPlanPrefix)), " "))
		}
		if trackTasksRe.MatchString(l) {
			tasks++
		}
	}
	return tasks, plan, hasPlanPrefix, nil
}

func newTrackStatsCmd(ws *string) *cobra.Command {
	var (
		dir    string
		asJSON bool
		brief  bool
		force  bool
		today  string
	)
	c := &cobra.Command{
		Use:   "stats",
		Short: "In số liệu track đọc từ log.md và các session log", //znf:allow-lang
		Long: "Đọc <dir>/log.md và <dir>/sessions/*.log (mặc định: <workspace>/.zenify/track) rồi in\n" + //znf:allow-lang
			"số liệu hôm nay, độ chính xác estimate và chất lượng. Feature tắt thì in enabled=false\n" + //znf:allow-lang
			"và không đọc gì.", //znf:allow-lang
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			now := time.Now()
			if today == "" {
				today = now.Format("2006-01-02")
			} else if _, err := time.Parse("2006-01-02", today); err != nil {
				return badTrack("--today must be YYYY-MM-DD: %v", err)
			}
			wsDir, on, err := trackWorkspace(*ws)
			if err != nil {
				return err
			}
			var res trackstats.Result
			if on {
				if dir == "" {
					dir = filepath.Join(wsDir, ".zenify", "track")
				}
				res, err = computeTrackStats(cmd.ErrOrStderr(), dir, wsDir, today, now, force)
				if err != nil {
					return exitcode.New(exitcode.Fail, err)
				}
			}
			res.Enabled = on
			feats, err := manifest.ReadFeatures(filepath.Join(wsDir, ".zenify-overlay.yaml"))
			if err != nil {
				return exitcode.New(exitcode.Fail, err)
			}
			res.Feedback = feats["track.feedback"]
			res.Infra = infraStats(cmd.ErrOrStderr(), feats["infra"])
			if brief {
				out, err := json.Marshal(trackstats.Brief(res, os.Getenv("CLAUDE_CODE_SESSION_ID")))
				if err != nil {
					return exitcode.New(exitcode.Fail, err)
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", out)
				return err
			}
			if asJSON {
				out, err := json.MarshalIndent(res, "", "  ")
				if err != nil {
					return exitcode.New(exitcode.Fail, err)
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", out)
				return err
			}
			renderTrackStats(cmd.OutOrStdout(), res)
			return nil
		},
	}
	c.Flags().StringVar(&dir, "dir", "", "directory holding log.md (default: <workspace>/.zenify/track)")
	c.Flags().BoolVar(&asJSON, "json", false, "output JSON instead of a short summary")
	c.Flags().BoolVar(&brief, "brief", false, "output compact JSON for agents: carried, daily plan, open PRs, backlog (no timing, tokens or quality)")
	c.MarkFlagsMutuallyExclusive("json", "brief")
	c.Flags().BoolVar(&force, "force", false, "ignore the 5-minute backlog cache (gh issues and SDD scan)")
	c.Flags().StringVar(&today, "today", "", "the day to report, YYYY-MM-DD (default: local today)")
	return c
}

// infraStats reports whether a devbox state file exists. A corrupt or unreadable
// file still counts as present, and the error goes to errW so it is not swallowed.
func infraStats(errW io.Writer, on bool) *trackstats.InfraStats {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(errW, "track stats: infra state: home dir: %v\n", err)
		return &trackstats.InfraStats{On: on}
	}
	st, err := infra.LoadState(home)
	if err != nil {
		fmt.Fprintf(errW, "track stats: infra state: %v\n", err)
		return &trackstats.InfraStats{State: true, On: on}
	}
	return &trackstats.InfraStats{State: st != nil, On: on}
}

func computeTrackStats(errW io.Writer, dir, wsDir, today string, now time.Time, force bool) (trackstats.Result, error) {
	res, _, err := computeTrackStatsInput(errW, dir, wsDir, today, now, force)
	return res, err
}

// computeTrackStatsInput is computeTrackStats that also returns the Input it ran, its Cache
// replaced by the merged cache the run wrote, so a caller can rerun Compute without a file or gh pass.
func computeTrackStatsInput(errW io.Writer, dir, wsDir, today string, now time.Time, force bool) (trackstats.Result, trackstats.Input, error) {
	var err error
	in := trackstats.Input{
		PlansRoot: filepath.Join(wsDir, "docs", "plans"),
		Today:     today,
		Now:       now,
		Merged:    trackMerged,
		Sessions:  map[string]string{},
		Workspace: wsDir,
		PlanTitle: func(p string) (string, error) { return readPlanTitle(wsDir, p) },
		TabTitle:  readTabTitle,
	}
	in.Live, err = readLiveFiles(dir, now)
	if err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	}
	in.Beats, err = readBeats(dir)
	if err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	}
	in.GitHub, in.Plane, in.SDD = backlogSources(dir, wsDir, force, now)
	b, err := os.ReadFile(filepath.Join(dir, "log.md")) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return trackstats.Result{}, trackstats.Input{}, err
	}
	in.Log = string(b)
	files, err := filepath.Glob(filepath.Join(dir, "sessions", "*.log"))
	if err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	}
	for _, f := range files {
		sb, err := os.ReadFile(f) //nolint:gosec // G304 -- listed from the track dir
		if err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		}
		in.Sessions[strings.TrimSuffix(filepath.Base(f), ".log")] = string(sb)
	}
	cachePath := filepath.Join(dir, "merged.json")
	cache := map[string]string{}
	cb, err := os.ReadFile(cachePath) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	switch {
	case err == nil:
		if err := json.Unmarshal(cb, &cache); err != nil {
			return trackstats.Result{}, trackstats.Input{}, fmt.Errorf("parse %s: %w", cachePath, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return trackstats.Result{}, trackstats.Input{}, err
	}
	in.Cache = cache
	titlesPath := filepath.Join(dir, "pr-titles.json")
	titles := map[string]string{}
	tb, err := os.ReadFile(titlesPath) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	switch {
	case err == nil:
		if err := json.Unmarshal(tb, &titles); err != nil {
			return trackstats.Result{}, trackstats.Input{}, fmt.Errorf("parse %s: %w", titlesPath, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return trackstats.Result{}, trackstats.Input{}, err
	}
	in.PRTitles = maps.Clone(titles)
	statusPath := filepath.Join(dir, "pr-status.json")
	statusCache := map[string]trackstats.PRStatus{}
	sb, err := os.ReadFile(statusPath) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	switch {
	case err == nil:
		if err := json.Unmarshal(sb, &statusCache); err != nil {
			return trackstats.Result{}, trackstats.Input{}, fmt.Errorf("parse %s: %w", statusPath, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return trackstats.Result{}, trackstats.Input{}, err
	}
	in.PRStatusCache = statusCache
	// gh is asked about unmerged PRs at most once per mergedRecheck: the pane runs stats on
	// almost every turn, and every unmerged PR costs one sequential gh call. The stamp holds
	// the last check's error, which stays reported until the next check.
	checkedPath := filepath.Join(dir, "merged.checked")
	lastErr, err := os.ReadFile(checkedPath) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	switch {
	case err == nil:
		if fi, err := os.Stat(checkedPath); err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		} else if now.Sub(fi.ModTime()) < mergedRecheck {
			in.Merged = nil
		}
	case !errors.Is(err, os.ErrNotExist):
		return trackstats.Result{}, trackstats.Input{}, err
	}
	// A PR title costs a gh call too: ask only in the same window the merged check is allowed.
	if in.Merged != nil {
		in.PRTitle = trackPRTitle
		in.PRStatus = trackPRStatus
	}
	statusChecked := filepath.Join(dir, "pr-status.checked")
	lastStatusErr, err := os.ReadFile(statusChecked) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return trackstats.Result{}, trackstats.Input{}, err
	}
	res, newCache := trackstats.Compute(in)
	if latest, newer, ok := update.Cached(zenifyHome(os.Getenv, os.UserHomeDir), version.Current()); ok {
		res.KitUpdate = &trackstats.KitUpdate{Current: version.Current(), Latest: latest, Newer: newer}
	}
	if in.Merged != nil {
		merged := cache
		if newCache != nil {
			merged = newCache
		}
		snapshotReviews(errW, dir, in.Log, merged, now)
	}
	if in.Merged == nil {
		res.Today.MergedError = string(lastErr)
		res.Today.PRStatusError = string(lastStatusErr)
	} else if err := os.MkdirAll(dir, 0o750); err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	} else if err := writeFileAtomic(checkedPath, []byte(res.Today.MergedError), 0o644); err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	} else if err := writeFileAtomic(statusChecked, []byte(res.Today.PRStatusError), 0o644); err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	} else if err := writeStatusCache(statusPath, statusCache, res.Today.PROpen); err != nil {
		return trackstats.Result{}, trackstats.Input{}, err
	}
	if len(newCache) > 0 && !reflect.DeepEqual(newCache, cache) {
		out, err := json.Marshal(newCache)
		if err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		}
		if err := writeFileAtomic(cachePath, out, 0o644); err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		}
	}
	if !reflect.DeepEqual(in.PRTitles, titles) {
		out, err := json.Marshal(in.PRTitles)
		if err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		}
		if err := writeFileAtomic(titlesPath, out, 0o644); err != nil {
			return trackstats.Result{}, trackstats.Input{}, err
		}
	}
	if newCache != nil {
		in.Cache = newCache
	}
	return res, in, nil
}

// reviewGiveUp is how many failed cycles a PR's review snapshot gets before it stops taking a slot.
const reviewGiveUp = 3

// snapshotReviews writes .zenify/track/reviews/<file> for up to reviewsPerCycle PRs merged within
// closeDayKeepDays that have no snapshot of their own yet, newest merge first. A failed fetch or
// write is retried next cycle; reviews.failed (url -> attempts) counts it unless it is a transport
// error (gh down, auth, network, rate limit), and a url at reviewGiveUp stops taking a slot. A
// success clears the count. Snapshots are best effort: every problem, its own bookkeeping
// included, is reported on errW (the first fetch failure of a cycle only) and never fails the run.
func snapshotReviews(errW io.Writer, dir, log string, merged map[string]string, now time.Time) {
	warn := func(format string, a ...any) {
		_, _ = fmt.Fprintf(errW, format, a...) // a failed stderr write has nowhere else to go
	}
	reviewsDir := filepath.Join(dir, "reviews")
	failedPath := filepath.Join(dir, "reviews.failed")
	failed := map[string]int{}
	fb, err := os.ReadFile(failedPath) //nolint:gosec // G304 -- dir is a CLI flag of a local helper
	switch {
	case err == nil:
		if err := json.Unmarshal(fb, &failed); err != nil {
			warn("track: reviews.failed: %v; starting over\n", err)
			failed = map[string]int{}
		}
	case !errors.Is(err, os.ErrNotExist):
		warn("track: reviews.failed: %v; starting over\n", err)
	}
	cut := now.Add(-closeDayKeepDays * 24 * time.Hour)
	// Newest merge first, so a new PR gets a slot ahead of old PRs whose snapshot keeps failing.
	var urls []string
	for url, v := range merged {
		if t, err := time.Parse(time.RFC3339, v); err == nil && !t.Before(cut) {
			urls = append(urls, url)
		}
	}
	slices.SortFunc(urls, func(a, b string) int {
		if c := strings.Compare(merged[b], merged[a]); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	// Counts of PRs that left the window are dropped, so the file stays small.
	nextFailed := map[string]int{}
	for _, u := range urls {
		if n, ok := failed[u]; ok {
			nextFailed[u] = n
		}
	}
	var (
		events     []trackstats.Event
		parsed     bool
		cycleFails []string
	)
	taken := 0
	for _, url := range urls {
		if taken == reviewsPerCycle {
			break
		}
		if nextFailed[url] >= reviewGiveUp {
			continue
		}
		name, ok := trackstats.ReviewFileName(url)
		if !ok {
			continue
		}
		path := filepath.Join(reviewsDir, name)
		if have, err := snapshotOf(path, url); err != nil {
			warn("track: review snapshot %s: %v\n", url, err)
			continue
		} else if have {
			delete(nextFailed, url)
			continue
		}
		if !parsed {
			events, _ = trackstats.ParseLog(log)
			parsed = true
		}
		taken++
		snap, err := trackReview(url)
		if err == nil {
			snap.URL = url
			snap.TrackID = trackstats.OwnerRun(events, url)
			snap.FetchedAt = now.UTC().Format(time.RFC3339)
			var out []byte
			if out, err = json.Marshal(snap); err == nil {
				if err = os.MkdirAll(reviewsDir, 0o750); err == nil {
					err = writeFileAtomic(path, out, 0o644)
				}
			}
		}
		if err != nil {
			if len(cycleFails) == 0 {
				warn("track: review snapshot %s: %v\n", url, err)
			}
			cycleFails = append(cycleFails, url)
			if !transportErr(err) {
				nextFailed[url]++
			}
			continue
		}
		delete(nextFailed, url)
	}
	if reflect.DeepEqual(nextFailed, failed) {
		return
	}
	if len(nextFailed) == 0 {
		if err := os.Remove(failedPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			warn("track: reviews.failed: %v\n", err)
		}
		return
	}
	out, err := json.Marshal(nextFailed)
	if err == nil {
		if err = os.MkdirAll(dir, 0o750); err == nil {
			err = writeFileAtomic(failedPath, out, 0o644)
		}
	}
	if err != nil {
		warn("track: reviews.failed: %v\n", err)
	}
}

// snapshotOf reports whether path holds the snapshot of url. A missing file, one that does not
// parse or one naming another url is no snapshot, so the PR is fetched again; only a failed read
// of an existing file is an error.
func snapshotOf(path, url string) (bool, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304 -- a name built from a PR url under the track dir
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var s struct {
		URL string `json:"url"`
	}
	return json.Unmarshal(b, &s) == nil && s.URL == url, nil
}

// transportErr reports whether a review fetch failed because gh could not answer at all, as
// classified by trackstats from gh's stderr: such a failure is not counted against the PR.
func transportErr(err error) bool {
	var te *trackstats.GhTransportError
	return errors.As(err, &te)
}

// writeStatusCache stores the open PR statuses by url, so a run outside the recheck window can show them.
func writeStatusCache(path string, old map[string]trackstats.PRStatus, open []trackstats.PRStatus) error {
	cur := make(map[string]trackstats.PRStatus, len(open))
	for _, p := range open {
		cur[p.URL] = p
	}
	if reflect.DeepEqual(cur, old) {
		return nil
	}
	out, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, out, 0o644)
}

// readBeats maps every live/<session>.beat to its mtime; a live session may never have written a .json.
func readBeats(dir string) (map[string]time.Time, error) {
	files, err := filepath.Glob(filepath.Join(dir, "live", "*.beat"))
	if err != nil {
		return nil, err
	}
	beats := map[string]time.Time{}
	for _, f := range files {
		fi, err := os.Stat(f)
		if errors.Is(err, os.ErrNotExist) {
			continue // removed between the glob and the stat
		}
		if err != nil {
			return nil, err
		}
		beats[strings.TrimSuffix(filepath.Base(f), ".beat")] = fi.ModTime()
	}
	return beats, nil
}

// readLiveFiles lists live/*.json with the mtime of each .beat (zero when it is absent).
// A file whose beat is missing or older than LiveTTL is listed without its JSON: stats ignore it.
func readLiveFiles(dir string, now time.Time) ([]trackstats.LiveFile, error) {
	files, err := filepath.Glob(filepath.Join(dir, "live", "*.json"))
	if err != nil {
		return nil, err
	}
	var live []trackstats.LiveFile
	for _, f := range files {
		lf := trackstats.LiveFile{Session: strings.TrimSuffix(filepath.Base(f), ".json")}
		switch fi, err := os.Stat(strings.TrimSuffix(f, ".json") + ".beat"); {
		case err == nil:
			lf.BeatAt = fi.ModTime()
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
		if lf.BeatAt.IsZero() || now.Sub(lf.BeatAt) > trackstats.LiveTTL {
			continue
		}
		b, err := os.ReadFile(f) //nolint:gosec // G304 -- listed from the track dir
		if errors.Is(err, os.ErrNotExist) {
			// The file vanished between the glob and the read.
			continue
		}
		if err != nil {
			return nil, err
		}
		lf.JSON = string(b)
		live = append(live, lf)
	}
	return live, nil
}

// readPlanTitle returns the "# " heading on the first line of a plan, resolving a relative
// path against the workspace; a missing file gives "" and no error.
func readPlanTitle(wsDir, p string) (string, error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(wsDir, p)
	}
	// Stat before Open: opening a FIFO blocks. Only a regular file is read.
	fi, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", nil
	}
	f, err := os.Open(p) //nolint:gosec // G304 -- path comes from this workspace's own track log
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	first, err := bufio.NewReader(io.LimitReader(f, 4096)).ReadString('\n')
	if errors.Is(err, io.EOF) && len(first) >= 4096 {
		// The line is cut by the read limit: no title rather than a truncated prefix.
		return "", nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	first = strings.TrimSuffix(first, "\n")
	if t, ok := strings.CutPrefix(first, "# "); ok {
		return strings.TrimSpace(t), nil
	}
	return "", nil
}

func renderTrackStats(w io.Writer, r trackstats.Result) {
	if !r.Enabled {
		_, _ = fmt.Fprintln(w, "track: off")
		return
	}
	t := r.Today
	started, done := 0, 0
	for _, n := range t.Started {
		started += n
	}
	for _, n := range t.Done {
		done += n
	}
	_, _ = fmt.Fprintf(w, "scale (%s, %d items): S<%dm M<%dm L<%dm\n", r.Scale.Source, r.Scale.N, r.Scale.S, r.Scale.M, r.Scale.L)
	_, _ = fmt.Fprintf(w, "today %s: %d started, %d done, %d tasks, %d PRs opened, %d merged\n", t.Date, started, done, t.Tasks, t.PRsOpened, t.Merged)
	_, _ = fmt.Fprintf(w, "running: %d\n", len(r.Running))
	if t.MergedError != "" {
		_, _ = fmt.Fprintf(w, "merged check failed: %s\n", t.MergedError)
	}
	for _, rule := range r.Rules {
		_, _ = fmt.Fprintf(w, "rule: %s\n", rule)
	}
	if r.Malformed > 0 {
		_, _ = fmt.Fprintf(w, "malformed lines: %d\n", r.Malformed)
	}
}
