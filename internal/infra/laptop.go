package infra

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const hostsFile = "/etc/hosts"

// laptopTrustStore is one distro family's system CA store: the tool that
// rebuilds it, the anchors directory it reads and the bundle it writes.
// nssViaSystem: NSS reads the system store through p11-kit, so browsers
// trust the CA without certutil; otherwise certutil is required.
type laptopTrustStore struct {
	family, tool, dir, bundle string
	nssViaSystem              bool
}

// laptopTrustStores, first match wins: the tool is installed and its anchors
// directory exists (Fedora and Arch share update-ca-trust, not the directory).
var laptopTrustStores = []laptopTrustStore{
	{"Fedora", "update-ca-trust", "/etc/pki/ca-trust/source/anchors", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", true},
	{"Arch", "update-ca-trust", "/etc/ca-certificates/trust-source/anchors", "/etc/ca-certificates/extracted/tls-ca-bundle.pem", true},
	{"Debian", "update-ca-certificates", "/usr/local/share/ca-certificates", "/etc/ssl/certs/ca-certificates.crt", false},
}

// laptopLookPath, laptopReadFile and laptopIsDir reach the laptop; tests replace them.
var (
	laptopLookPath = exec.LookPath
	laptopReadFile = os.ReadFile
	laptopIsDir    = func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
)

// validHostName accepts a full lower-case DNS name of at most 253 bytes and
// 63-byte labels (validDomainName keeps room for a prefix; a host needs none).
func validHostName(h string) bool {
	if len(h) == 0 || len(h) > 253 || !domainRe.MatchString(h) {
		return false
	}
	for _, l := range strings.Split(h, ".") {
		if len(l) > 63 {
			return false
		}
	}
	return true
}

// HostsWithDevbox returns cur with the managed block of device name mapping
// every host to ip: a block of that name is replaced, every other line kept.
// An unterminated block is an error, so the rest of the file is never dropped.
func HostsWithDevbox(cur []byte, name, ip string, hosts []string) ([]byte, error) {
	if net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("hosts: %q is not an IP address", ip)
	}
	for _, h := range hosts {
		if !validHostName(h) {
			return nil, fmt.Errorf("hosts: %q is not a DNS name", h)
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
	// a host another line already points elsewhere (another devbox on the same
	// domain) would resolve to two addresses: the first one wins, silently
	for _, l := range out {
		mapping, _, _ := strings.Cut(l, "#") // a trailing comment maps nothing
		f := strings.Fields(mapping)
		if len(f) < 2 || f[0] == ip {
			continue
		}
		for _, h := range hosts {
			if slices.ContainsFunc(f[1:], func(n string) bool { return strings.EqualFold(n, h) }) {
				return nil, fmt.Errorf("%s already maps %s to %s: remove that line (or the other devbox's block), or give this devbox another domain (zenify infra config --domain)", hostsFile, h, f[0])
			}
		}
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
	// every check that can refuse runs before any change: never leave hosts
	// pointing at a devbox whose CA could not be trusted
	plan, err := planLaptopCA(caPEM)
	if err != nil {
		return false, err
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
	caChanged, err := plan.install(ctx, r, home, name, sudo)
	return changed || caChanged, err
}

// laptopCAPlan is a CA that passed every check, with the store it goes to.
type laptopCAPlan struct {
	crt          []byte
	st           *laptopTrustStore
	haveCertutil bool
}

// InstallLaptopCA trusts the CA of device name on this machine, under a file
// and NSS nickname of that device, so a second devbox never replaces the
// first one's CA. The system store is rewritten when the anchor differs or the
// CA is missing from the generated bundle (an earlier update failed).
func InstallLaptopCA(ctx context.Context, r Runner, home, name string, rawPEM []byte, sudo func() error) (bool, error) {
	plan, err := planLaptopCA(rawPEM)
	if err != nil {
		return false, err
	}
	return plan.install(ctx, r, home, name, sudo)
}

// planLaptopCA checks the CA, picks the system store and requires certutil
// where browsers read only NSS; it changes nothing.
func planLaptopCA(rawPEM []byte) (laptopCAPlan, error) {
	crt, err := validateCA(rawPEM)
	if err != nil {
		return laptopCAPlan{}, fmt.Errorf("laptop CA: %w", err)
	}
	var st *laptopTrustStore
	for i, s := range laptopTrustStores {
		if _, err := laptopLookPath(s.tool); err == nil && laptopIsDir(s.dir) {
			st = &laptopTrustStores[i]
			break
		}
	}
	if st == nil {
		return laptopCAPlan{}, errors.New("laptop CA: no known system CA store (update-ca-trust with /etc/pki/ca-trust or /etc/ca-certificates, or update-ca-certificates)")
	}
	// checked before any change: without certutil a Debian browser would not
	// trust the CA while the step reported it trusted
	_, lookErr := laptopLookPath("certutil")
	if lookErr != nil && !errors.Is(lookErr, exec.ErrNotFound) {
		return laptopCAPlan{}, fmt.Errorf("laptop CA: look up certutil: %w", lookErr)
	}
	haveCertutil := lookErr == nil
	if !haveCertutil && !st.nssViaSystem {
		return laptopCAPlan{}, fmt.Errorf("laptop CA: certutil not found: on %s, Chrome and Firefox read their own NSS store, install libnss3-tools and rerun", st.family)
	}
	return laptopCAPlan{crt: crt, st: st, haveCertutil: haveCertutil}, nil
}

// install writes the planned CA: the system store, then the shared NSS DB and
// every Firefox profile DB when certutil exists (Firefox keeps its own store).
func (p laptopCAPlan) install(ctx context.Context, r Runner, home, name string, sudo func() error) (bool, error) {
	crt, st := p.crt, p.st
	nick := "zenify-devbox-" + name
	anchor := st.dir + "/" + nick + ".crt"
	cur, err := laptopReadFile(anchor)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("laptop CA: %w", err)
	}
	inBundle, err := bundleHasAt(st.bundle, crt)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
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
		if _, err := r.Run(ctx, nil, "sudo", st.tool); err != nil {
			return true, fmt.Errorf("laptop CA: %s: %w", st.tool, err)
		}
		changed = true
	}
	if !p.haveCertutil {
		return changed, nil // NSS reads the system store through p11-kit here
	}
	dirs := []string{nssDir(home)}
	for _, pat := range []string{
		filepath.Join(home, ".mozilla", "firefox", "*", "cert9.db"),
		filepath.Join(home, "snap", "firefox", "common", ".mozilla", "firefox", "*", "cert9.db"),
	} {
		dbs, err := filepath.Glob(pat)
		if err != nil {
			return changed, fmt.Errorf("laptop CA: find Firefox profiles: %w", err)
		}
		for _, db := range dbs {
			dirs = append(dirs, filepath.Dir(db))
		}
	}
	for _, dir := range dirs {
		nss, err := installNSSIn(ctx, r, dir, crt, nick)
		if err != nil {
			return changed, err
		}
		changed = changed || nss
	}
	return changed, nil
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
