package agentseat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnitFileWithCarriesPathAndServeArgs(t *testing.T) {
	opt := UnitOptions{Path: "/home/u/.local/bin:/usr/bin", Args: []string{"--manifest", "/opt/my dir/m.yaml"}}
	_, b := UnitFileWith("linux", "/usr/local/bin/zenify", "/home/u", opt)
	for _, want := range []string{"Environment=PATH=/home/u/.local/bin:/usr/bin", `ExecStart=/usr/local/bin/zenify agent serve --manifest "/opt/my dir/m.yaml"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("systemd unit lacks %q:\n%s", want, b)
		}
	}
	_, b = UnitFileWith("darwin", "/usr/local/bin/zenify", "/Users/u", opt)
	for _, want := range []string{"<key>EnvironmentVariables</key>", "<string>/home/u/.local/bin:/usr/bin</string>", "<string>--manifest</string>", "<string>/opt/my dir/m.yaml</string>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("plist lacks %q:\n%s", want, b)
		}
	}
}

func TestResolveRealStopsAtASymlinkLoop(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.Symlink(b, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, b); err != nil {
		t.Fatal(err)
	}
	if got := resolveReal(filepath.Join(a, "x")); within(dir, got) {
		t.Fatalf("a loop resolved to %q, inside the allowed dir", got)
	}
	in := `{"tool_name":"Write","cwd":"` + dir + `","tool_input":{"file_path":"` + a + `/f"}}`
	if msg, block := Guard(strings.NewReader(in), []string{dir}); !block {
		t.Fatalf("a symlink loop must block, msg=%q", msg)
	}
}
