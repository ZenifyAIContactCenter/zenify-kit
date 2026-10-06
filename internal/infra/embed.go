package infra

import _ "embed"

//go:embed template/catalog.yaml
var catalogYAML []byte

//go:embed template/docker-compose.yml.tmpl
var composeTmpl string
