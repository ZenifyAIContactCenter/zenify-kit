package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSudoScript_Linux_IdempotentAndUndo(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not available")
	}
	if err := exec.Command("docker", "image", "inspect", "ubuntu:24.04").Run(); err != nil {
		if out, perr := exec.Command("docker", "pull", "-q", "ubuntu:24.04").CombinedOutput(); perr != nil {
			t.Skipf("ubuntu:24.04 unavailable: %s", out)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "setup.sh"), setupTestDomainsSh, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte(sudoScriptHarness), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("timeout", "110", "docker", "run", "--rm", "-v", dir+":/t:ro", "ubuntu:24.04", "bash", "/t/run.sh")
	done := make(chan struct{})
	var out []byte
	var err error
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(115 * time.Second):
		t.Fatal("harness timed out")
	}
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "HARNESS-OK") {
		t.Fatalf("harness did not finish:\n%s", out)
	}
}

// Runs inside the container as root with a fake non-root SUDO_USER. The
// container has no systemd, so systemctl is stubbed; everything else is real.
const sudoScriptHarness = `set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq >/dev/null
apt-get install -y -qq ca-certificates openssl libnss3-tools sudo >/dev/null
useradd -m dev
printf '#!/bin/sh\nexit 0\n' > /usr/local/bin/systemctl && chmod +x /usr/local/bin/systemctl
L=/home/dev/localenv
mkdir -p $L/scripts $L/data/caddy/caddy/pki/authorities/local /home/dev/.pki/nssdb
cp /t/setup.sh $L/scripts/setup-test-domains.sh
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=Caddy Local Authority" \
  -keyout /tmp/k.pem -out $L/data/caddy/caddy/pki/authorities/local/root.crt 2>/dev/null
chown -R dev:dev /home/dev
sudo -u dev certutil -d sql:/home/dev/.pki/nssdb -N --empty-password
export SUDO_USER=dev
S=$L/scripts/setup-test-domains.sh
bash $S >/dev/null
bash $S >/dev/null
n=$(sudo -u dev certutil -d sql:/home/dev/.pki/nssdb -L | grep -c "Zenify local (Caddy)" || true)
[ "$n" = 1 ] || { echo "expected 1 NSS entry, got $n"; exit 1; }
[ -f /etc/systemd/resolved.conf.d/zenify-test.conf ] || { echo "drop-in missing"; exit 1; }
[ -f /usr/local/share/ca-certificates/zenify-local-caddy.crt ] || { echo "CA missing"; exit 1; }
bash $S --undo >/dev/null
bash $S --undo >/dev/null
[ ! -e /etc/systemd/resolved.conf.d/zenify-test.conf ] || { echo "drop-in left"; exit 1; }
[ ! -e /usr/local/share/ca-certificates/zenify-local-caddy.crt ] || { echo "CA left"; exit 1; }
n=$(sudo -u dev certutil -d sql:/home/dev/.pki/nssdb -L | grep -c "Zenify local (Caddy)" || true)
[ "$n" = 0 ] || { echo "NSS entry left"; exit 1; }
echo HARNESS-OK
`

func TestSudoScripts_MacOSHasUndoAndResolver(t *testing.T) {
	s := string(setupTestDomainsMacOSSh)
	for _, want := range []string{"/etc/resolver/test", "nameserver 127.0.0.1", "port 53", "--undo", "security add-trusted-cert -d -r trustRoot -k \"$KEYCHAIN\"", "KEYCHAIN=/Library/Keychains/System.keychain", "certutil"} {
		if !strings.Contains(s, want) {
			t.Errorf("macOS script lacks %q", want)
		}
	}
}
