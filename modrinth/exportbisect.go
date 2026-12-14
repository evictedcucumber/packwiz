package modrinth

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/evictedcucumber/packwiz/cmdshared"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
)

// serverStarterVersion is the release of NeoForge's Server Starter Jar (https://github.com/neoforged/ServerStarterJar)
// that a Bisect pack has as server.jar.
const serverStarterVersion = "0.1.35"

// serverStarterURL is where the Server Starter Jar is downloaded from
var serverStarterURL = "https://github.com/neoforged/ServerStarterJar/releases/download/" + serverStarterVersion + "/server.jar"

// serverStarterSHA256 is the SHA-256 that the downloaded jar must have.
var serverStarterSHA256 = "d019d815868d451e57bdb965174b8443ec361336e84e9c41abc41a6c627bacd1"

// bisectJar is the jar in the Bisect pack that Bisect Hosting runs, as "java -jar server.jar"
const bisectJar = "server.jar"

// BisectPackName is the file the Bisect Hosting pack of a pack is written to unless told another, in the current
// directory.
func BisectPackName(pack core.Pack) string {
	return pack.GetPackName() + core.BisectPackSuffix
}

// BisectJava is the version of Java that Bisect Hosting's panel is to be set to for a version of Minecraft, and whether
// it is known: 17 for 1.18 to 1.20.4, 21 for 1.20.5 to 1.21.x and 25 from 26.1 on.
func BisectJava(minecraft string) (version int, ok bool) {
	var parts []int
	for _, part := range strings.Split(minecraft, ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0, false
		}
		parts = append(parts, n)
	}
	for len(parts) < 3 {
		parts = append(parts, 0)
	}
	major, minor, patch := parts[0], parts[1], parts[2]
	switch {
	case major > 26, major == 26 && minor >= 1:
		return 25, true
	case major >= 26:
		return 0, false
	case major != 1:
		return 0, false
	case minor > 20, minor == 20 && patch >= 5:
		return 21, true
	case minor >= 18:
		return 17, true
	}
	return 0, false
}

// bisectInstructions is what to do with the Bisect pack once it is written, as a line of plain text
func bisectInstructions(pack core.Pack, fileName string) string {
	java := "the version of Java that the pack's version of Minecraft needs"
	if mc, err := pack.GetMCVersion(); err == nil {
		if v, ok := BisectJava(mc); ok {
			java = "Java " + strconv.Itoa(v)
		}
	}
	return fmt.Sprintf("On Bisect Hosting: install \"Custom JAR\", upload %s and Unarchive it in the server's root folder, and set the Java version to %s on the Home tab", filepath.Base(fileName), java)
}

// cachedStarterJar is the Server Starter Jar in packwiz's cache, downloaded on first use. A jar in the cache is only used
// if it is still the release it should be, each time, as it goes in every pack.
func cachedStarterJar() (string, error) {
	cache, err := core.GetPackwizCache()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, cacheFolder)
	jar := filepath.Join(dir, "server-starter-"+serverStarterVersion+".jar")
	if sum, err := fileSHA256(jar); err == nil && sum == serverStarterSHA256 {
		return jar, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	notice.Mutedf("Downloading the Server Starter Jar %s (only the first time)...", serverStarterVersion)
	part, err := os.CreateTemp(dir, "server-starter-*.part")
	if err != nil {
		return "", err
	}
	partName := part.Name()
	_ = part.Close()
	defer func() { _ = os.Remove(partName) }()
	h := sha256.New()
	if err := download(serverStarterURL, partName, h); err != nil {
		return "", fmt.Errorf("failed to download the Server Starter Jar: %w", err)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != serverStarterSHA256 {
		return "", fmt.Errorf("the Server Starter Jar downloaded from %s isn't the release it should be: its SHA-256 is %s, not %s", serverStarterURL, sum, serverStarterSHA256)
	}
	if err := os.Rename(partName, jar); err != nil {
		return "", err
	}
	return jar, nil
}

// fileSHA256 is the SHA-256 of a file, in hex
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// bisectArchive is a zip that a Bisect pack is put in. Each path is in it once, whichever is added first having it, and a
// script is added as one that is to be run.
type bisectArchive struct {
	zip  *cmdshared.ZipArchive
	have map[string]bool
}

func newBisectArchive(w *zip.Writer) *bisectArchive {
	return &bisectArchive{zip: cmdshared.NewZipArchive(w), have: map[string]bool{}}
}

// Add puts the file in the archive, unless there is one of that path already, which is left as it is.
func (b *bisectArchive) Add(name string, content io.Reader) error {
	if b.have[name] {
		return nil
	}
	b.have[name] = true
	if strings.HasSuffix(name, ".sh") {
		return b.zip.AddMode(name, content, 0o755)
	}
	return b.zip.Add(name, content)
}

// addInstalled adds the Server Starter Jar and the installed server's files, in path order. Paths already in the archive
// (the pack's) win.
func (b *bisectArchive) addInstalled(dir, starter string) error {
	if err := cmdshared.AddFile(b, starter, bisectJar); err != nil {
		return err
	}
	installed, err := installedFiles(dir)
	if err != nil {
		return fmt.Errorf("Error reading the installed server: %v", err)
	}
	for _, p := range slices.Sorted(maps.Keys(installed)) {
		if err := cmdshared.AddFile(b, filepath.Join(dir, filepath.FromSlash(p)), p); err != nil {
			return err
		}
	}
	return nil
}

// exportBisectPack writes the Bisect Hosting pack as a zip: the server pack (see writeServerPack), the loader's installed
// server and the Server Starter Jar as server.jar, all at the top level. The server is installed and cached on first use,
// which needs java.
func exportBisectPack(pack core.Pack, index *core.Index, mods []*core.Mod, options ExportOptions, hooks exportHooks) (result *ExportResult, err error) {
	// Everything that can fail before there is a file is found first, so that a pack that can't be made leaves nothing
	server, err := serverOf(pack)
	if err != nil {
		return nil, err
	}
	java := options.Java
	if java == "" {
		java = "java"
	}
	installDir, err := cachedServer(server, java)
	if err != nil {
		return nil, err
	}
	starter, err := cachedStarterJar()
	if err != nil {
		return nil, err
	}

	fileName := options.Output
	if fileName == "" {
		fileName = BisectPackName(pack)
	}
	out, err := createOutput(fileName)
	if err != nil {
		return nil, err
	}
	exp := zip.NewWriter(out)
	// What is half written isn't a pack, so it isn't left behind to be mistaken for one, nor replaces a good one
	defer func() {
		if err != nil {
			out.discard()
		}
	}()

	archive := newBisectArchive(exp)
	files, err := writeServerPack(pack, index, mods, archive, hooks)
	if err != nil {
		return nil, err
	}
	if err = archive.addInstalled(installDir, starter); err != nil {
		return nil, err
	}
	if err = exp.Close(); err != nil {
		return nil, errors.New("Error writing export file: " + err.Error())
	}
	if err = out.commit(); err != nil {
		return nil, err
	}
	return &ExportResult{Path: fileName, Server: true, Bisect: true, Instructions: bisectInstructions(pack, fileName), Files: files}, nil
}
