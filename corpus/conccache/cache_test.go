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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTTL(t *testing.T) {
	maxTTL := time.Hour
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"", 0, false},
		{"  ", 0, false},
		{"60s", time.Minute, false},
		{"10m", 10 * time.Minute, false},
		{"90", 90 * time.Second, false},
		{"0", 0, false},
		{"5h", time.Hour, false}, // capped
		{"-1s", 0, true},
		{"-5", 0, true},
		{"foo", 0, true},
		{"10 minutes", 0, true},
	}
	for _, c := range cases {
		got, err := ParseTTL(c.in, maxTTL)
		if c.wantErr {
			assert.Error(t, err, c.in)
			continue
		}
		assert.NoError(t, err, c.in)
		assert.Equal(t, c.want, got, c.in)
	}
}

func TestKey(t *testing.T) {
	k := Key("/reg/syn2020", "", `[lemma="dům"]`)
	assert.Equal(t, k, Key("/reg/syn2020", "", `[lemma="dům"]`))
	assert.Len(t, k, 40)
	assert.NotEqual(t, k, Key("/reg/syn2020", "", `[lemma="dům" ]`))
	assert.NotEqual(t, k, Key("/reg/syn2020", "/subc/x.subc", `[lemma="dům"]`))
	assert.NotEqual(t, k, Key("/reg/syn2015", "", `[lemma="dům"]`))
	// field boundaries must not be ambiguous
	assert.NotEqual(t, Key("/a", "b", "c"), Key("/a", "", "bc"))
	assert.NotEqual(t, Key("/a", "b", "c"), Key("/ab", "", "c"))
}

// testEnv creates a fake corpus (registry file + data dir)
// and an enabled cache
func testEnv(t *testing.T) (*Cache, string, string) {
	root := t.TempDir()
	regPath := filepath.Join(root, "registry", "testcorp")
	dataDir := filepath.Join(root, "data", "testcorp")
	require.NoError(t, os.MkdirAll(filepath.Dir(regPath), 0755))
	require.NoError(t, os.MkdirAll(dataDir, 0755))
	require.NoError(t, os.WriteFile(regPath, []byte("PATH "+dataDir+"\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "word.lex"), []byte("abc"), 0644))
	conf := &Conf{Dir: filepath.Join(root, "cache")}
	require.NoError(t, conf.ValidateAndDefaults("concCache"))
	cache := NewCache(conf, func(string) (string, error) { return dataDir, nil })
	return cache, regPath, dataDir
}

func TestDisabledCache(t *testing.T) {
	var nilCache *Cache
	assert.False(t, nilCache.Enabled())
	req, err := nilCache.Prepare("/x", "", concops.FromQuery("[]"), time.Minute)
	assert.NoError(t, err)
	assert.Equal(t, "", req.Path)

	c := NewCache(&Conf{}, nil)
	assert.False(t, c.Enabled())
	req, err = c.Prepare("/x", "", concops.FromQuery("[]"), time.Minute)
	assert.NoError(t, err)
	assert.Equal(t, "", req.Path)
	stats, err := c.Sweep(time.Now())
	assert.NoError(t, err)
	assert.Equal(t, SweepStats{}, stats)
}

func TestPrepare(t *testing.T) {
	cache, regPath, _ := testEnv(t)

	// no TTL => load only
	req, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(req.Path, filepath.Join(cache.conf.Dir, "testcorp")+"/"))
	assert.True(t, strings.HasSuffix(req.Path, ".conc"))
	assert.Empty(t, req.Load) // no file yet
	assert.Equal(t, int64(-1), req.MaxStoreSize)
	assert.Equal(t, "", req.TmpPath)
	assert.DirExists(t, filepath.Dir(req.Path))

	// TTL => store
	req2, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), time.Minute)
	require.NoError(t, err)
	assert.Equal(t, req.Path, req2.Path)
	assert.Equal(t, cache.conf.MaxConcSize, req2.MaxStoreSize)
	assert.True(t, strings.HasPrefix(req2.TmpPath, req2.Path+".tmp."))
	assert.WithinDuration(t, time.Now().Add(time.Minute), req2.StoreExpiry, 5*time.Second)

	// tmp paths are unique
	req3, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), time.Minute)
	require.NoError(t, err)
	assert.NotEqual(t, req2.TmpPath, req3.TmpPath)

	// different query => different file
	req4, err := cache.Prepare(regPath, "", concops.FromQuery(`[word="x"]`), 0)
	require.NoError(t, err)
	assert.NotEqual(t, req.Path, req4.Path)

	// expired file => not loadable
	require.NoError(t, os.WriteFile(req.Path, []byte("x"), 0644))
	past := time.Now().Add(-time.Minute)
	require.NoError(t, os.Chtimes(req.Path, past, past))
	req5, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.Empty(t, req5.Load)

	// valid file => loadable
	future := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(req.Path, future, future))
	req6, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.Equal(t, []LoadCandidate{{Path: req.Path, PrefixLen: 1}}, req6.Load)
}

func TestPrepareSubcorpus(t *testing.T) {
	cache, regPath, _ := testEnv(t)
	subcPath := filepath.Join(t.TempDir(), "sub.subc")
	require.NoError(t, os.WriteFile(subcPath, []byte("abc"), 0644))
	req1, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	req2, err := cache.Prepare(regPath, subcPath, concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.NotEqual(t, req1.Path, req2.Path)

	// a re-created subcorpus must not use old concordances
	require.NoError(t, os.WriteFile(subcPath, []byte("abcdef"), 0644))
	req3, err := cache.Prepare(regPath, subcPath, concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.NotEqual(t, req2.Path, req3.Path)

	_, err = cache.Prepare(regPath, "/non/existing.subc", concops.FromQuery("[]"), 0)
	assert.Error(t, err)
}

func TestCorpusVersionChanges(t *testing.T) {
	cache, regPath, dataDir := testEnv(t)
	req1, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)

	// recompiled corpus (new file) - after the recheck interval
	// the version must be different
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "lemma.lex"), []byte("abc"), 0644))
	cache.mu.Lock()
	for k, v := range cache.versions {
		v.checked = v.checked.Add(-2 * versionRecheckInterval)
		cache.versions[k] = v
	}
	cache.mu.Unlock()
	req2, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.NotEqual(t, req1.Path, req2.Path)
}

func TestOnHitExtendsExpiry(t *testing.T) {
	cache, regPath, _ := testEnv(t)
	req, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 10*time.Minute)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(req.Path, []byte("x"), 0644))
	soon := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(req.Path, soon, soon))
	req, err = cache.Prepare(regPath, "", concops.FromQuery("[]"), 10*time.Minute)
	require.NoError(t, err)

	require.NoError(t, cache.OnHit(req, 1))
	info, err := os.Stat(req.Path)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(10*time.Minute), info.ModTime(), 5*time.Second)

	// a shorter TTL must not shorten the expiry
	reqShort, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), time.Minute)
	require.NoError(t, err)
	require.NoError(t, cache.OnHit(reqShort, 1))
	info2, err := os.Stat(req.Path)
	require.NoError(t, err)
	assert.Equal(t, info.ModTime(), info2.ModTime())

	// no TTL => no change
	reqNoTTL, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	require.NoError(t, cache.OnHit(reqNoTTL, 1))
	info3, err := os.Stat(req.Path)
	require.NoError(t, err)
	assert.Equal(t, info.ModTime(), info3.ModTime())
}

func writeCacheFile(t *testing.T, path string, size int, mtime time.Time) {
	require.NoError(t, os.WriteFile(path, make([]byte, size), 0644))
	require.NoError(t, os.Chtimes(path, mtime, mtime))
}

func TestSweep(t *testing.T) {
	cache, _, _ := testEnv(t)
	dir := filepath.Join(cache.conf.Dir, "testcorp")
	require.NoError(t, os.MkdirAll(dir, 0755))
	now := time.Now()

	expired := filepath.Join(dir, "a-v.conc")
	valid := filepath.Join(dir, "b-v.conc")
	freshTmp := filepath.Join(dir, "c-v.conc.tmp.1.abc")
	other := filepath.Join(dir, "unrelated.txt")
	writeCacheFile(t, expired, 10, now.Add(-time.Second))
	writeCacheFile(t, valid, 10, now.Add(time.Hour))
	// tmp file with mtime in the future (= set expiry, not renamed yet)
	writeCacheFile(t, freshTmp, 10, now.Add(time.Hour))
	writeCacheFile(t, other, 10, now.Add(-time.Hour))

	stats, err := cache.Sweep(now)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.RemovedExpired)
	assert.Equal(t, 0, stats.RemovedTmp)
	assert.Equal(t, 1, stats.KeptFiles)
	assert.Equal(t, int64(10), stats.KeptBytes)
	assert.NoFileExists(t, expired)
	assert.FileExists(t, valid)
	assert.FileExists(t, freshTmp)
	assert.FileExists(t, other)

	// tmp file older than tmpFileMaxAge (by its ctime) is removed;
	// we cannot set ctime so we move "now" instead
	stats, err = cache.Sweep(now.Add(tmpFileMaxAge + time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, stats.RemovedTmp)
	assert.NoFileExists(t, freshTmp)
}

func TestSweepDiskLimit(t *testing.T) {
	cache, _, _ := testEnv(t)
	cache.conf.MaxDiskBytes = 250
	dir := filepath.Join(cache.conf.Dir, "testcorp")
	require.NoError(t, os.MkdirAll(dir, 0755))
	now := time.Now()
	f1 := filepath.Join(dir, "1-v.conc")
	f2 := filepath.Join(dir, "2-v.conc")
	f3 := filepath.Join(dir, "3-v.conc")
	writeCacheFile(t, f1, 100, now.Add(3*time.Hour))
	writeCacheFile(t, f2, 100, now.Add(1*time.Hour)) // expires first
	writeCacheFile(t, f3, 100, now.Add(2*time.Hour))

	stats, err := cache.Sweep(now)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.RemovedOverCap)
	assert.Equal(t, int64(200), stats.KeptBytes)
	assert.NoFileExists(t, f2)
	assert.FileExists(t, f1)
	assert.FileExists(t, f3)
}

func TestSweepIfDueConcurrent(t *testing.T) {
	cache, _, _ := testEnv(t)
	cache.conf.MaxDiskBytes = 250
	dir := filepath.Join(cache.conf.Dir, "testcorp")
	require.NoError(t, os.MkdirAll(dir, 0755))
	now := time.Now()
	files := make([]string, 6)
	for i := range files {
		files[i] = filepath.Join(dir, string(rune('a'+i))+"-v.conc")
		writeCacheFile(t, files[i], 100, now.Add(time.Duration(i+1)*time.Hour))
	}

	var numSwept atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, swept, err := cache.SweepIfDue(now)
			assert.NoError(t, err)
			if swept {
				numSwept.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), numSwept.Load())
	// a single sweep evicts exactly the soonest expiring files
	// needed to get under the limit
	for i, f := range files {
		if i < 4 {
			assert.NoFileExists(t, f)

		} else {
			assert.FileExists(t, f)
		}
	}
}

func TestSweepIfDueInterval(t *testing.T) {
	cache, _, _ := testEnv(t)
	now := time.Now()

	_, swept, err := cache.SweepIfDue(now)
	require.NoError(t, err)
	assert.True(t, swept, "first sweep must run")

	_, swept, err = cache.SweepIfDue(now.Add(cache.conf.SweepInterval() / 2))
	require.NoError(t, err)
	assert.False(t, swept, "sweep must not run before interval passes")

	_, swept, err = cache.SweepIfDue(now.Add(cache.conf.SweepInterval()))
	require.NoError(t, err)
	assert.True(t, swept, "sweep must run after interval passes")
}

func TestPreparePrefixes(t *testing.T) {
	cache, regPath, _ := testEnv(t)
	positive := true
	ops := []concops.Op{
		{Op: concops.OpQuery, Q: "[]"},
		{Op: concops.OpFilter, Positive: &positive, Q: `[word="x"]`, From: "-1", To: "1"},
		{Op: concops.OpSample, Size: 10},
	}
	reqBase, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	req2, err := cache.Prepare(regPath, "", ops[:2], 0)
	require.NoError(t, err)
	req3, err := cache.Prepare(regPath, "", ops, time.Minute)
	require.NoError(t, err)
	assert.NotEqual(t, reqBase.Path, req2.Path)
	assert.NotEqual(t, req2.Path, req3.Path)
	assert.Empty(t, req3.Load)

	future := time.Now().Add(time.Minute)
	writeCacheFile(t, reqBase.Path, 1, future)
	writeCacheFile(t, req2.Path, 1, future)
	req3, err = cache.Prepare(regPath, "", ops, time.Minute)
	require.NoError(t, err)
	assert.Equal(
		t,
		[]LoadCandidate{{Path: req2.Path, PrefixLen: 2}, {Path: reqBase.Path, PrefixLen: 1}},
		req3.Load,
	)

	// the hit file gets extended
	require.NoError(t, cache.OnHit(req3, 2))
	info, err := os.Stat(req2.Path)
	require.NoError(t, err)
	assert.WithinDuration(t, future, info.ModTime(), 5*time.Second)
	require.NoError(t, cache.OnHit(req3, 3)) // not among candidates => noop
}

func TestPreparePartialPaths(t *testing.T) {
	cache, regPath, _ := testEnv(t)
	req, err := cache.Prepare(regPath, "", concops.FromQuery("[]"), 0)
	require.NoError(t, err)
	assert.Equal(t, strings.TrimSuffix(req.Path, fileSuffix)+partialSuffix, req.PartialPath)
	assert.Contains(t, req.PartialTmpPath, tmpInfix) // leftovers are swept as tmp files
	assert.Equal(t, filepath.Dir(req.PartialPath), filepath.Dir(req.PartialTmpPath))

	positive := true
	req, err = cache.Prepare(regPath, "", []concops.Op{
		{Op: concops.OpQuery, Q: "[]"},
		{Op: concops.OpFilter, Positive: &positive, Q: `[word="x"]`, From: "-1", To: "1"},
	}, 0)
	require.NoError(t, err)
	assert.Empty(t, req.PartialPath) // only a plain query can be calculated asynchronously
	assert.Empty(t, req.PartialTmpPath)
}

func TestSweepPartial(t *testing.T) {
	cache, _, _ := testEnv(t)
	dir := filepath.Join(cache.conf.Dir, "testcorp")
	require.NoError(t, os.MkdirAll(dir, 0755))
	now := time.Now()
	// a snapshot of a running calculation has mtime = the time of the snapshot
	// (i.e. "expired" by the regular cache file rules) and must be kept
	partial := filepath.Join(dir, "a-v.conc.partial")
	writeCacheFile(t, partial, 10, now.Add(-time.Second))

	stats, err := cache.Sweep(now)
	require.NoError(t, err)
	assert.Equal(t, 0, stats.RemovedExpired+stats.RemovedTmp)
	assert.FileExists(t, partial)

	// a leftover of a crashed calculation
	stats, err = cache.Sweep(now.Add(tmpFileMaxAge + time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, stats.RemovedTmp)
	assert.NoFileExists(t, partial)
}
