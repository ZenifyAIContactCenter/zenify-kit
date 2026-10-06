// Package proxy holds the domain side of `zenify local`: CoreDNS config today,
// the site model and Generator interface in later tasks.
package proxy

import (
	"bytes"
	_ "embed"
	"text/template"
)

//go:embed template/Corefile.tmpl
var corefileTmpl string

var corefile = template.Must(template.New("Corefile").Parse(corefileTmpl))

// RenderCorefile renders the CoreDNS config answering every *.test name with
// 127.0.0.1. bindHost is the address CoreDNS binds inside its container:
// 127.0.0.2 on Linux (host network), 0.0.0.0 on macOS (the host side of the
// published port is already 127.0.0.1-only).
func RenderCorefile(bindHost string) []byte {
	var b bytes.Buffer
	// The template and its data are fixed; Execute cannot fail on them.
	if err := corefile.Execute(&b, struct{ BindHost string }{bindHost}); err != nil {
		panic(err)
	}
	return b.Bytes()
}
