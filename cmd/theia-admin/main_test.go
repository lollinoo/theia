package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformSelection(t *testing.T) {
	dir := t.TempDir()
	ctrl := filepath.Join(dir, "control")
	if err := os.MkdirAll(ctrl, 0700); err != nil {
		t.Fatal(err)
	}
	validKubeConfig := `{
		"name": "theia",
		"namespace": "theia",
		"context": "test-context",
		"release": "v1.0.0",
		"backend_image": "theia-backend:v1.0.0",
		"frontend_image": "theia-frontend:v1.0.0",
		"hostname": "theia.local",
		"tls_secret": "theia-tls"
	}`
	if err := os.WriteFile(filepath.Join(ctrl, "kubernetes.json"), []byte(validKubeConfig), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Explicitly invalid platform with kubernetes.json present should return platform error
	err := run([]string{"unknown-test-cmd", "-dir", dir, "-platform", "bogus"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "platform must be docker or kubernetes") {
		t.Fatalf("expected 'platform must be docker or kubernetes', got: %v", err)
	}

	// 2. Explicitly docker platform with kubernetes.json present should route to docker
	err = run([]string{"unknown-test-cmd", "-dir", dir, "-platform", "docker"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unknown administration command") {
		t.Fatalf("expected docker routing ('unknown administration command'), got: %v", err)
	}

	// 3. Unspecified platform with kubernetes.json present should auto-route to kubernetes
	err = run([]string{"unknown-test-cmd", "-dir", dir}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unsupported Kubernetes administration command") {
		t.Fatalf("expected kubernetes routing ('unsupported Kubernetes administration command'), got: %v", err)
	}

	// 4. Unspecified platform without kubernetes.json present should default to docker
	emptyDir := t.TempDir()
	err = run([]string{"unknown-test-cmd", "-dir", emptyDir}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unknown administration command") {
		t.Fatalf("expected docker routing ('unknown administration command'), got: %v", err)
	}
}

func TestMonitoringFlagsValidation(t *testing.T) {
	dockerTests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "invalid metrics retention",
			args: []string{"install", "-release", "v1.8.0", "-metrics-retention", "0d"},
			want: "monitoring retention",
		},
		{
			name: "shell metacharacter in logs retention",
			args: []string{"install", "-release", "v1.8.0", "-logs-retention", "90d;id"},
			want: "monitoring retention",
		},
		{
			name: "shell metacharacter in syslog bind address",
			args: []string{"install", "-release", "v1.8.0", "-syslog-bind-address", "127.0.0.1;id"},
			want: "syslog bind address",
		},
		{
			name: "negative syslog udp port",
			args: []string{"install", "-release", "v1.8.0", "-syslog-udp-port", "-1"},
			want: "port must be between 0 and 65535",
		},
		{
			name: "out-of-range syslog tcp port",
			args: []string{"install", "-release", "v1.8.0", "-syslog-tcp-port", "65536"},
			want: "port must be between 0 and 65535",
		},
	}
	for _, tc := range dockerTests {
		t.Run("docker/"+tc.name, func(t *testing.T) {
			args := append([]string{tc.args[0], "-dir", t.TempDir()}, tc.args[1:]...)
			err := run(args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run(%v) = %v, want error containing %q", args, err, tc.want)
			}
		})
	}

	kubeTests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "invalid syslog service type",
			args: []string{"install", "-platform", "kubernetes", "-kube-context", "test-ctx", "-release", "v1.8.0", "-tls-secret", "theia-tls", "-syslog-service-type", "ExternalName"},
			want: "syslog service type",
		},
		{
			name: "invalid metrics retention",
			args: []string{"install", "-platform", "kubernetes", "-kube-context", "test-ctx", "-release", "v1.8.0", "-tls-secret", "theia-tls", "-metrics-retention", "90x"},
			want: "monitoring retention",
		},
		{
			name: "invalid syslog udp port",
			args: []string{"install", "-platform", "kubernetes", "-kube-context", "test-ctx", "-release", "v1.8.0", "-tls-secret", "theia-tls", "-syslog-udp-port", "70000"},
			want: "port must be between 0 and 65535",
		},
	}
	for _, tc := range kubeTests {
		t.Run("kubernetes/"+tc.name, func(t *testing.T) {
			args := append([]string{tc.args[0], "-dir", t.TempDir()}, tc.args[1:]...)
			err := run(args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run(%v) = %v, want error containing %q", args, err, tc.want)
			}
		})
	}

	// Explicit 0 ports and -disable-monitoring parse cleanly without flag errors.
	err := run([]string{
		"restore",
		"-dir", t.TempDir(),
		"-metrics-retention", "30d",
		"-logs-retention", "14d",
		"-syslog-bind-address", "127.0.0.1",
		"-syslog-udp-port", "0",
		"-syslog-tcp-port", "0",
		"-syslog-service-type", "NodePort",
		"-disable-monitoring",
	}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-archive and -recovery-file are required") {
		t.Fatalf("expected flags to parse cleanly and fail on missing restore inputs, got: %v", err)
	}
}
