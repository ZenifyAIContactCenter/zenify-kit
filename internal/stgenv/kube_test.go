package stgenv

import (
	"context"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

func statOnly(files ...string) func(string) error {
	return func(p string) error {
		if slices.Contains(files, p) {
			return nil
		}
		return fs.ErrNotExist
	}
}

func TestResolveKubeconfig(t *testing.T) {
	const def = "/h/staging.kubeconfig"
	tests := []struct {
		name, flag, env string
		files           []string
		want            string
		wantErr         []string
	}{
		{name: "flag wins", flag: "/a", env: "/e", files: []string{"/a", "/e", def}, want: "/a"},
		{name: "env over default", env: "/e", files: []string{"/e", def}, want: "/e"},
		{name: "default", files: []string{def}, want: def},
		{name: "missing flag never falls back", flag: "/a", files: []string{def}, wantErr: []string{"/a"}},
		{name: "missing env never falls back", env: "/missing", files: []string{def}, wantErr: []string{"/missing"}},
		{name: "nothing", wantErr: []string{def, "copy"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveKubeconfig(tc.flag, tc.env, "/h", statOnly(tc.files...))
			if tc.wantErr == nil {
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("got %q, want error", got)
			}
			for _, s := range tc.wantErr {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q lacks %q", err, s)
				}
			}
		})
	}
}

func TestKubeCheck(t *testing.T) {
	k := Kube{LookPath: func(string) (string, error) { return "", fs.ErrNotExist }}
	err := k.Check()
	if err == nil || !strings.Contains(err.Error(), "install kubectl") {
		t.Fatalf("got %v, want install kubectl hint", err)
	}
}

type recordRunner struct {
	argv []string
}

func (r *recordRunner) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	r.argv = append([]string{name}, args...)
	return nil, nil
}

func (r *recordRunner) RunEnv(context.Context, []string, string, ...string) ([]byte, error) {
	return nil, nil
}

func (r *recordRunner) Start(context.Context, string, ...string) (func() error, error) {
	return nil, nil
}

func TestKubeRunPinsKubeconfig(t *testing.T) {
	r := &recordRunner{}
	if _, err := (Kube{R: r, Kubeconfig: "/f"}).Run(context.Background(), nil, "get", "pods"); err != nil {
		t.Fatal(err)
	}
	want := []string{"kubectl", "--kubeconfig", "/f", "get", "pods"}
	if !slices.Equal(r.argv, want) {
		t.Fatalf("argv = %q, want %q", r.argv, want)
	}

	// without a kubeconfig, kubectl would fall back to the user's default cluster
	r.argv = nil
	if _, err := (Kube{R: r}).Run(context.Background(), nil, "get", "pods"); err == nil || r.argv != nil {
		t.Fatalf("err = %v, argv = %q; want refusal without running kubectl", err, r.argv)
	}
}
