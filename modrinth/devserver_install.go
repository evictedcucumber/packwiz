package modrinth

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// neoForgeMaven is where NeoForge's installers are downloaded from
var neoForgeMaven = "https://maven.neoforged.net/releases/net/neoforged/"

// loaderServer is the server of a mod loader, for a version of Minecraft.
type loaderServer struct {
	// name is what it is called, with its version, as a folder name: "neoforge-21.1.77"
	name string
	// installer is the URL of its installer
	installer string
}

// loaderVersionPattern is what a version of the mod loader may be written as. It ends up in a folder name and in URLs, so it
// can't have a separator or anything else that means more than itself.
var loaderVersionPattern = regexp.MustCompile(`^[0-9A-Za-z.+_-]+$`)

// serverOf is the server of the pack's mod loader. Only NeoForge has one, as it is the only mod loader there is: for
// Minecraft 1.20.1 it is released as "forge", with versions written "1.20.1-47.1.106", where the pack records "47.1.106".
func serverOf(pack core.Pack) (loaderServer, error) {
	version, ok := pack.Versions["neoforge"]
	if !ok || version == "" {
		return loaderServer{}, errors.New("the pack has no mod loader to run a server of: pack.toml has no NeoForge version")
	}
	if !loaderVersionPattern.MatchString(version) || version == "." || version == ".." {
		return loaderServer{}, fmt.Errorf("pack.toml's NeoForge version %q isn't one: it can only have letters, digits and . + _ -", ui.Printable(version))
	}
	mc, err := pack.GetMCVersion()
	if err != nil {
		return loaderServer{}, err
	}
	artifact := "neoforge"
	if mc == "1.20.1" {
		artifact = "forge"
		if !strings.HasPrefix(version, mc+"-") {
			version = mc + "-" + version
		}
	}
	return loaderServer{
		name:      artifact + "-" + version,
		installer: neoForgeMaven + artifact + "/" + url.PathEscape(version) + "/" + artifact + "-" + url.PathEscape(version) + "-installer.jar",
	}, nil
}

// installedMarker is the file in a cached server's folder that says it was installed in full
const installedMarker = ".packwiz-installed"

// installLog is where the installer's output goes, in the cached server's folder
const installLog = "installer.log"

// serverCache is the folder in packwiz's cache that the server of a mod loader is installed in, and whether it has been
// installed in full yet, which is to say whether cachedServer needs java. The folder is always directly inside the
// cache's own, as cachedServer deletes it.
func serverCache(server loaderServer) (dir string, installed bool, err error) {
	cache, err := core.GetPackwizCache()
	if err != nil {
		return "", false, err
	}
	root := filepath.Join(cache, cacheFolder)
	dir = filepath.Join(root, server.name)
	if rel, err := filepath.Rel(root, dir); err != nil || rel != server.name || !filepath.IsLocal(rel) {
		return "", false, fmt.Errorf("%q isn't a name that a server can be kept in the cache under", ui.Printable(server.name))
	}
	_, statErr := os.Stat(filepath.Join(dir, installedMarker))
	return dir, statErr == nil, nil
}

// cacheFolder is the folder in packwiz's cache that servers, and the jar that starts them, are kept in
const cacheFolder = "dev-server"

// cachedServer returns the cached server's folder, installing it with java first if needed.
func cachedServer(server loaderServer, java string) (string, error) {
	dir, installed, err := serverCache(server)
	if err != nil {
		return "", err
	}
	if installed {
		return dir, nil
	}
	path, err := exec.LookPath(java)
	if err != nil {
		return "", fmt.Errorf("java is needed to install the %s server (only the first time): install Java, or say where it is with --java: %w", server.name, err)
	}
	// The installer is run in the cache, so a relative path would be looked for there
	if java, err = filepath.Abs(path); err != nil {
		return "", err
	}

	// Anything there is what an installer that didn't finish left
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	notice.Mutedf("Installing the %s server (only the first time)...", server.name)
	installer := filepath.Join(dir, "installer.jar")
	if err := downloadInstaller(server.installer, installer); err != nil {
		return "", fmt.Errorf("failed to download the installer of %s: %w", server.name, err)
	}
	log, err := os.Create(filepath.Join(dir, installLog))
	if err != nil {
		return "", err
	}
	install := exec.Command(java, "-jar", "installer.jar", "--installServer", ".")
	install.Dir = dir
	install.Stdout, install.Stderr = log, log
	err = install.Run()
	_ = log.Close()
	if err != nil {
		return "", fmt.Errorf("the installer of %s failed (%v): %s says why", server.name, err, filepath.Join(dir, installLog))
	}
	if err := os.WriteFile(filepath.Join(dir, installedMarker), nil, 0o644); err != nil {
		return "", err
	}
	return dir, nil
}

// checksumKinds are the checksums that Maven publishes beside a file, as the file's URL and the extension, strongest
// first, with how many hex digits each is.
var checksumKinds = []struct {
	extension string
	digits    int
	new       func() hash.Hash
}{
	{".sha256", 64, sha256.New},
	{".sha1", 40, sha1.New},
}

// downloadInstaller downloads the installer to dest and checks it against the checksum that Maven publishes beside it
// (its SHA-256, or SHA-1 where there is no SHA-256), which it fails without. The checksum comes from the same server, so
// it finds a download that is damaged or cut short, not a server that is itself not to be trusted.
func downloadInstaller(installerURL, dest string) error {
	for _, kind := range checksumKinds {
		want, found, err := fetchChecksum(installerURL+kind.extension, kind.digits)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		h := kind.new()
		if err := download(installerURL, dest, h); err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			_ = os.Remove(dest)
			return fmt.Errorf("%s isn't what Maven's %s says it is: it is %s, not %s", installerURL, kind.extension, got, want)
		}
		return nil
	}
	return fmt.Errorf("%s has no checksum beside it (.sha256 or .sha1) to check it against", installerURL)
}

// fetchChecksum reads the checksum file at checksumURL: the hex digits, which may be followed by the file's name. found
// is false if there is no such file.
func fetchChecksum(checksumURL string, digits int) (sum string, found bool, err error) {
	resp, err := core.GetHTTPSWithUA(checksumURL, "text/plain")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return "", false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", false, fmt.Errorf("%s: %s", checksumURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return "", false, err
	}
	fields := strings.Fields(string(body))
	if len(fields) == 0 {
		return "", false, fmt.Errorf("%s is empty", checksumURL)
	}
	sum = strings.ToLower(fields[0])
	if raw, err := hex.DecodeString(sum); err != nil || len(raw)*2 != digits {
		return "", false, fmt.Errorf("%s isn't a checksum of %d digits", checksumURL, digits)
	}
	return sum, true, nil
}

// download saves what is at downloadURL as dest, feeding it to h too if there is one. It fails unless the status is 2xx.
func download(downloadURL, dest string, h hash.Hash) error {
	resp, err := core.GetHTTPSOKWithUA(downloadURL, "application/octet-stream")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	var w io.Writer = out
	if h != nil {
		w = io.MultiWriter(out, h)
	}
	if _, err = io.Copy(w, resp.Body); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// notInstalled are the files of a cached server's folder that are packwiz's or the installer's, not the server's
var notInstalled = map[string]bool{installedMarker: true, installLog: true, "installer.jar": true, "installer.jar.log": true}

// installedFiles are the files of the server installed in dir, by their paths relative to it with forward slashes
func installedFiles(dir string) (map[string]bool, error) {
	files := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !notInstalled[rel] {
			files[rel] = true
		}
		return nil
	})
	return files, err
}

// copyFile copies src to dest, creating dest's folder.
func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// serverArgsFile is the file of arguments that the installer wrote for starting the server installed in dir, for java to
// read (as @file), relative to dir: the one for this operating system, which is the same for every version of NeoForge
// but for where it is
func serverArgsFile(dir string) (string, error) {
	name := "unix_args.txt"
	if runtime.GOOS == "windows" {
		name = "win_args.txt"
	}
	matches, err := filepath.Glob(filepath.Join(dir, "libraries", "net", "neoforged", "*", "*", name))
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("the server's %s isn't where the installer puts it (found %d)", name, len(matches))
	}
	return filepath.Rel(dir, matches[0])
}

// serverCommand is the command that starts the server installed in dir, as the installer's run script does, but with java
// rather than whatever is on the PATH, and without its graphical console
func serverCommand(java, dir string) (*exec.Cmd, error) {
	args, err := serverArgsFile(dir)
	if err != nil {
		return nil, err
	}
	var command []string
	if _, err := os.Stat(filepath.Join(dir, "user_jvm_args.txt")); err == nil {
		command = append(command, "@user_jvm_args.txt")
	}
	command = append(command, "@"+filepath.ToSlash(args), "nogui")
	cmd := exec.Command(java, command...)
	cmd.Dir = dir
	return cmd, nil
}
