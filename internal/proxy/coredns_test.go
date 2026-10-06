package proxy

import (
	"strings"
	"testing"
)

func TestRenderCorefile(t *testing.T) {
	for _, host := range []string{"127.0.0.2", "0.0.0.0"} {
		s := string(RenderCorefile(host))
		if !strings.Contains(s, "bind "+host+"\n") {
			t.Errorf("bind %s missing:\n%s", host, s)
		}
		if !strings.Contains(s, `answer "{{ .Name }} 60 IN A 127.0.0.1"`) {
			t.Errorf("CoreDNS template expression not preserved:\n%s", s)
		}
		if !strings.Contains(s, "test:53 {") {
			t.Error("test zone missing")
		}
	}
}
