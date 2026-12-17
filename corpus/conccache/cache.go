// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//                Faculty of Arts, Charles University
//   This file is part of MQUERY.
//
//  MQUERY is free software: you can redistribute it and/or modify
//  it under the terms of the GNU General Public License as published by
//  the Free Software Foundation, either version 3 of the License, or
//  (at your option) any later version.
//
//  MQUERY is distributed in the hope that it will be useful,
//  but WITHOUT ANY WARRANTY; without even the implied warranty of
//  MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
//  GNU General Public License for more details.
//
//  You should have received a copy of the GNU General Public License
//  along with MQUERY.  If not, see <https://www.gnu.org/licenses/>.

package conccache

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/czcorpus/mquery/corpus/concops"
)

const (
	keyFormatVersion       = "1"
	versionRecheckInterval = 30 * time.Second
	fileSuffix             = ".conc"

	// MaxPrefixProbes is the max. number of cached prefixes of a chain
	// of operations tested when looking for a cached concordance
	MaxPrefixProbes = 8
	tmpInfix        = ".conc.tmp."
	partialSuffix   = ".conc.partial"
)

// Key returns an identifier of a concordance determined by a corpus,
// an optional subcorpus and a query. It does not perform any I/O
// so it can be calculated anywhere (e.g. by the API server for
// routing purposes). Note that the query must be the exact one
// passed to Manatee - any normalization could lead to sharing
// of different concordances.
func Key(corpusPath, subcPath, query string) string {
	h := sha1.New()
	for _, v := range []string{keyFormatVersion, corpusPath, subcPath, query} {
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// DataDirResolver returns a directory with indexed data of a corpus
// (the PATH registry value)
type DataDirResolver func(corpusPath string) (string, error)

type cachedVersion struct {
	value   string
	checked time.Time
}

// Cache provides worker-side operations of the concordance cache.
// A nil *Cache or a Cache with a disabled configuration is valid
// and does nothing.
type Cache struct {
	conf           *Conf
	resolveDataDir DataDirResolver
	mu             sync.Mutex
	versions       map[string]cachedVersion
	flockWarned    atomic.Bool

	// freeSpace returns available disk space (in bytes) for a directory
	freeSpace func(dir string) (int64, error)
}

func NewCache(conf *Conf, resolver DataDirResolver) *Cache {
	return &Cache{
		conf:           conf,
		resolveDataDir: resolver,
		versions:       make(map[string]cachedVersion),
		freeSpace:      diskFreeSpace,
	}
}

func (c *Cache) Enabled() bool {
	return c != nil && c.conf.Enabled()
}

// LoadCandidate is an existing, unexpired cache file representing
// the first PrefixLen operations of a chain
type LoadCandidate struct {
	Path      string
	PrefixLen int
}

// Request describes how a single concordance calculation
// should use the cache.
type Request struct {
	// Path is the cache file path of the whole chain (a new concordance
	// is stored there); empty means "cache not used"
	Path    string
	TmpPath string

	// Load lists cache files to try to load, the longest prefix
	// of the chain first
	Load         []LoadCandidate
	MaxStoreSize int64
	StoreExpiry  time.Time
	ttl          time.Duration

	// PartialPath is a path of a snapshot of an asynchronous calculation
	// of the chain (set only for a chain with just a query)
	PartialPath string

	// PartialTmpPath is a unique path a new snapshot is first
	// written to (and then renamed to PartialPath)
	PartialTmpPath string
}

// corpusVersion returns an identifier of the current state of
// corpus data so that a recompiled corpus cannot use concordances
// calculated on its previous version.
func (c *Cache) corpusVersion(corpusPath string, now time.Time) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.versions[corpusPath]; ok && now.Sub(v.checked) < versionRecheckInterval {
		return v.value, nil
	}
	regInfo, err := os.Stat(corpusPath)
	if err != nil {
		return "", fmt.Errorf("failed to determine corpus version: %w", err)
	}
	dataDir, err := c.resolveDataDir(corpusPath)
	if err != nil {
		return "", fmt.Errorf("failed to determine corpus version: %w", err)
	}
	dirInfo, err := os.Stat(dataDir)
	if err != nil {
		return "", fmt.Errorf("failed to determine corpus version: %w", err)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return "", fmt.Errorf("failed to determine corpus version: %w", err)
	}
	var maxMtime, totalSize int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue // file removed in the meantime
		}
		maxMtime = max(maxMtime, info.ModTime().UnixNano())
		totalSize += info.Size()
	}
	h := sha1.New()
	fmt.Fprintf(
		h, "%s|%d|%d|%d|%d|%d",
		dataDir, regInfo.ModTime().UnixNano(), dirInfo.ModTime().UnixNano(),
		maxMtime, len(entries), totalSize,
	)
	ans := hex.EncodeToString(h.Sum(nil))[:12]
	c.versions[corpusPath] = cachedVersion{value: ans, checked: now}
	return ans, nil
}

func subcVersion(subcPath string) (string, error) {
	if subcPath == "" {
		return "", nil
	}
	info, err := os.Stat(subcPath)
	if err != nil {
		return "", fmt.Errorf("failed to determine subcorpus version: %w", err)
	}
	return fmt.Sprintf("%d|%d", info.ModTime().UnixNano(), info.Size()), nil
}

// CorpusDir returns a directory where cached concordances
// of a corpus are stored.
func (c *Cache) CorpusDir(corpusPath string) string {
	return filepath.Join(c.conf.Dir, filepath.Base(corpusPath))
}

// Prepare creates a cache request for calculation of a concordance
// defined by a chain of operations. Existing unexpired files of the chain's
// prefixes (incl. the whole chain) are offered for loading (at most
// MaxPrefixProbes of them).
// A zero TTL means "use an existing file but do not store a new one".
// In case of an error, the returned Request disables the cache
// (the calculation can and should continue).
func (c *Cache) Prepare(corpusPath, subcPath string, ops []concops.Op, ttl time.Duration) (Request, error) {
	if !c.Enabled() || len(ops) == 0 {
		return Request{}, nil
	}
	now := time.Now()
	cVer, err := c.corpusVersion(corpusPath, now)
	if err != nil {
		return Request{}, err
	}
	sVer, err := subcVersion(subcPath)
	if err != nil {
		return Request{}, err
	}
	dir := c.CorpusDir(corpusPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return Request{}, fmt.Errorf("failed to create concordance cache dir: %w", err)
	}
	verSum := sha1.Sum([]byte(cVer + "|" + sVer))
	ver := hex.EncodeToString(verSum[:])[:12]
	mkPath := func(cacheQuery string) string {
		return filepath.Join(dir, Key(corpusPath, subcPath, cacheQuery)+"-"+ver+fileSuffix)
	}

	ans := Request{
		Path:         mkPath(concops.CacheQuery(ops)),
		MaxStoreSize: -1,
		ttl:          ttl,
	}
	prefixQueries := concops.PrefixCacheQueries(ops, MaxPrefixProbes)
	for i, cq := range prefixQueries {
		prefixLen := len(ops) - i
		if i == len(prefixQueries)-1 {
			prefixLen = 1 // the base query is always the last one
		}
		path := mkPath(cq)
		if info, err := os.Stat(path); err == nil && !info.ModTime().Before(now) {
			// note: an expired file may still exist (until the next sweep)
			ans.Load = append(ans.Load, LoadCandidate{Path: path, PrefixLen: prefixLen})
		}
	}
	if len(ops) == 1 {
		ans.PartialPath = strings.TrimSuffix(ans.Path, fileSuffix) + partialSuffix
		tmpPath, err := mkTmpPath(ans.Path)
		if err != nil {
			return Request{}, err
		}
		ans.PartialTmpPath = tmpPath + ".partial"
	}
	if ttl > 0 {
		ans.MaxStoreSize = c.conf.MaxConcSize
		ans.StoreExpiry = now.Add(ttl)
		if ans.TmpPath, err = mkTmpPath(ans.Path); err != nil {
			return Request{}, err
		}
	}
	return ans, nil
}

// mkTmpPath creates a unique temporary path for a cache file
// (the path contains `tmpInfix` so leftovers are swept)
func mkTmpPath(path string) (string, error) {
	rnd := make([]byte, 6)
	if _, err := rand.Read(rnd); err != nil {
		return "", fmt.Errorf("failed to generate tmp file name: %w", err)
	}
	return fmt.Sprintf("%s.tmp.%d.%s", path, os.Getpid(), hex.EncodeToString(rnd)), nil
}

// Conf returns the cache configuration
func (c *Cache) Conf() *Conf {
	return c.conf
}

// OnHit should be called once a cached file was used (loadedOps is the
// number of operations the loaded file represents). In case the request
// specified a TTL, the expiration of the file is extended (if needed).
func (c *Cache) OnHit(req Request, loadedOps int) error {
	if req.ttl <= 0 {
		return nil
	}
	for _, item := range req.Load {
		if item.PrefixLen == loadedOps {
			return extendExpiry(item.Path, time.Now().Add(req.ttl))
		}
	}
	return nil
}

// extendExpiry sets the file's mtime (= expiration) to `expiry`
// unless the current expiration is later
func extendExpiry(path string, expiry time.Time) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to extend cache file expiry: %w", err)
	}
	if !info.ModTime().Before(expiry) {
		return nil
	}
	if err := os.Chtimes(path, expiry, expiry); err != nil {
		return fmt.Errorf("failed to extend cache file expiry: %w", err)
	}
	return nil
}
