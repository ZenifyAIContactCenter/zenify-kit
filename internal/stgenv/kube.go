// Package stgenv reaches the staging cluster with the developer's own
// kubeconfig. It never touches the local k3s kubeconfig of package infra, nor
// ~/.kube/config.
package stgenv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// defaultKubeconfig is the file looked up in the zenify home when neither the
// flag nor the env var names one.
const defaultKubeconfig = "staging.kubeconfig"

// ResolveKubeconfig picks the staging kubeconfig: flag, then env, then
// home/staging.kubeconfig. A file named explicitly but unreadable is an error,
// never a reason to try the next source.
func ResolveKubeconfig(flag, env, home string, stat func(string) error) (string, error) {
	path, source, hint := filepath.Join(home, defaultKubeconfig), "default", "; copy your staging kubeconfig there"
	switch {
	case flag != "":
		path, source, hint = flag, "flag", ""
	case env != "":
		path, source, hint = env, "environment", ""
	}
	if err := stat(path); err != nil {
		return "", exitcode.New(exitcode.BadArgs, fmt.Errorf("staging kubeconfig %s (from %s): %w%s", path, source, err, hint))
	}
	return path, nil
}

// Kube runs kubectl against one explicit kubeconfig.
type Kube struct {
	R          infra.BuildRunner
	Kubeconfig string
	LookPath   func(string) (string, error) // nil means exec.LookPath

	startFn startFunc // nil means execStart; tests substitute it
}

// args prefixes args with the kubeconfig. An empty one is refused: kubectl
// would fall back to the user's default cluster.
func (k Kube) args(args []string) ([]string, error) {
	if k.Kubeconfig == "" {
		return nil, exitcode.New(exitcode.BadArgs, errors.New("no staging kubeconfig set"))
	}
	return append([]string{"--kubeconfig", k.Kubeconfig}, args...), nil
}

// Run runs kubectl and returns its stdout.
func (k Kube) Run(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	full, err := k.args(args)
	if err != nil {
		return nil, err
	}
	out, err := k.R.Run(ctx, stdin, "kubectl", full...)
	if err != nil {
		return out, exitcode.New(exitcode.Fail, fmt.Errorf("kubectl: %w", err))
	}
	return out, nil
}

// Check reports whether kubectl is installed.
func (k Kube) Check() error {
	look := k.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if _, err := look("kubectl"); err != nil {
		return exitcode.New(exitcode.Fail, fmt.Errorf("kubectl not found, install kubectl and retry: %w", err))
	}
	return nil
}
