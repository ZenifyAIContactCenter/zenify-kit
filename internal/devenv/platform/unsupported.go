package platform

import (
	"errors"
	"fmt"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// ErrUnsupported is returned by Detect for an OS the kit cannot manage.
var ErrUnsupported = errors.New("unsupported platform")

func unsupported(goos string) error {
	return exitcode.New(exitcode.Fail, fmt.Errorf("%w: %s (zenify local supports linux and darwin)", ErrUnsupported, goos))
}
