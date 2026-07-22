package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteHostsConfig(t *testing.T) {
	tmpDir := t.TempDir()

	err := WriteHostsConfig(tmpDir, "5732")
	if err != nil {
		t.Fatalf("WriteHostsConfig failed: %v", err)
	}

	hostsFile := filepath.Join(tmpDir, "s3.local", "hosts.toml")
	data, err := os.ReadFile(hostsFile)
	if err != nil {
		t.Fatalf("hosts.toml not created: %v", err)
	}

	content := string(data)

	if !strings.Contains(content, "http://localhost:5732") {
		t.Errorf("hosts.toml missing localhost URL, got:\n%s", content)
	}

	if !strings.Contains(content, `capabilities = ["pull", "resolve"]`) {
		t.Errorf("hosts.toml missing capabilities, got:\n%s", content)
	}
}

func TestWriteHostsConfig_CreatesDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	certsDir := filepath.Join(tmpDir, "certs.d")

	err := WriteHostsConfig(certsDir, "5732")
	if err != nil {
		t.Fatalf("WriteHostsConfig failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(certsDir, "s3.local", "hosts.toml")); os.IsNotExist(err) {
		t.Fatal("hosts.toml not created in new directory")
	}
}

func TestRemoveHostsConfig(t *testing.T) {
	tmpDir := t.TempDir()
	if err := WriteHostsConfig(tmpDir, "5732"); err != nil {
		t.Fatalf("WriteHostsConfig: %v", err)
	}
	if _, err := os.Stat(HostsConfigPath(tmpDir)); err != nil {
		t.Fatalf("hosts.toml should exist: %v", err)
	}
	if err := RemoveHostsConfig(tmpDir); err != nil {
		t.Fatalf("RemoveHostsConfig: %v", err)
	}
	if _, err := os.Stat(HostsConfigPath(tmpDir)); !os.IsNotExist(err) {
		t.Fatalf("hosts.toml should be gone, stat err = %v", err)
	}
	// Removing again (already absent) must not error.
	if err := RemoveHostsConfig(tmpDir); err != nil {
		t.Fatalf("RemoveHostsConfig on missing file: %v", err)
	}
}

func TestHostsConfigPath(t *testing.T) {
	got := HostsConfigPath("/etc/containerd/certs.d")
	want := filepath.Join("/etc/containerd/certs.d", "s3.local", "hosts.toml")
	if got != want {
		t.Fatalf("HostsConfigPath = %q, want %q", got, want)
	}
}
