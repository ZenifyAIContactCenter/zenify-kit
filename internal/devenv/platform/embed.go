package platform

import _ "embed"

//go:embed template/setup-test-domains.sh
var setupTestDomainsSh []byte

//go:embed template/setup-test-domains-macos.sh
var setupTestDomainsMacOSSh []byte
