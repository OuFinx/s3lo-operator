package setup

import (
	"fmt"
	"os"
	"path/filepath"
)

const hostsTemplate = `server = "http://localhost:%s"

[host."http://localhost:%s"]
  capabilities = ["pull", "resolve"]
  skip_verify = true
`

// registryHostDir is the certs.d subdirectory for the s3.local registry host.
const registryHostDir = "s3.local"

// HostsConfigPath returns the path of the hosts.toml written under certsDir.
func HostsConfigPath(certsDir string) string {
	return filepath.Join(certsDir, registryHostDir, "hosts.toml")
}

// WriteHostsConfig writes the containerd hosts.toml for the "s3.local" registry host.
func WriteHostsConfig(certsDir, port string) error {
	dir := filepath.Join(certsDir, registryHostDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create hosts dir %s: %w", dir, err)
	}

	content := fmt.Sprintf(hostsTemplate, port, port)
	hostsFile := filepath.Join(dir, "hosts.toml")

	if err := os.WriteFile(hostsFile, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write hosts.toml: %w", err)
	}

	return nil
}

// RemoveHostsConfig removes the s3.local hosts.toml (and its now-empty directory)
// so a torn-down node does not keep a mapping to a dead proxy port. Missing files
// are not an error.
func RemoveHostsConfig(certsDir string) error {
	dir := filepath.Join(certsDir, registryHostDir)
	if err := os.Remove(filepath.Join(dir, "hosts.toml")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove hosts.toml: %w", err)
	}
	// Best-effort removal of the now-empty directory.
	_ = os.Remove(dir)
	return nil
}
