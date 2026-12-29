package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckLineAllowsEmptySecretFields(t *testing.T) {
	lines := []string{
		`api_key: ""`,
		`api_key: ''`,
		`password: null`,
		`token: ~`,
		`secret_name: demo`,
		`endpoint: "http://localhost:8080"`,
	}
	for _, line := range lines {
		if findings := checkLine("config.yml", 1, line); len(findings) != 0 {
			t.Errorf("checkLine(%q) = %v, want no findings", line, findings)
		}
	}
}

func TestCheckLineDetectsSecrets(t *testing.T) {
	cases := []string{
		`api_key: "real-secret"`,
		`tools:` + "\n" + `  search: {password: "hunter2"}`,
		`authorization: Bearer abcdefghijklmnopqrstuvwxyz`,
		`url: https://user:pass@example.com`,
		`token: sk-123456789012345678901234567890`,
		`key: AKIA1234567890ABCDEF`,
	}
	for _, line := range cases {
		if findings := checkLine("config.yml", 4, line); len(findings) == 0 {
			t.Errorf("checkLine(%q) = no findings, want at least one", line)
		}
	}
}

func TestRunWritesLabelsAndRejectsSecrets(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(cfg, []byte("tools:\n  todo:\n    api_key: \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "labels.txt")
	if code := run([]string{"-out", out, "-label", "org.opencontainers.image.title=demo", cfg}, os.Stderr); code != 0 {
		t.Fatalf("run() = %d, want 0", code)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "org.opencontainers.image.title=demo\n"; got != want {
		t.Fatalf("labels = %q, want %q", got, want)
	}

	bad := filepath.Join(dir, "bad.yml")
	if err := os.WriteFile(bad, []byte("api_key: real-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"-out", out, bad}, os.Stderr); code != 1 {
		t.Fatalf("run(bad) = %d, want 1", code)
	}
	if code := run([]string{"-label", "api_key=real-secret"}, os.Stderr); code != 1 {
		t.Fatalf("run(bad label) = %d, want 1", code)
	}
}

func TestFindingNeverContainsSecretValue(t *testing.T) {
	findings := checkLine("config.yml", 1, `api_key: "super-secret-value"`)
	if len(findings) == 0 {
		t.Fatal("expected finding")
	}
	for _, f := range findings {
		if strings.Contains(f.String(), "super-secret-value") {
			t.Fatalf("finding leaks secret value: %s", f)
		}
	}
}
