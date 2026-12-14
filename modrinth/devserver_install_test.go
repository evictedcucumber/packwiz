package modrinth

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
)

func TestTheInstallerIsCheckedAgainstTheSHA256MavenPublishes(t *testing.T) {
	httpmock.Activate(t)
	const url = "https://example.invalid/installer.jar"
	dest := filepath.Join(t.TempDir(), "installer.jar")

	serveInstaller(url, "the installer")
	if err := downloadInstaller(url, dest); err != nil {
		t.Fatalf("downloadInstaller() returned error: %v", err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "the installer" {
		t.Errorf("the installer is %q", got)
	}

	// The checksum may be followed by the file's name, and be in capitals
	sum := sha256.Sum256([]byte("the installer"))
	httpmock.RegisterResponder("GET", url+".sha256", httpmock.NewStringResponder(200, strings.ToUpper(hex.EncodeToString(sum[:]))+"  installer.jar\n"))
	if err := downloadInstaller(url, dest); err != nil {
		t.Errorf("downloadInstaller() with a checksum in another form returned error: %v", err)
	}
}

func TestAnInstallerThatIsNotWhatMavenSaysItIsIsRefused(t *testing.T) {
	httpmock.Activate(t)
	const url = "https://example.invalid/installer.jar"
	dest := filepath.Join(t.TempDir(), "installer.jar")
	serveInstaller(url, "the installer")
	httpmock.RegisterResponder("GET", url, httpmock.NewStringResponder(200, "something else"))

	err := downloadInstaller(url, dest)
	if err == nil || !strings.Contains(err.Error(), ".sha256") {
		t.Errorf("downloadInstaller() = %v, want an error that the checksum isn't it", err)
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the installer that didn't match was kept: %v", statErr)
	}
}

func TestTheInstallerFallsBackToTheSHA1AndFailsWithoutAnyChecksum(t *testing.T) {
	httpmock.Activate(t)
	const url = "https://example.invalid/installer.jar"
	dest := filepath.Join(t.TempDir(), "installer.jar")
	httpmock.RegisterResponder("GET", url, httpmock.NewStringResponder(200, "the installer"))
	httpmock.RegisterResponder("GET", url+".sha256", httpmock.NewStringResponder(404, "not found"))
	httpmock.RegisterResponder("GET", url+".sha1", httpmock.NewStringResponder(404, "not found"))

	err := downloadInstaller(url, dest)
	if err == nil || !strings.Contains(err.Error(), "no checksum") {
		t.Errorf("downloadInstaller() with no checksum = %v, want an error that there is none", err)
	}

	sum := sha1.Sum([]byte("the installer"))
	httpmock.RegisterResponder("GET", url+".sha1", httpmock.NewStringResponder(200, hex.EncodeToString(sum[:])))
	if err := downloadInstaller(url, dest); err != nil {
		t.Errorf("downloadInstaller() with a SHA-1 returned error: %v", err)
	}

	httpmock.RegisterResponder("GET", url+".sha1", httpmock.NewStringResponder(200, "not a checksum"))
	if err := downloadInstaller(url, dest); err == nil {
		t.Error("downloadInstaller() with a checksum that is not hex returned no error")
	}
}

func TestTheInstallerIsNotTrustedWhenItsDownloadFails(t *testing.T) {
	httpmock.Activate(t)
	const url = "https://example.invalid/installer.jar"
	serveInstaller(url, "the installer")
	httpmock.RegisterResponder("GET", url, httpmock.NewStringResponder(500, "oops"))
	if err := downloadInstaller(url, filepath.Join(t.TempDir(), "installer.jar")); err == nil {
		t.Error("downloadInstaller() of an error page returned no error")
	}
}

func TestACachedStarterJarThatIsNotTheReleaseIsDownloadedAgain(t *testing.T) {
	bisectFixture(t)
	jar, err := cachedStarterJar()
	if err != nil {
		t.Fatalf("cachedStarterJar() returned error: %v", err)
	}
	if err := os.WriteFile(jar, []byte("planted"), 0o644); err != nil {
		t.Fatalf("WriteFile() returned error: %v", err)
	}
	if _, err := cachedStarterJar(); err != nil {
		t.Fatalf("cachedStarterJar() returned error: %v", err)
	}
	if got, _ := os.ReadFile(jar); string(got) != starterJar {
		t.Errorf("the cached jar is %q, want the release", got)
	}
	if n := starterDownloads(); n != 2 {
		t.Errorf("the starter jar was downloaded %d times, want twice (the planted one wasn't used)", n)
	}
}
