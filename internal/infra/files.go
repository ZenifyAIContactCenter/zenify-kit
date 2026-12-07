package infra

import (
	"fmt"
	"os"
	"path/filepath"
)

func infraDir(home string) string { return filepath.Join(home, ".zenify", "infra") }

// writeFileAtomic writes data to <home>/.zenify/infra/<name> (0600) via a temp
// file in the same directory + rename, so readers never see a partial file.
func writeFileAtomic(home, name string, data []byte) error {
	return writeFileAtomicIn(infraDir(home), name, data)
}

// writeFileAtomicIn is writeFileAtomic into dir (created 0700).
func writeFileAtomicIn(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("infra: mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, name+".*.tmp")
	if err != nil {
		return fmt.Errorf("infra: temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("infra: write %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("infra: chmod %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("infra: close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("infra: rename to %s: %w", name, err)
	}
	return nil
}

// envDir holds the host-side files of env slug.
func envDir(home, slug string) string { return filepath.Join(infraDir(home), "envs", slug) }

// SaveEnvAccounts writes the E2E accounts file of env slug (0600, in a 0700
// directory, atomically) and returns its absolute path.
func SaveEnvAccounts(home, slug string, data []byte) (string, error) {
	dir := envDir(home, slug)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("infra: mkdir %s: %w", dir, err)
	}
	// MkdirAll keeps the mode of a directory that already exists.
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302 -- a directory needs x to be listed by its owner
		return "", fmt.Errorf("infra: chmod %s: %w", dir, err)
	}
	if err := writeFileAtomicIn(dir, "accounts.json", data); err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Join(dir, "accounts.json"))
	if err != nil {
		return "", fmt.Errorf("infra: accounts path: %w", err)
	}
	return path, nil
}

// RemoveEnvAccounts deletes the host-side files of env slug; none is not an error.
func RemoveEnvAccounts(home, slug string) error {
	dir := envDir(home, slug)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("infra: remove %s: %w", dir, err)
	}
	return nil
}
