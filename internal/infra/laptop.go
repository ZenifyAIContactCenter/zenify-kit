package infra

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
)

const hostsFile = "/etc/hosts"

// laptopTrustStores are the CA tools a laptop may have, first match wins:
// update-ca-trust (Arch, Omarchy, Fedora) reads anchors, update-ca-certificates (Debian, Ubuntu).
var laptopTrustStores = []struct{ tool, dir string }{
	{"update-ca-trust", "/etc/ca-certificates/trust-source/anchors"},
	{"update-ca-certificates", "/usr/local/share/ca-certificates"},
}

// laptopLookPath and laptopReadFile reach the laptop; tests replace them.
var (
	laptopLookPath = exec.LookPath
	laptopReadFile = os.ReadFile
)

// HostsWithDevbox returns cur with the managed block of device name mapping
// every host to ip: a block of that name is replaced, every other line kept.
// An unterminated block is an error, so the rest of the file is never dropped.
func HostsWithDevbox(cur []byte, name, ip string, hosts []string) ([]byte, error) {
	if net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("hosts: %q is not an IP address", ip)
	}
	for _, h := range hosts {
		if err := validDomainName(h); err != nil {
			return nil, fmt.Errorf("hosts: %w", err)
		}
	}
	begin, end := "# BEGIN zenify devbox "+name, "# END zenify devbox "+name
	var out []string
	in := false
	if s := strings.TrimRight(string(cur), "\n"); s != "" {
		for _, l := range strings.Split(s, "\n") {
			// an editor may leave \r or trailing spaces on a marker line
			switch t := strings.TrimSpace(l); {
			case t == begin:
				in = true
			case in && t == end:
				in = false
			case !in:
				out = append(out, l)
			}
		}
	}
	if in {
		return nil, fmt.Errorf("%s has %q without %q: fix the file by hand", hostsFile, begin, end)
	}
	if len(hosts) > 0 {
		out = append(out, begin)
		for _, h := range hosts {
			out = append(out, ip+" "+h)
		}
		out = append(out, end)
	}
	return []byte(strings.Join(out, "\n") + "\n"), nil
}

// SetupLaptop makes this machine reach the devbox env of device name: its
// /etc/hosts block maps hosts (each under domain) to ip, and the devbox CA is
// trusted. sudo is called once, only before the first change, so a rerun with
// nothing to change asks for no password. changed is false when both held.
func SetupLaptop(ctx context.Context, r Runner, home, name, ip, domain string, hosts []string, caPEM []byte, sudo func() error) (changed bool, err error) {
	if err := validDomainName(domain); err != nil {
		return false, fmt.Errorf("laptop hosts: %w", err)
	}
	// the devbox reports its domain: only a .test one (what infra config
	// accepts) may be pointed at it, never a real domain
	if !strings.HasSuffix(domain, ".test") {
		return false, fmt.Errorf("laptop hosts: env domain %s does not end in .test", domain)
	}
	for _, h := range hosts {
		if h != domain && !strings.HasSuffix(h, "."+domain) {
			return false, fmt.Errorf("laptop hosts: %s is outside the env domain %s", h, domain)
		}
	}
	cur, err := laptopReadFile(hostsFile)
	if err != nil {
		return false, fmt.Errorf("laptop hosts: %w", err)
	}
	next, err := HostsWithDevbox(cur, name, ip, hosts)
	if err != nil {
		return false, fmt.Errorf("laptop hosts: %w", err)
	}
	if !bytes.Equal(cur, next) {
		if err := sudo(); err != nil {
			return false, err
		}
		if err := writeLaptopFile(ctx, r, hostsFile, next); err != nil {
			return false, fmt.Errorf("laptop hosts: %w", err)
		}
		changed = true
	}
	caChanged, err := InstallLaptopCA(ctx, r, home, name, caPEM, sudo)
	return changed || caChanged, err
}

// InstallLaptopCA trusts the CA of device name on this machine, under a file
// and NSS nickname of that device, so a second devbox never replaces the
// first one's CA. The system store is rewritten when the anchor differs or the
// CA is missing from the generated bundle (an earlier update failed).
func InstallLaptopCA(ctx context.Context, r Runner, home, name string, rawPEM []byte, sudo func() error) (bool, error) {
	crt, err := validateCA(rawPEM)
	if err != nil {
		return false, fmt.Errorf("laptop CA: %w", err)
	}
	tool, dir := "", ""
	for _, s := range laptopTrustStores {
		if _, err := laptopLookPath(s.tool); err == nil {
			tool, dir = s.tool, s.dir
			break
		}
	}
	if tool == "" {
		return false, errors.New("laptop CA: neither update-ca-trust nor update-ca-certificates is installed")
	}
	nick := "zenify-devbox-" + name
	anchor := dir + "/" + nick + ".crt"
	cur, err := laptopReadFile(anchor)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("laptop CA: %w", err)
	}
	inBundle, err := bundleHas(crt)
	if err != nil {
		return false, fmt.Errorf("laptop CA: %w", err)
	}
	changed := false
	if !samePEM(cur, crt) || !inBundle {
		if err := sudo(); err != nil {
			return false, err
		}
		if err := writeLaptopFile(ctx, r, anchor, crt); err != nil {
			return false, fmt.Errorf("laptop CA: %w", err)
		}
		if _, err := r.Run(ctx, nil, "sudo", tool); err != nil {
			return true, fmt.Errorf("laptop CA: %s: %w", tool, err)
		}
		changed = true
	}
	if _, err := laptopLookPath("certutil"); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return changed, nil // no NSS tools: browsers on p11-kit read the system store
		}
		return changed, fmt.Errorf("laptop CA: look up certutil: %w", err)
	}
	nss, err := installNSSAs(ctx, r, home, crt, nick)
	return changed || nss, err
}

// writeLaptopFile writes a world-readable root file: /etc/hosts and a CA
// anchor must stay 0644 whatever the umask the temp file was created under.
func writeLaptopFile(ctx context.Context, r Runner, p string, content []byte) error {
	if err := writeRootFile(ctx, r, p, content); err != nil {
		return err
	}
	if _, err := r.Run(ctx, nil, "sudo", "chmod", "0644", p); err != nil {
		return fmt.Errorf("chmod %s: %w", p, err)
	}
	return nil
}
