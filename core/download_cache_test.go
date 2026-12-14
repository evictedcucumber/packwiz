package core

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/spf13/viper"
)

func TestRemoveInvalidCacheHashes(t *testing.T) {
	good1 := strings.Repeat("a", 64)
	good2 := strings.Repeat("0", 64)
	list := []string{good1, "", "../../etc/passwd", strings.Repeat("A", 64), "ab", good2}
	got, indices := removeInvalidCacheHashes(list)
	if len(got) != 2 || got[0] != good1 || got[1] != good2 {
		t.Fatalf("list = %v, want only the two valid hashes", got)
	}
	if want := []int{1, 2, 3, 4}; fmt.Sprint(indices) != fmt.Sprint(want) {
		t.Fatalf("indices = %v, want %v", indices, want)
	}
}

func TestGetHandleFromHashRejectsEmptyHash(t *testing.T) {
	c := CacheIndex{Hashes: map[string][]string{"sha256": {strings.Repeat("a", 64)}, "md5": {""}}}
	if h := c.GetHandleFromHash("md5", ""); h != nil {
		t.Error("an empty hash must not match the padding of a format's list")
	}
	if _, err := c.GetHandleFromHashForce("md5", ""); err == nil {
		t.Error("GetHandleFromHashForce with an empty hash: want an error")
	}
}

func TestHashesAreLowerCased(t *testing.T) {
	h := strings.Repeat("ab", 32)
	c := CacheIndex{Hashes: map[string][]string{"sha256": {h}}}
	if c.GetHandleFromHash("sha256", strings.ToUpper(h)) == nil {
		t.Error("an upper-case hash should find the entry")
	}
	_, hashes := getHashListsForDownload(nil, "sha1", "ABCDEF")
	if hashes["sha1"] != "abcdef" {
		t.Errorf("hash kept as %q, want lower-case", hashes["sha1"])
	}
	handle, _ := c.NewHandleFromHashes(map[string]string{"sha256": strings.Repeat("CD", 32)})
	if handle.Hashes["sha256"] != strings.Repeat("cd", 32) {
		t.Errorf("new handle's hash = %q, want lower-case", handle.Hashes["sha256"])
	}
}

func TestCreateDownloadSessionDropsUnsafeCacheEntries(t *testing.T) {
	cacheDir := t.TempDir()
	viper.Set("cache.directory", cacheDir)
	t.Cleanup(func() { viper.Set("cache.directory", "") })
	good := writeCacheFile(t, cacheDir, []byte("x"))
	index := fmt.Sprintf(`{"Version":2,"Hashes":{"sha256":[%q,"../../x","ab"],"md5":["m0","m1","m2"]}}`, good)
	if err := os.WriteFile(filepath.Join(cacheDir, "index.json"), []byte(index), 0644); err != nil {
		t.Fatal(err)
	}
	s, err := CreateDownloadSession(nil, []string{"sha256"})
	if err != nil {
		t.Fatalf("CreateDownloadSession() returned error: %v", err)
	}
	ci := s.(*downloadSessionInternal).cacheIndex
	if len(ci.Hashes["sha256"]) != 1 || len(ci.Hashes["md5"]) != 1 || ci.Hashes["md5"][0] != "m0" {
		t.Errorf("index = %v, want only the valid entry, with md5 following", ci.Hashes)
	}
}

func TestSaveIndexLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	d := &downloadSessionInternal{cacheFolder: dir, cacheIndex: CacheIndex{Version: cacheLatestVersion, Hashes: map[string][]string{}}}
	if err := d.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "index.json" {
		t.Errorf("folder holds %v, want only index.json", entries)
	}
}

func TestRehashFile(t *testing.T) {
	cacheDir := t.TempDir()
	h := writeCacheFile(t, cacheDir, []byte("content"))
	c := CacheIndex{cachePath: cacheDir}
	if _, err := c.rehashFile(h, "md5"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.rehashFile("../x", "md5"); err == nil {
		t.Error("an unsafe cache hash must be rejected")
	}
}

func TestMoveImportFilesSkipsSymlinks(t *testing.T) {
	cachePath := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(outside, []byte("private"), 0644); err != nil {
		t.Fatal(err)
	}
	importDir := filepath.Join(cachePath, DownloadCacheImportFolder)
	if err := os.MkdirAll(importDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(importDir, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	idx := &CacheIndex{cachePath: cachePath, Hashes: map[string][]string{cacheHashFormat: {}}}
	if err := idx.MoveImportFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("the file behind the link was touched: %v", err)
	}
	if len(idx.Hashes[cacheHashFormat]) != 0 {
		t.Error("a symlink was imported")
	}
}

func TestCreateFromTempKeepsFileOnFailure(t *testing.T) {
	cachePath := t.TempDir()
	// A file where the folder should be makes the move fail
	hash := hashOf(t, "sha256", []byte("x"))
	if err := os.WriteFile(filepath.Join(cachePath, hash[:2]), nil, 0644); err != nil {
		t.Fatal(err)
	}
	c := CacheIndex{cachePath: cachePath}
	handle := &CacheIndexHandle{index: &c, Hashes: map[string]string{"sha256": hash}}
	temp, _ := os.CreateTemp(t.TempDir(), "import")
	if _, err := handle.CreateFromTemp(temp); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(temp.Name()); err != nil {
		t.Errorf("CreateFromTemp deleted a file it doesn't own: %v", err)
	}
}

func TestStartDownloadsDoesNotBlockWithoutConsumer(t *testing.T) {
	d := &downloadSessionInternal{foundManualDownloads: make([]CompletedDownload, 20)}
	ch := d.StartDownloads()
	deadline := time.After(5 * time.Second)
	for len(ch) < 20 {
		select {
		case <-deadline:
			t.Fatal("the producer is blocked on a consumer that isn't reading")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestGetOKWithUARejectsBadStatus(t *testing.T) {
	httpmock.Activate(t)
	httpmock.RegisterResponder("GET", "https://example.com/bad", httpmock.NewStringResponder(500, "no"))
	if _, err := GetOKWithUA("https://example.com/bad", "text/plain"); err == nil {
		t.Error("a 500 must be an error")
	}
}

func TestHTTPClientHasItsOwnTransportWithTimeouts(t *testing.T) {
	tr, ok := HTTPClient.Transport.(transport).own.(*http.Transport)
	if !ok || tr == http.DefaultTransport.(*http.Transport) {
		t.Fatal("HTTPClient needs a transport of its own")
	}
	if HTTPClient.Timeout != 0 || tr.DialContext == nil || tr.TLSHandshakeTimeout == 0 || tr.ResponseHeaderTimeout == 0 {
		t.Error("HTTPClient needs handshake and header timeouts but no overall timeout")
	}
	if def := http.DefaultTransport.(*http.Transport); def.ResponseHeaderTimeout != 0 {
		t.Error("http.DefaultTransport must be left as it was")
	}
}

func TestGetWithUAFailsABodyThatStalls(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("start"))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	old := bodyIdleTimeout
	bodyIdleTimeout = 100 * time.Millisecond
	t.Cleanup(func() { bodyIdleTimeout = old })

	resp, err := GetOKWithUA(srv.URL, "text/plain")
	if err != nil {
		t.Fatalf("GetOKWithUA() returned error: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if !errors.Is(err, errBodyIdle) || string(data) != "start" {
		t.Errorf("ReadAll() = %q, %v, want %q and errBodyIdle", data, err, "start")
	}
}

func TestGetWithUAReadsABodyThatKeepsArriving(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 5 {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(60 * time.Millisecond)
		}
	}))
	defer srv.Close()

	old := bodyIdleTimeout
	bodyIdleTimeout = 200 * time.Millisecond
	t.Cleanup(func() { bodyIdleTimeout = old })

	resp, err := GetOKWithUA(srv.URL, "text/plain")
	if err != nil {
		t.Fatalf("GetOKWithUA() returned error: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || string(data) != "xxxxx" {
		t.Errorf("ReadAll() = %q, %v, want xxxxx", data, err)
	}
}

func TestSelectPreferredHashPrefersStrongest(t *testing.T) {
	format, _ := selectPreferredHash(map[string]string{"md5": "a", "sha1": "b", "sha512": "c", "murmur2": "d"})
	if format != "sha512" {
		t.Errorf("format = %q, want sha512", format)
	}
}

func TestGetHTTPSWithUARefusesARedirectToHTTP(t *testing.T) {
	httpmock.Activate(t)
	httpmock.RegisterResponder("GET", "https://example.com/start", func(*http.Request) (*http.Response, error) {
		resp := httpmock.NewStringResponse(http.StatusFound, "")
		resp.Header.Set("Location", "http://example.com/plain")
		return resp, nil
	})
	httpmock.RegisterResponder("GET", "http://example.com/plain", httpmock.NewStringResponder(200, "downgraded"))

	if resp, err := GetHTTPSOKWithUA("https://example.com/start", "text/plain"); err == nil {
		_ = resp.Body.Close()
		t.Error("GetHTTPSOKWithUA() followed a redirect to http")
	}
	if resp, err := GetWithUA("https://example.com/start", "text/plain"); err != nil {
		t.Errorf("GetWithUA() returned error: %v", err)
	} else {
		_ = resp.Body.Close()
	}
}

func TestGetHTTPSWithUAFollowsARedirectToHTTPS(t *testing.T) {
	httpmock.Activate(t)
	httpmock.RegisterResponder("GET", "https://example.com/start", func(*http.Request) (*http.Response, error) {
		resp := httpmock.NewStringResponse(http.StatusFound, "")
		resp.Header.Set("Location", "https://cdn.example.com/file")
		return resp, nil
	})
	httpmock.RegisterResponder("GET", "https://cdn.example.com/file", httpmock.NewStringResponder(200, "ok"))

	resp, err := GetHTTPSOKWithUA("https://example.com/start", "text/plain")
	if err != nil {
		t.Fatalf("GetHTTPSOKWithUA() returned error: %v", err)
	}
	defer resp.Body.Close()
	if data, _ := io.ReadAll(resp.Body); string(data) != "ok" {
		t.Errorf("body = %q, want ok", data)
	}
}
