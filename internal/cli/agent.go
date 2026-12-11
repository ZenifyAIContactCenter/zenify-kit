package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/agentseat"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/version"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/zenieclient"
	"github.com/spf13/cobra"
)

// userHomeDir is the home the agent's files live under; a test swaps it.
var userHomeDir = os.UserHomeDir

// The side effects `agent report` runs; a test swaps them.
var (
	reportPR   = agentseat.ExecPR
	reportHead = agentseat.ExecHead
)

// The side effects `agent serve|install|stop` run; a test swaps them.
var (
	runServe  = func(ctx context.Context, cfg agentseat.Config) error { return agentseat.NewDaemon(cfg).Serve(ctx) }
	agentExe  = os.Executable
	agentGOOS = runtime.GOOS
	agentUID  = os.Getuid
	// agentExec runs one service-manager command line, writing its output to w.
	agentExec = func(argv []string, w io.Writer) error {
		c := exec.Command(argv[0], argv[1:]...) //nolint:gosec // G204 -- argv comes from agentseat.InstallCmds/StopCmds
		c.Stdout, c.Stderr = w, w
		return c.Run()
	}
)

// agentCallTimeout bounds the short seat_* calls (job_wait uses its own).
const agentCallTimeout = 30 * time.Second

// newAgentCmd builds `zenify agent`: the personal seat of a developer machine.
func newAgentCmd() *cobra.Command {
	var manifestPath, overlayPath string
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Seat cá nhân: để zenie giao job bug của bạn về máy này", //znf:allow-lang
	}
	// seatCall runs one machine-authenticated seat tool against zenie.
	seatCall := func(cmd *cobra.Command, tool string, m agentseat.Machine, extra map[string]any) error {
		c, ok, err := brokerFromFlags(manifestPath, overlayPath)
		if err != nil {
			return err
		}
		if !ok {
			return exitcode.New(exitcode.BadArgs, errors.New("the manifest declares no broker"))
		}
		args := map[string]any{"machine_id": m.ID, "machine_secret": m.Secret}
		for k, v := range extra {
			args[k] = v
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), agentCallTimeout)
		defer cancel()
		return zenieclient.New(c).Call(ctx, tool, args, nil)
	}
	needMachine := func(home string) (agentseat.Machine, error) {
		m, ok, err := agentseat.Load(home)
		if err != nil {
			return m, err
		}
		if !ok {
			return m, exitcode.New(exitcode.BadArgs, errors.New("this machine is not registered; run `zenify agent register`"))
		}
		return m, nil
	}
	homeOf := func() (string, error) {
		h, err := userHomeDir()
		if err != nil {
			return "", fmt.Errorf("home directory: %w", err)
		}
		return h, nil
	}

	var name string
	register := &cobra.Command{
		Use:           "register",
		Short:         "Đăng ký máy này làm seat cá nhân", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := homeOf()
			if err != nil {
				return err
			}
			if _, ok, err := agentseat.Load(home); err != nil {
				return err
			} else if ok {
				return exitcode.New(exitcode.BadArgs, errors.New("this machine is already registered; run `zenify agent unregister` first"))
			}
			if name == "" {
				if name, err = os.Hostname(); err != nil {
					return fmt.Errorf("hostname: %w (pass --name)", err)
				}
			}
			c, ok, err := brokerFromFlags(manifestPath, overlayPath)
			if err != nil {
				return err
			}
			if !ok {
				return exitcode.New(exitcode.BadArgs, errors.New("the manifest declares no broker"))
			}
			var out struct {
				MachineID     string `json:"machine_id"`
				MachineSecret string `json:"machine_secret"`
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), agentCallTimeout)
			defer cancel()
			if err := zenieclient.New(c).Call(ctx, "seat_register", map[string]any{"name": name}, &out); err != nil {
				return err
			}
			if out.MachineID == "" || out.MachineSecret == "" {
				return errors.New("zenie returned no machine credential")
			}
			fresh := agentseat.Machine{ID: out.MachineID, Secret: out.MachineSecret, Name: name}
			if err := agentseat.Save(home, fresh); err != nil {
				// The credential exists only in this process: zenie would keep a seat nobody can use. Undo it.
				if uerr := seatCall(cmd, "seat_unregister", fresh, nil); uerr != nil {
					return fmt.Errorf("saving the machine credential failed (%w) and so did removing the new seat %s from zenie (%v): remove it by hand", err, fresh.ID, uerr)
				}
				return fmt.Errorf("saving the machine credential failed (%w); the new seat %s was removed from zenie again", err, fresh.ID)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "registered %q as %s\n", name, out.MachineID)
			return nil
		},
	}
	register.Flags().StringVar(&name, "name", "", "name of this machine (default: the hostname)")

	unregister := &cobra.Command{
		Use:           "unregister",
		Short:         "Gỡ seat của máy này; job đang chờ quay về đường thường", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := homeOf()
			if err != nil {
				return err
			}
			m, err := needMachine(home)
			if err != nil {
				return err
			}
			if err := seatCall(cmd, "seat_unregister", m, nil); err != nil {
				// zenie no longer knows this seat: the local credential is dead weight.
				var te *zenieclient.ToolError
				if !errors.As(err, &te) || te.Code != "machine_auth" {
					return err
				}
			}
			if err := agentseat.Remove(home); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "unregistered %s\n", m.ID)
			return nil
		},
	}

	pauseResume := func(use, short string, paused bool, done string) *cobra.Command {
		return &cobra.Command{
			Use:           use,
			Short:         short,
			Args:          cobra.NoArgs,
			SilenceUsage:  true,
			SilenceErrors: true,
			RunE: func(cmd *cobra.Command, _ []string) error {
				home, err := homeOf()
				if err != nil {
					return err
				}
				m, err := needMachine(home)
				if err != nil {
					return err
				}
				if err := seatCall(cmd, "seat_pause", m, map[string]any{"paused": paused}); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), done)
				return nil
			},
		}
	}

	status := &cobra.Command{
		Use:           "status",
		Short:         "Xem seat, trạng thái poll và job đang chạy của máy này", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := homeOf()
			if err != nil {
				return err
			}
			m, ok, err := agentseat.Load(home)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if !ok {
				_, _ = fmt.Fprintln(w, "not registered; run `zenify agent register`")
				return nil
			}
			_, _ = fmt.Fprintf(w, "seat:     %s (%s)\n", m.Name, m.ID)
			s, has, err := agentseat.LoadState(home)
			if err != nil {
				return err
			}
			if !has {
				_, _ = fmt.Fprintln(w, "daemon:   no state yet (`zenify agent serve` has not run)")
				return nil
			}
			printAgentState(w, s, time.Now())
			return nil
		},
	}

	var runID string
	report := &cobra.Command{
		Use:           "report",
		Short:         "Hook Stop của phiên: ghi $ZNF_OUT/report.json theo hợp đồng result.json của zenie", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		// Never exit 2: from a Stop hook that would keep the session from stopping.
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := os.Getenv("ZNF_OUT")
			if out == "" {
				return errors.New("ZNF_OUT is not set: this runs as the Stop hook of a personal-seat session")
			}
			var hook struct {
				SessionID      string `json:"session_id"`
				TranscriptPath string `json:"transcript_path"`
				Cwd            string `json:"cwd"`
			}
			// An unreadable payload is not fatal: the turn then reports from the env alone.
			_ = json.NewDecoder(io.LimitReader(cmd.InOrStdin(), 1<<20)).Decode(&hook)
			if hook.Cwd == "" {
				hook.Cwd, _ = os.Getwd()
			}
			// The session runs at the workspace root; the job's repo state is the run's worktree.
			if home, err := userHomeDir(); err == nil {
				if ri, ok, _ := agentseat.LoadRun(home, runID); ok && ri.Worktree != "" {
					hook.Cwd = ri.Worktree
				}
			}
			var headBefore string
			if b, err := os.ReadFile(filepath.Join(out, "head-before.txt")); err == nil { //nolint:gosec // G304 -- the run's own out dir
				headBefore = strings.TrimSpace(string(b))
			}
			var from int64
			if b, err := os.ReadFile(filepath.Join(out, "transcript-from")); err == nil { //nolint:gosec // G304 -- the run's own out dir
				from, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
			}
			var secrets []string
			for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_SESSION_ACCESS_TOKEN"} {
				secrets = append(secrets, os.Getenv(k))
			}
			rep, err := agentseat.BuildReport(agentseat.ReportInput{
				RunID: runID, SessionID: hook.SessionID, TranscriptPath: hook.TranscriptPath, TranscriptFrom: from,
				Cwd: hook.Cwd, HeadBefore: headBefore, OutDir: out, AwaitDir: awaitDir(), KitVersion: version.Current(), Secrets: secrets,
				PR: reportPR, Head: reportHead, Ahead: agentseat.ExecAhead,
			})
			if err != nil {
				return err
			}
			if err := agentseat.WriteReport(out, rep); err != nil {
				return err
			}
			if h, err := reportHead(hook.Cwd); err == nil && strings.TrimSpace(h) != "" {
				_ = os.WriteFile(filepath.Join(out, "head-before.txt"), []byte(strings.TrimSpace(h)+"\n"), 0o600) //nolint:gosec // G703 -- the run's own out dir
			}
			// The next turn's report counts tokens and the seat limit from here on.
			if fi, err := os.Stat(hook.TranscriptPath); err == nil && hook.TranscriptPath != "" {
				_ = os.WriteFile(filepath.Join(out, "transcript-from"), []byte(strconv.FormatInt(fi.Size(), 10)+"\n"), 0o600) //nolint:gosec // G703 -- the run's own out dir
			}
			return nil
		},
	}
	report.Flags().StringVar(&runID, "run", "", "run_id of the job this session works on")
	_ = report.MarkFlagRequired("run")

	var workspaceFlag string
	serve := &cobra.Command{
		Use:           "serve",
		Short:         "Chạy daemon: nhận job từ zenie, mở phiên Claude Code trong worktree riêng", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := homeOf()
			if err != nil {
				return err
			}
			cwd, _ := os.Getwd()
			ws, _, ok := resolveWorkspace(cwd, workspaceFlag, os.Getenv, userHomeDir)
			if !ok {
				return exitcode.New(exitcode.BadArgs, errors.New("no workspace: run `zenify up` or pass --workspace"))
			}
			overlay := overlayPath
			if overlay == "" {
				overlay = filepath.Join(ws, ".zenify-overlay.yaml")
			}
			m, err := brokerManifest(manifestPath, overlay)
			if err != nil {
				return err
			}
			c, ok := newBrokerClient(m)
			if !ok {
				return exitcode.New(exitcode.BadArgs, errors.New("the manifest declares no broker"))
			}
			exe, err := agentExe()
			if err != nil {
				return fmt.Errorf("own path: %w", err)
			}
			addServicePath(home)
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runServe(ctx, agentseat.Config{
				Home: home, Workspace: ws, AwaitDir: awaitDir(), Exe: exe, GOOS: agentGOOS,
				// The manifest + overlay own the name -> path mapping: a repo need not live at <workspace>/repos/<name>.
				RepoPath: func(name string) (string, error) {
					r, ok := m.ByName(name)
					if !ok {
						return "", fmt.Errorf("repo %q is not in the manifest", name)
					}
					if filepath.IsAbs(r.Path) {
						return r.Path, nil
					}
					return filepath.Join(ws, r.Path), nil
				},
				Caller: zenieclient.New(c), Runner: agentseat.TmuxRunner{}, AuthOK: claudeLoggedIn, Log: cmd.ErrOrStderr(),
			})
		},
	}
	serve.Flags().StringVar(&workspaceFlag, "workspace", "", "workspace root (default: the one `zenify up` last applied)")

	var guardRun string
	guard := &cobra.Command{
		Use:           "guard",
		Short:         "Hook PreToolUse của phiên: chặn ghi file ngoài worktree của job", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := homeOf()
			if err != nil {
				return err
			}
			ri, ok, err := agentseat.LoadRun(home, guardRun)
			switch {
			case err != nil:
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("zenify guard: %v; write is blocked", err))
			case !ok:
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("zenify guard: no record of run %s; write is blocked", guardRun))
			}
			if msg, block := agentseat.GuardRun(cmd.InOrStdin(), ri); block {
				// Exit 2 is what makes Claude Code refuse the tool call and show this message to the model.
				return exitcode.New(exitcode.BadArgs, errors.New(msg))
			}
			return nil
		},
	}
	guard.Flags().StringVar(&guardRun, "run", "", "run_id of the job this session works on")
	_ = guard.MarkFlagRequired("run")

	service := func(use, short string, install bool) *cobra.Command {
		return &cobra.Command{
			Use:           use,
			Short:         short,
			Args:          cobra.NoArgs,
			SilenceUsage:  true,
			SilenceErrors: true,
			RunE: func(cmd *cobra.Command, _ []string) error {
				home, err := homeOf()
				if err != nil {
					return err
				}
				exe, err := agentExe()
				if err != nil {
					return fmt.Errorf("own path: %w", err)
				}
				opt := agentseat.UnitOptions{Path: os.Getenv("PATH")}
				for _, f := range []struct{ flag, val string }{{"--manifest", manifestPath}, {"--overlay", overlayPath}} {
					if f.val == "" {
						continue
					}
					abs, err := filepath.Abs(f.val)
					if err != nil {
						return fmt.Errorf("%s: %w", f.flag, err)
					}
					opt.Args = append(opt.Args, f.flag, abs)
				}
				path, body := agentseat.UnitFileWith(agentGOOS, exe, home, opt)
				if path == "" {
					return exitcode.New(exitcode.BadArgs, fmt.Errorf("no user service for %s", agentGOOS))
				}
				w := cmd.OutOrStdout()
				if install {
					if _, ok, err := agentseat.Load(home); err == nil && !ok {
						_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "note: this machine is not registered yet; the service will wait until you run `zenify agent register`")
					}
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // G301 -- the user's own service directory
						return err
					}
					if err := os.WriteFile(path, body, 0o644); err != nil { //nolint:gosec // G306 -- a unit file holds no secret
						return err
					}
					for _, argv := range agentseat.PreInstallCmds(agentGOOS, path, agentUID()) {
						_ = agentExec(argv, io.Discard) // "not loaded" is the normal answer
					}
					for _, argv := range agentseat.InstallCmds(agentGOOS, path, agentUID()) {
						if err := agentExec(argv, w); err != nil {
							return fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
						}
					}
					_, _ = fmt.Fprintf(w, "installed %s; `zenify agent status` shows the daemon\n", path)
					return nil
				}
				// The unit file goes even when the manager refuses to stop it (launchd: "not loaded"), so a stopped seat never comes back at login.
				var stopErr error
				for _, argv := range agentseat.StopCmds(agentGOOS, path, agentUID()) {
					var buf bytes.Buffer
					err := agentExec(argv, &buf)
					_, _ = w.Write(buf.Bytes())
					if err != nil && !serviceNotLoaded(buf.String()+" "+err.Error()) && stopErr == nil {
						stopErr = fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
					}
				}
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				if stopErr != nil {
					// Only "not loaded" counts as stopped; the unit file is gone either way, so it does not come back at login.
					return fmt.Errorf("%w (the service file is removed, but the daemon may still be running)", stopErr)
				}
				_, _ = fmt.Fprintln(w, "stopped and removed the service")
				return nil
			},
		}
	}

	cmd.AddCommand(register, unregister, report, serve, guard,
		service("install", "Cài daemon thành service của user và chạy ngay", true),                                             //znf:allow-lang
		service("stop", "Dừng và gỡ service của daemon", false),                                                                //znf:allow-lang
		pauseResume("pause", "Tạm dừng nhận job, không gỡ đăng ký", true, "paused: zenie will not hand this machine new jobs"), //znf:allow-lang
		pauseResume("resume", "Nhận job trở lại sau khi pause", false, "resumed"),                                              //znf:allow-lang
		status)
	cmd.PersistentFlags().StringVar(&manifestPath, "manifest", "", brokerManifestUsage)
	cmd.PersistentFlags().StringVar(&overlayPath, "overlay", "", brokerOverlayUsage)
	return cmd
}

// serviceNotLoaded: the service manager says there was nothing to stop.
func serviceNotLoaded(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "not loaded") || strings.Contains(msg, "no such process") || strings.Contains(msg, "could not find service")
}

// staleAfter: an idle job_wait holds 840 s, so the state file is rewritten at least every 14 minutes.
const staleAfter = 16 * time.Minute

func printAgentState(w io.Writer, s agentseat.State, now time.Time) {
	if s.Polling {
		_, _ = fmt.Fprintln(w, "polling:  yes")
	} else if s.Reason != "" {
		_, _ = fmt.Fprintf(w, "polling:  no (%s)\n", s.Reason)
	} else {
		_, _ = fmt.Fprintln(w, "polling:  no")
	}
	if s.Sandbox != "" {
		_, _ = fmt.Fprintf(w, "sandbox:  %s\n", s.Sandbox)
	}
	if s.RunID != "" {
		_, _ = fmt.Fprintf(w, "job:      %s\n", s.RunID)
		if s.Worktree != "" {
			_, _ = fmt.Fprintf(w, "worktree: %s\n", s.Worktree)
		}
		tmux := s.Tmux
		if tmux == "" {
			tmux = "zenie-" + s.RunID
		}
		_, _ = fmt.Fprintf(w, "attach:   tmux attach -t %s\n", tmux)
	} else {
		_, _ = fmt.Fprintln(w, "job:      none")
	}
	if age := now.Sub(s.UpdatedAt); !s.UpdatedAt.IsZero() {
		_, _ = fmt.Fprintf(w, "updated:  %s ago", age.Round(time.Second))
		if age > staleAfter {
			_, _ = fmt.Fprint(w, " (stale: the daemon may be stopped)")
		}
		_, _ = fmt.Fprintln(w)
	}
}

// claudeLoggedIn asks `claude auth status`; an answer it cannot read (an older CLI) counts as logged in,
// since blocking the daemon on a guess is worse than letting the session itself fail loudly.
func claudeLoggedIn() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "claude", "auth", "status").Output()
	var st struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(out, &st) == nil && st.LoggedIn != nil && !*st.LoggedIn {
		return errors.New("run `claude auth login`")
	}
	return nil
}

// addServicePath puts the places claude, tmux and gh usually live on PATH: a systemd or launchd user service
// starts with a short one that lacks ~/.local/bin and /opt/homebrew/bin.
func addServicePath(home string) {
	have := filepath.SplitList(os.Getenv("PATH"))
	seen := map[string]bool{}
	for _, p := range have {
		seen[p] = true
	}
	for _, p := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"), "/opt/homebrew/bin", "/usr/local/bin"} {
		if !seen[p] {
			have = append(have, p)
		}
	}
	_ = os.Setenv("PATH", strings.Join(have, string(os.PathListSeparator)))
}
