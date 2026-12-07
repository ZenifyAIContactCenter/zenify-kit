package cli

import (
	"fmt"
	"os"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// localInfraDomain is the domain of the local infra env recorded in state.json,
// or "" when this machine has none.
func localInfraDomain() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", exitcode.New(exitcode.Fail, err)
	}
	st, err := infra.LoadState(home)
	if err != nil {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("read local infra state: %w", err))
	}
	if st == nil {
		return "", nil
	}
	return st.Domain, nil
}
