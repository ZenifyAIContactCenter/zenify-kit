package manifest

import (
	"fmt"
	"regexp"
	"strings"
)

// OpenBao locates the staging OpenBao. Names only: each dev brings their own
// kubeconfig and login, and no credential is ever stored here.
type OpenBao struct {
	Namespace      string `yaml:"namespace"`
	Service        string `yaml:"service"`
	Port           int    `yaml:"port"`
	AppNamespace   string `yaml:"appNamespace"`
	InstanceSuffix string `yaml:"instanceSuffix"` // may be empty
	KVMount        string `yaml:"kvMount"`
	KVPrefix       string `yaml:"kvPrefix"`
	UIUser         string `yaml:"uiUser"`
}

var (
	dnsLabelRe       = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	instanceSuffixRe = regexp.MustCompile(`^[a-z0-9-]*$`)
)

// validate rejects values that are unsafe to pass to kubectl or to build an
// OpenBao path from.
func (o *OpenBao) validate(label string) error {
	for _, f := range []struct{ name, value string }{
		{"namespace", o.Namespace},
		{"service", o.Service},
		{"appNamespace", o.AppNamespace},
	} {
		if !dnsLabelRe.MatchString(f.value) {
			return fmt.Errorf("manifest %s: openbao.%s %q is not a DNS-1123 label", label, f.name, f.value)
		}
	}
	if o.Port < 1 || o.Port > 65535 {
		return fmt.Errorf("manifest %s: openbao.port %d is out of range 1-65535", label, o.Port)
	}
	if !instanceSuffixRe.MatchString(o.InstanceSuffix) {
		return fmt.Errorf("manifest %s: openbao.instanceSuffix %q may only contain a-z, 0-9 and '-'", label, o.InstanceSuffix)
	}
	for _, f := range []struct{ name, value string }{
		{"kvMount", o.KVMount},
		{"kvPrefix", o.KVPrefix},
		{"uiUser", o.UIUser},
	} {
		if f.value == "" || strings.HasPrefix(f.value, "/") || strings.HasSuffix(f.value, "/") {
			return fmt.Errorf("manifest %s: openbao.%s %q must be non-empty without a leading or trailing '/'", label, f.name, f.value)
		}
	}
	return nil
}
