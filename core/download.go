package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"slices"
)

// maxConcurrentDownloads bounds how many files are downloaded and hashed at once.
const maxConcurrentDownloads = 8

const UserAgent = "packwiz/packwiz"

// MaxMetadataSize caps how much of a response is read when it is metadata (a Maven listing, a version manifest)
// rather than a file to download.
const MaxMetadataSize = 32 << 20

// HTTPClient is the client for all of packwiz's requests. Its transport is a copy of http.DefaultTransport with
// timeouts for connecting, for the TLS handshake and for the server to start answering, so the global one is left to
// other libraries. While http.DefaultTransport has been replaced, as tests do with httpmock, requests go through that
// instead. There is no timeout for the whole request (Client.Timeout), as a mod can be large and its download slow;
// GetWithUA fails a body that stalls (bodyIdleTimeout).
var HTTPClient = &http.Client{Transport: newTransport()}

// httpsOnlyClient is HTTPClient that follows a redirect only to an https URL, for what is checked against a pinned
// or published checksum, where a downgrade would let anyone on the way change the file and its checksum alike.
var httpsOnlyClient = &http.Client{
	Transport: HTTPClient.Transport,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing to follow a redirect to %s, which isn't https", req.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	},
}

// bodyIdleTimeout is how long reading a response body may block before the request fails.
var bodyIdleTimeout = 60 * time.Second

var errBodyIdle = errors.New("the server stopped sending data")

// transport sends requests through own, unless http.DefaultTransport is no longer stock.
type transport struct{ own, stock http.RoundTripper }

func newTransport() transport {
	stock := http.DefaultTransport
	t, ok := stock.(*http.Transport)
	if !ok {
		return transport{own: stock, stock: stock}
	}
	t = t.Clone()
	t.DialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 30 * time.Second
	t.ResponseHeaderTimeout = 60 * time.Second
	return transport{own: t, stock: stock}
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if http.DefaultTransport != t.stock {
		return http.DefaultTransport.RoundTrip(req)
	}
	return t.own.RoundTrip(req)
}

// idleBody cancels its request when a Read blocks for longer than bodyIdleTimeout.
type idleBody struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.timer.Reset(bodyIdleTimeout)
	n, err := b.ReadCloser.Read(p)
	b.timer.Stop()
	if err != nil && err != io.EOF {
		if cause := context.Cause(b.ctx); cause != nil {
			err = cause
		}
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	b.cancel(nil)
	return b.ReadCloser.Close()
}

// GetWithUA makes a GET request with packwiz's User-Agent and the given Accept header. The status is not checked.
// Closing the body ends the request.
func GetWithUA(url string, accept string) (resp *http.Response, err error) {
	return getWithUA(HTTPClient, url, accept)
}

// GetHTTPSWithUA is GetWithUA, but a redirect to anything other than https fails.
func GetHTTPSWithUA(url string, accept string) (resp *http.Response, err error) {
	return getWithUA(httpsOnlyClient, url, accept)
}

func getWithUA(client *http.Client, url string, accept string) (resp *http.Response, err error) {
	ctx, cancel := context.WithCancelCause(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		cancel(nil)
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", accept)
	resp, err = client.Do(req)
	if err != nil {
		cancel(nil)
		return nil, err
	}
	timer := time.AfterFunc(time.Hour, func() { cancel(errBodyIdle) })
	timer.Stop()
	resp.Body = &idleBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, timer: timer}
	return resp, nil
}

// GetOKWithUA is GetWithUA that fails, closing the body, unless the status is 2xx.
func GetOKWithUA(url string, accept string) (*http.Response, error) {
	resp, err := GetWithUA(url, accept)
	return requireOK(url, resp, err)
}

// GetHTTPSOKWithUA is GetOKWithUA, but a redirect to anything other than https fails.
func GetHTTPSOKWithUA(url string, accept string) (*http.Response, error) {
	resp, err := GetHTTPSWithUA(url, accept)
	return requireOK(url, resp, err)
}

func requireOK(url string, resp *http.Response, err error) (*http.Response, error) {
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("failed to get %s: invalid status code %v", url, resp.StatusCode)
	}
	return resp, nil
}

const DownloadCacheImportFolder = "import"

type DownloadSession interface {
	GetManualDownloads() []ManualDownload
	StartDownloads() chan CompletedDownload
	SaveIndex() error
}

type CompletedDownload struct {
	// File is only populated when the download is successful; points to the opened cache file
	File *os.File
	Mod  *Mod
	// Hashes is only populated when the download is successful; contains all stored hashes of the file
	Hashes map[string]string
	// Error indicates if/why downloading this file failed
	Error error
	// Warnings indicates messages to show to the user regarding this file (download was successful, but had a problem)
	Warnings []error
}

type downloadSessionInternal struct {
	cacheIndex           CacheIndex
	cacheMutex           sync.Mutex
	cacheFolder          string
	hashesToObtain       []string
	manualDownloads      []ManualDownload
	downloadTasks        []downloadTask
	foundManualDownloads []CompletedDownload
}

type downloadTask struct {
	metaDownloaderData MetaDownloaderData
	mod                *Mod
	url                string
	hashFormat         string
	hash               string
}

func (d *downloadSessionInternal) GetManualDownloads() []ManualDownload {
	return d.manualDownloads
}

func (d *downloadSessionInternal) StartDownloads() chan CompletedDownload {
	// Buffered for every result, so the workers finish even if the consumer stops reading early
	downloads := make(chan CompletedDownload, len(d.foundManualDownloads)+len(d.downloadTasks))
	go func() {
		for _, found := range d.foundManualDownloads {
			downloads <- found
		}

		workers := maxConcurrentDownloads
		if workers > len(d.downloadTasks) {
			workers = len(d.downloadTasks)
		}

		tasks := make(chan downloadTask)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for task := range tasks {
					downloads <- d.runDownloadTask(task)
				}
			}()
		}

		for _, task := range d.downloadTasks {
			tasks <- task
		}
		close(tasks)

		wg.Wait()
		close(downloads)
	}()
	return downloads
}

// runDownloadTask reuses the cached file or downloads a new one. Safe to call concurrently.
func (d *downloadSessionInternal) runDownloadTask(task downloadTask) CompletedDownload {
	warnings := make([]error, 0)

	d.cacheMutex.Lock()
	cacheHandle := d.cacheIndex.GetHandleFromHash(task.hashFormat, task.hash)
	d.cacheMutex.Unlock()

	if cacheHandle != nil {
		download, err := reuseExistingFile(cacheHandle, d.hashesToObtain, task.mod, &d.cacheMutex)
		if err != nil {
			d.cacheMutex.Lock()
			cacheHandle.Remove()
			d.cacheMutex.Unlock()
			warnings = append(warnings, fmt.Errorf("redownloading cached file: %w", err))
		} else {
			return download
		}
	}

	download, err := downloadNewFile(&task, d.cacheFolder, d.hashesToObtain, &d.cacheIndex, &d.cacheMutex)
	if err != nil {
		return CompletedDownload{
			Error: err,
			Mod:   task.mod,
		}
	}
	download.Warnings = warnings
	return download
}

func (d *downloadSessionInternal) SaveIndex() error {
	data, err := json.Marshal(d.cacheIndex)
	if err != nil {
		return fmt.Errorf("failed to serialise index: %w", err)
	}
	err = WriteFileAtomic(filepath.Join(d.cacheFolder, "index.json"), data)
	if err != nil {
		return fmt.Errorf("failed to write index: %w", err)
	}
	return nil
}

func reuseExistingFile(cacheHandle *CacheIndexHandle, hashesToObtain []string, mod *Mod, cacheMutex *sync.Mutex) (CompletedDownload, error) {
	file, err := cacheHandle.Open()
	if err == nil {
		// The cache is trusted without rehashing, so a file that was left empty or cut short (an interrupted write,
		// a cache folder that was tampered with) would be exported as it is; its size is the cheap thing to check
		if err = checkCachedSize(file, cacheHandle.Hashes); err != nil {
			_ = file.Close()
			return CompletedDownload{}, fmt.Errorf("cached file %s is damaged: %w", cacheHandle.Path(), err)
		}
		remainingHashes := cacheHandle.GetRemainingHashes(hashesToObtain)
		var warnings []error
		if len(remainingHashes) > 0 {
			err = teeHashes(remainingHashes, cacheHandle.Hashes, io.Discard, file)
			if err != nil {
				_ = file.Close()
				return CompletedDownload{}, fmt.Errorf("failed to read hashes of file %s from cache: %w", cacheHandle.Path(), err)
			}
			_, err := file.Seek(0, 0)
			if err != nil {
				_ = file.Close()
				return CompletedDownload{}, fmt.Errorf("failed to seek file %s in cache: %w", cacheHandle.Path(), err)
			}
			// Writes back into the shared CacheIndex, so needs the lock
			cacheMutex.Lock()
			warnings = cacheHandle.UpdateIndex()
			cacheMutex.Unlock()
		}

		return CompletedDownload{
			File:     file,
			Mod:      mod,
			Hashes:   cacheHandle.Hashes,
			Warnings: warnings,
		}, nil
	} else {
		return CompletedDownload{}, fmt.Errorf("failed to read file %s from cache: %w", cacheHandle.Path(), err)
	}
}

// discardTempFile closes and removes an abandoned download temp file. Every path
// that doesn't hand the file to CreateFromTemp must call it, or the file stays in <cache>/temp/.
func discardTempFile(tempFile *os.File) {
	_ = tempFile.Close()
	_ = os.Remove(tempFile.Name())
}

func downloadNewFile(task *downloadTask, cacheFolder string, hashesToObtain []string, index *CacheIndex, cacheMutex *sync.Mutex) (CompletedDownload, error) {
	tempFile, err := os.CreateTemp(filepath.Join(cacheFolder, "temp"), "download-tmp")
	if err != nil {
		return CompletedDownload{}, fmt.Errorf("failed to create temporary file for download: %w", err)
	}

	hashesToObtain, hashes := getHashListsForDownload(hashesToObtain, task.hashFormat, task.hash)
	var data io.ReadCloser
	if task.url != "" {
		resp, err := GetOKWithUA(task.url, "application/octet-stream")
		if err != nil {
			discardTempFile(tempFile)
			return CompletedDownload{}, fmt.Errorf("failed to download %s: %w", task.url, err)
		}
		data = resp.Body
	} else {
		data, err = task.metaDownloaderData.DownloadFile()
		if err != nil {
			discardTempFile(tempFile)
			return CompletedDownload{}, err
		}
	}

	err = teeHashes(hashesToObtain, hashes, tempFile, data)
	_ = data.Close()
	if err != nil {
		discardTempFile(tempFile)
		return CompletedDownload{}, fmt.Errorf("failed to download: %w", err)
	}

	// Both touch the shared CacheIndex, so they must happen under one lock:
	// otherwise two downloads of identical content could both decide they are new.
	cacheMutex.Lock()
	cacheHandle, _ := index.NewHandleFromHashes(hashes)
	warnings := cacheHandle.UpdateIndex()
	cacheMutex.Unlock()

	// Always move our own temp copy into the cache, even if the hash is already
	// indexed: the owning goroutine may not have renamed its file yet. Renaming
	// identical content is safe, as os.Rename atomically replaces the destination.
	file, err := cacheHandle.CreateFromTemp(tempFile)
	if err != nil {
		discardTempFile(tempFile)
		return CompletedDownload{}, fmt.Errorf("failed to move file %s to cache: %w", cacheHandle.Path(), err)
	}

	return CompletedDownload{
		File:     file,
		Mod:      task.mod,
		Hashes:   hashes,
		Warnings: warnings,
	}, nil
}

func selectPreferredHash(hashes map[string]string) (currHashFormat string, currHash string) {
	for _, hashFormat := range hashStrengthOrder {
		if hash, ok := hashes[hashFormat]; ok {
			return hashFormat, hash
		}
	}
	return
}

// getHashListsForDownload returns hashesToObtain (copied) with cacheHashFormat added
// and validateHashFormat removed, plus a hashes map holding only the validate hash.
func getHashListsForDownload(hashesToObtain []string, validateHashFormat string, validateHash string) ([]string, map[string]string) {
	hashes := make(map[string]string)
	hashes[validateHashFormat] = strings.ToLower(validateHash)

	var cl []string
	if cacheHashFormat != validateHashFormat {
		cl = append(cl, cacheHashFormat)
	}
	for _, v := range hashesToObtain {
		if v != validateHashFormat && v != cacheHashFormat {
			cl = append(cl, v)
		}
	}
	return cl, hashes
}

func teeHashes(hashesToObtain []string, hashes map[string]string,
	dst io.Writer, src io.Reader) error {
	// Select the best hash from the hashes map to validate against
	validateHashFormat, validateHash := selectPreferredHash(hashes)
	if validateHashFormat == "" {
		return errors.New("failed to find preferred hash for file")
	}

	mainHasher, err := GetHashImpl(validateHashFormat)
	if err != nil {
		return fmt.Errorf("failed to get hash format %s", validateHashFormat)
	}
	hashers := make(map[string]HashStringer, len(hashesToObtain))
	allWriters := make([]io.Writer, len(hashesToObtain))
	for i, v := range hashesToObtain {
		hashers[v], err = GetHashImpl(v)
		if err != nil {
			return fmt.Errorf("failed to get hash format %s", v)
		}
		allWriters[i] = hashers[v]
	}
	allWriters = append(allWriters, mainHasher, dst)

	w := io.MultiWriter(allWriters...)
	_, err = io.Copy(w, src)
	if err != nil {
		return fmt.Errorf("failed to read file: %w", err)
	}

	calculatedHash := mainHasher.HashToString(mainHasher.Sum(nil))

	// Check if the hash of the downloaded file matches the expected hash
	if !strings.EqualFold(calculatedHash, validateHash) {
		return fmt.Errorf(
			"%s hash of downloaded file does not match with expected hash!\n download hash: %s\n expected hash: %s\n",
			validateHashFormat, calculatedHash, validateHash)
	}

	for hashFormat, v := range hashers {
		hashes[hashFormat] = v.HashToString(v.Sum(nil))
	}

	return nil
}

const cacheHashFormat = "sha256"
const cacheLatestVersion = 2

type CacheIndex struct {
	Version     uint32
	Hashes      map[string][]string
	cachePath   string
	nextHashIdx int
}

type CacheIndexHandle struct {
	index   *CacheIndex
	hashIdx int
	Hashes  map[string]string
}

func (c *CacheIndex) updateVersion() {
	if c.Version == 1 {
		// Version 1 could leave empty files in the cache; drop them, and entries whose file is missing.
		toRemove := []int{}
		for hashIdx, hash := range c.Hashes[cacheHashFormat] {
			if !validCacheHash(hash) {
				toRemove = append(toRemove, hashIdx)
				continue
			}
			stats, err := os.Stat(filepath.Join(c.cachePath, hash[:2], hash[2:]))
			if err != nil {
				// failed to open file? Remove it from the cache then
				toRemove = append(toRemove, hashIdx)
			} else {
				if stats.Size() == 0 {
					toRemove = append(toRemove, hashIdx)
				}
			}
		}
		for hashName := range c.Hashes {
			c.Hashes[hashName] = removeIndices(c.Hashes[hashName], toRemove)
		}
		c.Version = 2
	}
}

func (c *CacheIndex) getHashesMap(i int) map[string]string {
	hashes := make(map[string]string)
	for curHashFormat, hashList := range c.Hashes {
		if i < len(hashList) && hashList[i] != "" {
			hashes[curHashFormat] = hashList[i]
		}
	}
	return hashes
}

// validCacheHash reports whether hash can be used to make a path in the cache: lower-case hex of a sha256's length.
// Entries come from a file on disk, so one could otherwise hold "../" or be too short to slice.
func validCacheHash(hash string) bool {
	if len(hash) != sha256.Size*2 {
		return false
	}
	for _, r := range hash {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (c *CacheIndex) GetHandleFromHash(hashFormat string, hash string) *CacheIndexHandle {
	if hash == "" {
		// Lists are padded with empty strings where a format has no value, which an empty hash would match
		return nil
	}
	storedHashFmtList, hasStoredHashFmt := c.Hashes[hashFormat]
	if hasStoredHashFmt {
		hashIdx := slices.Index(storedHashFmtList, strings.ToLower(hash))
		if hashIdx > -1 {
			return &CacheIndexHandle{
				index:   c,
				hashIdx: hashIdx,
				Hashes:  c.getHashesMap(hashIdx),
			}
		}
	}
	return nil
}

// GetHandleFromHashForce looks up the given hash in the index; but will rehash any file without this hash format to
// obtain the necessary hash. Only use this for manually downloaded files, as it can rehash every file in the cache, which
// can be more time-consuming than just redownloading the file and noticing it is already in the index!
func (c *CacheIndex) GetHandleFromHashForce(hashFormat string, hash string) (*CacheIndexHandle, error) {
	if hash == "" {
		return nil, errors.New("no hash to look up")
	}
	storedHashFmtList, hasStoredHashFmt := c.Hashes[hashFormat]
	if hasStoredHashFmt {
		// Ensure hash list is extended to the length of the cache hash format list
		storedHashFmtList = append(storedHashFmtList, make([]string, len(c.Hashes[cacheHashFormat])-len(storedHashFmtList))...)
		c.Hashes[hashFormat] = storedHashFmtList
		// Rehash every file that doesn't have this hash with this hash
		for hashIdx, curHash := range storedHashFmtList {
			if strings.EqualFold(curHash, hash) {
				return &CacheIndexHandle{
					index:   c,
					hashIdx: hashIdx,
					Hashes:  c.getHashesMap(hashIdx),
				}, nil
			} else if curHash == "" && c.Hashes[cacheHashFormat][hashIdx] != "" {
				var err error
				storedHashFmtList[hashIdx], err = c.rehashFile(c.Hashes[cacheHashFormat][hashIdx], hashFormat)
				if err != nil {
					return nil, fmt.Errorf("failed to rehash %s: %w", c.Hashes[cacheHashFormat][hashIdx], err)
				}
				if strings.EqualFold(storedHashFmtList[hashIdx], hash) {
					return &CacheIndexHandle{
						index:   c,
						hashIdx: hashIdx,
						Hashes:  c.getHashesMap(hashIdx),
					}, nil
				}
			}
		}
	} else {
		// Rehash every file with this hash
		storedHashFmtList = make([]string, len(c.Hashes[cacheHashFormat]))
		c.Hashes[hashFormat] = storedHashFmtList
		for hashIdx, cacheHash := range c.Hashes[cacheHashFormat] {
			if cacheHash == "" {
				continue // removed this session
			}
			var err error
			storedHashFmtList[hashIdx], err = c.rehashFile(cacheHash, hashFormat)
			if err != nil {
				return nil, fmt.Errorf("failed to rehash %s: %w", cacheHash, err)
			}
			if strings.EqualFold(storedHashFmtList[hashIdx], hash) {
				return &CacheIndexHandle{
					index:   c,
					hashIdx: hashIdx,
					Hashes:  c.getHashesMap(hashIdx),
				}, nil
			}
		}
	}
	return nil, nil
}

func (c *CacheIndex) rehashFile(cacheHash string, hashFormat string) (string, error) {
	if !validCacheHash(cacheHash) {
		return "", fmt.Errorf("invalid cache hash %q", cacheHash)
	}
	file, err := os.Open(filepath.Join(c.cachePath, cacheHash[:2], cacheHash[2:]))
	if err != nil {
		return "", err
	}
	defer file.Close()
	validateHasher, err := GetHashImpl(cacheHashFormat)
	if err != nil {
		return "", fmt.Errorf("failed to get hasher for rehash: %w", err)
	}
	rehashHasher, err := GetHashImpl(hashFormat)
	if err != nil {
		return "", fmt.Errorf("failed to get hasher for rehash: %w", err)
	}
	writer := io.MultiWriter(validateHasher, rehashHasher)
	_, err = io.Copy(writer, file)
	if err != nil {
		return "", err
	}

	validateHash := validateHasher.HashToString(validateHasher.Sum(nil))
	if cacheHash != validateHash {
		return "", fmt.Errorf(
			"%s hash of cached file does not match with expected hash!\n read hash: %s\n expected hash: %s\n",
			cacheHashFormat, validateHash, cacheHash)
	}
	return rehashHasher.HashToString(rehashHasher.Sum(nil)), nil
}

func (c *CacheIndex) NewHandleFromHashes(hashes map[string]string) (*CacheIndexHandle, bool) {
	if _, ok := hashes[cacheHashFormat]; !ok {
		panic("NewHandleFromHashes didn't get any value for " + cacheHashFormat)
	}
	// Only compare with the cache hash format - other hashes might be insecure or likely to collide
	handle := c.GetHandleFromHash(cacheHashFormat, hashes[cacheHashFormat])
	if handle != nil {
		for hashFormat2, hash2 := range hashes {
			handle.Hashes[hashFormat2] = strings.ToLower(hash2)
		}
		return handle, true
	}
	for hashFormat2, hash2 := range hashes {
		hashes[hashFormat2] = strings.ToLower(hash2)
	}
	i := c.nextHashIdx
	c.nextHashIdx += 1
	return &CacheIndexHandle{
		index:   c,
		hashIdx: i,
		Hashes:  hashes,
	}, false
}

func (c *CacheIndex) MoveImportFiles() error {
	return filepath.Walk(filepath.Join(c.cachePath, DownloadCacheImportFolder), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		// Walk doesn't follow symlinks, and neither should the import: a link could point at any file of the user's
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("failed to open imported file %s: %w", path, err)
		}
		hasher, err := GetHashImpl(cacheHashFormat)
		if err != nil {
			_ = file.Close()
			return fmt.Errorf("failed to validate imported file %s: %w", path, err)
		}
		_, err = io.Copy(hasher, file)
		if err != nil {
			_ = file.Close()
			return fmt.Errorf("failed to validate imported file %s: %w", path, err)
		}
		handle, exists := c.NewHandleFromHashes(map[string]string{
			cacheHashFormat: hasher.HashToString(hasher.Sum(nil)),
		})
		if exists {
			err = file.Close()
			if err != nil {
				return fmt.Errorf("failed to close imported file %s: %w", path, err)
			}
			err = os.Remove(path)
			if err != nil {
				return fmt.Errorf("failed to delete imported file %s: %w", path, err)
			}
		} else {
			newFile, err := handle.CreateFromTemp(file)
			if err != nil {
				if newFile != nil {
					_ = newFile.Close()
				}
				return fmt.Errorf("failed to rename imported file %s: %w", path, err)
			}
			err = newFile.Close()
			if err != nil {
				return fmt.Errorf("failed to close renamed imported file %s: %w", path, err)
			}
			_ = handle.UpdateIndex()
		}
		return nil
	})
}

func (h *CacheIndexHandle) GetRemainingHashes(hashesToObtain []string) []string {
	var remaining []string
	for _, hashFormat := range hashesToObtain {
		if _, ok := h.Hashes[hashFormat]; !ok {
			remaining = append(remaining, hashFormat)
		}
	}
	return remaining
}

func (h *CacheIndexHandle) Path() string {
	cacheFileHash := h.Hashes[cacheHashFormat]
	cacheFilePath := filepath.Join(h.index.cachePath, cacheFileHash[:2], cacheFileHash[2:])
	return cacheFilePath
}

func (h *CacheIndexHandle) Open() (*os.File, error) {
	return os.Open(h.Path())
}

// CreateFromTemp closes temp and moves it into the cache. It never deletes temp, which may not be the caller's to
// delete (an imported file), so a caller that owns it removes it on failure.
func (h *CacheIndexHandle) CreateFromTemp(temp *os.File) (*os.File, error) {
	err := temp.Close()
	if err != nil {
		return nil, err
	}
	err = os.MkdirAll(filepath.Dir(h.Path()), 0755)
	if err != nil {
		return nil, err
	}
	err = os.Rename(temp.Name(), h.Path())
	if err != nil {
		return nil, err
	}
	return os.Open(h.Path())
}

func (h *CacheIndexHandle) UpdateIndex() (warnings []error) {
	for hashFormat, hash := range h.Hashes {
		hashList := h.index.Hashes[hashFormat]
		if h.hashIdx >= len(hashList) {
			hashList = append(hashList, make([]string, (h.hashIdx-len(hashList))+1)...)
			h.index.Hashes[hashFormat] = hashList
		}

		// Replace if it doesn't already exist
		if hashList[h.hashIdx] == "" {
			hashList[h.hashIdx] = h.Hashes[hashFormat]
		} else if hashList[h.hashIdx] != hash {
			// Warn if the existing hash is inconsistent!
			warnings = append(warnings, fmt.Errorf("inconsistent %s hash for %s overwritten - value %s (expected %s)",
				hashFormat, h.Path(), hashList[h.hashIdx], hash))
			hashList[h.hashIdx] = h.Hashes[hashFormat]
		}
	}
	return
}

// Remove blanks the entry in every format, not just this handle's. It doesn't delete it: that would shift the
// index of every other handle (downloads run concurrently), and an empty sha256 entry is dropped, with the same
// entry of the other formats, the next time the index is loaded.
func (h *CacheIndexHandle) Remove() {
	for _, hashList := range h.index.Hashes {
		if h.hashIdx < len(hashList) {
			hashList[h.hashIdx] = ""
		}
	}
}

func removeIndices(hashList []string, indices []int) []string {
	i := 0
	for readIdx, v := range hashList {
		if len(indices) > 0 && readIdx == indices[0] {
			indices = indices[1:]
		} else {
			hashList[i] = v
			i++
		}
	}
	return hashList[:i]
}

// removeInvalidCacheHashes drops the entries that are empty or not usable in a path (see validCacheHash), and returns
// the indexes it dropped so the other formats can follow.
func removeInvalidCacheHashes(hashList []string) ([]string, []int) {
	var indices []int
	i := 0
	for oldIdx, v := range hashList {
		if !validCacheHash(v) {
			indices = append(indices, oldIdx)
		} else {
			hashList[i] = v
			i++
		}
	}
	return hashList[:i], indices
}

func CreateDownloadSession(mods []*Mod, hashesToObtain []string) (DownloadSession, error) {
	cacheIndex := CacheIndex{Version: cacheLatestVersion, Hashes: make(map[string][]string)}
	cachePath, err := GetPackwizCache()
	if err != nil {
		return nil, fmt.Errorf("failed to load cache: %w", err)
	}
	err = os.MkdirAll(cachePath, 0755)
	if err != nil {
		return nil, fmt.Errorf("failed to create cache directory: %w", err)
	}
	err = os.MkdirAll(filepath.Join(cachePath, "temp"), 0755)
	if err != nil {
		return nil, fmt.Errorf("failed to create cache temp directory: %w", err)
	}
	cacheIndexData, err := os.ReadFile(filepath.Join(cachePath, "index.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to read cache index file: %w", err)
		}
	} else {
		err = json.Unmarshal(cacheIndexData, &cacheIndex)
		if err != nil {
			return nil, fmt.Errorf("failed to read cache index file: %w", err)
		}
	}

	_, hasCacheHashFmt := cacheIndex.Hashes[cacheHashFormat]
	if !hasCacheHashFmt {
		cacheIndex.Hashes[cacheHashFormat] = make([]string, 0)
	}
	cacheIndex.cachePath = cachePath

	cacheIndex.updateVersion()
	if cacheIndex.Version > cacheLatestVersion {
		return nil, fmt.Errorf("cache index is too new (version %v)", cacheIndex.Version)
	}

	var removedEntries []int
	cacheIndex.Hashes[cacheHashFormat], removedEntries = removeInvalidCacheHashes(cacheIndex.Hashes[cacheHashFormat])
	if len(removedEntries) > 0 {
		for hashFormat, v := range cacheIndex.Hashes {
			if hashFormat != cacheHashFormat {
				cacheIndex.Hashes[hashFormat] = removeIndices(v, removedEntries)
			}
		}
	}

	cacheIndex.nextHashIdx = len(cacheIndex.Hashes[cacheHashFormat])

	err = os.MkdirAll(filepath.Join(cachePath, DownloadCacheImportFolder), 0755)
	if err != nil {
		return nil, fmt.Errorf("error creating cache import folder: %w", err)
	}
	err = cacheIndex.MoveImportFiles()
	if err != nil {
		return nil, fmt.Errorf("error updating cache import folder: %w", err)
	}

	downloadSession := downloadSessionInternal{
		cacheIndex:     cacheIndex,
		cacheFolder:    cachePath,
		hashesToObtain: hashesToObtain,
	}

	pendingMetadata := make(map[string][]*Mod)

	for _, mod := range mods {
		if mod.Download.Mode == ModeURL || mod.Download.Mode == "" {
			downloadSession.downloadTasks = append(downloadSession.downloadTasks, downloadTask{
				mod:        mod,
				url:        mod.Download.URL,
				hashFormat: mod.Download.HashFormat,
				hash:       mod.Download.Hash,
			})
		} else if strings.HasPrefix(mod.Download.Mode, "metadata:") {
			dlID := strings.TrimPrefix(mod.Download.Mode, "metadata:")
			pendingMetadata[dlID] = append(pendingMetadata[dlID], mod)
		} else {
			return nil, fmt.Errorf("unknown download mode %s for %s", mod.Download.Mode, mod.Name)
		}
	}

	for dlID, mods := range pendingMetadata {
		downloader, ok := MetaDownloaders[dlID]
		if !ok {
			return nil, fmt.Errorf("unknown download mode %s for %s", mods[0].Download.Mode, mods[0].Name)
		}
		meta, err := downloader.GetFilesMetadata(mods)
		if err != nil {
			return nil, fmt.Errorf("failed to retrieve %s files: %w", dlID, err)
		}
		for i, v := range mods {
			isManual, manualDownload := meta[i].GetManualDownload()
			if isManual {
				handle, err := cacheIndex.GetHandleFromHashForce(v.Download.HashFormat, v.Download.Hash)
				if err != nil {
					return nil, fmt.Errorf("failed to lookup manual download %s: %w", v.Name, err)
				}
				if handle != nil {
					file, err := handle.Open()
					if err != nil {
						return nil, fmt.Errorf("failed to open manual download %s: %w", v.Name, err)
					}
					downloadSession.foundManualDownloads = append(downloadSession.foundManualDownloads, CompletedDownload{
						File:   file,
						Mod:    v,
						Hashes: handle.Hashes,
					})
				} else {
					downloadSession.manualDownloads = append(downloadSession.manualDownloads, manualDownload)
				}
			} else {
				downloadSession.downloadTasks = append(downloadSession.downloadTasks, downloadTask{
					mod:                v,
					metaDownloaderData: meta[i],
					hashFormat:         v.Download.HashFormat,
					hash:               v.Download.Hash,
				})
			}
		}
	}

	// TODO: index housekeeping? i.e. remove deleted files, remove old files (LRU?)

	err = downloadSession.SaveIndex()
	if err != nil {
		return nil, fmt.Errorf("error writing cache index: %w", err)
	}

	return &downloadSession, nil
}

// checkCachedSize fails if the file is empty, or isn't as long as the hashes say it should be
func checkCachedSize(file *os.File, hashes map[string]string) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("it is empty")
	}
	if want, ok := hashes["length-bytes"]; ok && want != strconv.FormatInt(info.Size(), 10) {
		return fmt.Errorf("it is %d bytes, not %s", info.Size(), want)
	}
	return nil
}
