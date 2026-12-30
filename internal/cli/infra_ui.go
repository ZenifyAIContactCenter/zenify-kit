package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// interruptGrace is how long an exit of kubectl waits for the cancel of the
// same Ctrl-C: the terminal signals kubectl and zenify together.
const interruptGrace = 500 * time.Millisecond

func (d infraDeps) uiCmd() *cobra.Command {
	var local, stg, noOpen bool
	var kubeconfig string
	var port int
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Mở UI OpenBao của staging qua port-forward tới khi Ctrl-C", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			target, err := d.targetFor(cmd, local, stg)
			if err != nil {
				return err
			}
			if target != targetStaging {
				return exitcode.New(exitcode.BadArgs, errors.New("ui is only available in the staging context"))
			}
			return d.runUI(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), kubeconfig, port, noOpen)
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "use the devbox k3s")
	cmd.Flags().BoolVar(&stg, "stg", false, "use staging")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "staging kubeconfig file")
	cmd.Flags().IntVar(&port, "port", 0, "local port (default: the OpenBao port of the manifest)")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "do not open a browser")
	return cmd
}

// runUI holds a port-forward to the staging OpenBao until Ctrl-C (exit 0) or
// until kubectl exits (failure).
func (d infraDeps) runUI(ctx context.Context, out, errOut io.Writer, kubeconfig string, port int, noOpen bool) error {
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt)
	defer stopSignals()
	ob, k, err := d.stgSetup(kubeconfig)
	if err != nil {
		return err
	}
	if port == 0 {
		port = ob.Port
	}
	base, done, stop, err := d.stg.hold(ctx, k, ob, port)
	if err != nil {
		return err
	}
	page, err := url.JoinPath(base, "ui")
	if err != nil {
		return errors.Join(failStep("ui", err), stop())
	}
	fmt.Fprintf(out, "OpenBao UI: %s\n", page)
	fmt.Fprintf(out, "login: method Userpass, user %s\n", ob.UIUser)
	fmt.Fprintf(out, "from another machine: ssh -L %d:127.0.0.1:%d <host>\n", port, port)
	fmt.Fprintln(out, "press Ctrl-C to close")
	if !noOpen {
		if err := d.stg.open(page); err != nil {
			fmt.Fprintf(errOut, "warning: could not open a browser: %v\n", err)
		}
	}

	select {
	case <-ctx.Done():
	case exit := <-done:
		select {
		case <-ctx.Done():
		case <-time.After(interruptGrace):
			// stop only repeats the exit status carried by exit
			_ = stop()
			return exitcode.New(exitcode.Fail, exit)
		}
	}
	// the canceled context has already killed kubectl, so what stop reports is
	// that kill, not a failure
	_ = stop()
	return nil
}
