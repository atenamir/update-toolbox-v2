package application

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func testBundle(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	file := filepath.Join(repo, "app.txt")
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "old")
	git("tag", "v1.0.0")
	if err := os.WriteFile(file, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "new")
	git("tag", "v1.1.0")
	releases := []patch.Manifest{
		{Version: "1.0.0", PackageVersion: patch.PackageVersion{Baadbaan: "v1.0.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
		{Version: "1.1.0", PackageVersion: patch.PackageVersion{Baadbaan: "v1.1.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
	}
	target := runtimeconfig.Target{OS: "linux", Arch: "amd64", Family: "debian"}
	output := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if err := patch.BuildMultiComponentPackageForTarget(releases, map[string]string{"baadbaan": repo}, output, &target); err != nil {
		t.Fatal(err)
	}
	return output
}

func TestSharedPreflightAllowsMatchingInstalledComponent(t *testing.T) {
	bundle := testBundle(t)
	versionPath := filepath.Join(t.TempDir(), "version.txt")
	if err := os.WriteFile(versionPath, []byte("v1.0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	service := Service{Host: func() runtimeconfig.Host {
		return runtimeconfig.Host{OS: "linux", Arch: "amd64", Family: "debian", Distro: "ubuntu"}
	}}
	result, err := service.Preflight(context.Background(), PreflightRequest{
		BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": versionPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if result.ArtifactSHA256 != patch.CalculateSHA256(data) {
		t.Fatal("preflight digest differs from verified bundle bytes")
	}
	if !result.Allowed || len(result.Components) != 1 || result.Components[0] != "baadbaan" || len(result.Plan.Steps) != 4 {
		t.Fatalf("unexpected result %#v", result)
	}
}

func TestSharedPreflightFailsClosed(t *testing.T) {
	bundle := testBundle(t)
	versionPath := filepath.Join(t.TempDir(), "version.txt")
	if err := os.WriteFile(versionPath, []byte("v1.1.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	service := Service{Host: func() runtimeconfig.Host { return runtimeconfig.Host{OS: "linux", Arch: "amd64", Family: "debian"} }}
	tests := []struct {
		name    string
		request PreflightRequest
		want    string
	}{
		{"installed mismatch", PreflightRequest{BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": versionPath}}, "incompatible installed version"},
		{"missing installed version", PreflightRequest{BundlePath: bundle}, "installed version file required"},
		{"unexpected component", PreflightRequest{BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": versionPath, "docker": versionPath}}, "unexpected version file"},
		{"opaque order", PreflightRequest{BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": versionPath}, VersionSchemes: map[string]string{"baadbaan": "opaque"}}, "invalid package transition"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.Preflight(context.Background(), tc.request)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
	wrongHost := Service{Host: func() runtimeconfig.Host {
		return runtimeconfig.Host{OS: "linux", Arch: "amd64", Family: "rhel", Distro: "rocky"}
	}}
	if _, err := wrongHost.Preflight(context.Background(), PreflightRequest{BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": versionPath}}); err == nil {
		t.Fatal("expected wrong Linux family rejection")
	}
}
