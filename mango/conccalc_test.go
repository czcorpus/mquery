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

package mango

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/stretchr/testify/assert"
)

// The tests require a real corpus:
//
//	MQUERY_TEST_CORPUS=/path/to/registry/file [MQUERY_TEST_QUERY='[tag="N.*"]'] go test ./mango/...
func testCorpus(t *testing.T) (string, []concops.Op) {
	corpusPath := os.Getenv("MQUERY_TEST_CORPUS")
	if corpusPath == "" {
		t.Skip("MQUERY_TEST_CORPUS not set")
	}
	q := os.Getenv("MQUERY_TEST_QUERY")
	if q == "" {
		q = "[]"
	}
	return corpusPath, []concops.Op{{Op: concops.OpQuery, Q: q}}
}

func TestConcCalcMatchesSyncCalculation(t *testing.T) {
	corpusPath, ops := testCorpus(t)
	dir := t.TempDir()
	partial := filepath.Join(dir, "conc.partial.conc")
	final := filepath.Join(dir, "conc.conc")

	syncSize, err := GetConcSize(corpusPath, "", ops, ConcCacheArgs{})
	assert.NoError(t, err)

	calc, err := StartConcCalc(corpusPath, "", ops)
	assert.NoError(t, err)
	defer calc.Free()

	var prev ConcCalcProgress
	var numPartial int
	for {
		state, err := calc.Progress()
		assert.NoError(t, err)
		prog, err := calc.Snapshot(partial+".tmp", partial)
		assert.NoError(t, err)
		assert.GreaterOrEqual(t, prog.ConcSize, state.ConcSize)
		if state.Finished {
			assert.True(t, prog.Finished)
		}
		assert.GreaterOrEqual(t, prog.ConcSize, prev.ConcSize)
		prev = prog
		if prog.Finished {
			break
		}
		numPartial++
		// a snapshot must be loadable as an incomplete concordance
		snap, err := GetConcSize(corpusPath, "", ops, ConcCacheArgs{PartialPath: partial})
		assert.NoError(t, err)
		assert.Equal(t, ConcCachePartial, snap.ConcCache.Status)
		assert.GreaterOrEqual(t, snap.Value, int64(0))
		assert.LessOrEqual(t, snap.Value, syncSize.Value)
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("partial snapshots: %d, final size: %d", numPartial, prev.ConcSize)
	assert.Equal(t, syncSize.Value, prev.ConcSize)

	info := calc.Store(ConcCacheArgs{
		Path:         final,
		TmpPath:      final + ".tmp",
		MaxStoreSize: 1 << 40,
		StoreExpiry:  time.Now().Add(time.Hour),
	})
	assert.Equal(t, ConcCacheStored, info.Status, info.Err)

	// the stored concordance is a regular complete cached one
	cached, err := GetConcSize(corpusPath, "", ops, ConcCacheArgs{
		Load: []ConcCacheLoadPath{{Path: final, PrefixLen: 1}},
	})
	assert.NoError(t, err)
	assert.Equal(t, ConcCacheHit, cached.ConcCache.Status)
	assert.Equal(t, syncSize.Value, cached.Value)
}

func TestConcCalcInvalidQuery(t *testing.T) {
	corpusPath, _ := testCorpus(t)
	_, err := StartConcCalc(corpusPath, "", []concops.Op{{Op: concops.OpQuery, Q: "[word="}})
	assert.Error(t, err)
	var opErr *concops.OpError
	if assert.ErrorAs(t, err, &opErr) {
		assert.Equal(t, concops.ErrCodeCQLSyntaxError, opErr.Code)
	}
}

func TestConcCalcRejectsChains(t *testing.T) {
	corpusPath, ops := testCorpus(t)
	ops = append(ops, concops.Op{Op: concops.OpRemoveNested})
	_, err := StartConcCalc(corpusPath, "", ops)
	assert.Error(t, err)
}

func TestConcCalcFreeRunning(t *testing.T) {
	corpusPath, ops := testCorpus(t)
	calc, err := StartConcCalc(corpusPath, "", ops)
	assert.NoError(t, err)
	calc.Free() // must cancel the running thread without crashing
	calc.Free()
}

// TestConcCalcFullDisk tests that a failed write is reported (Manatee itself
// ignores write errors) and no truncated file is left
func TestConcCalcFullDisk(t *testing.T) {
	corpusPath, ops := testCorpus(t)
	dir := t.TempDir()
	tmp := filepath.Join(dir, "tmp.conc")
	final := filepath.Join(dir, "conc.conc")
	calc, err := StartConcCalc(corpusPath, "", ops)
	assert.NoError(t, err)
	defer calc.Free()
	assert.Eventually(t, func() bool {
		prog, err := calc.Progress()
		return err == nil && prog.Finished
	}, time.Minute, 10*time.Millisecond)

	// (a symlink, because the temporary file is removed on failure)
	assert.NoError(t, os.Symlink("/dev/full", tmp))
	_, err = calc.Snapshot(tmp, final)
	assert.ErrorContains(t, err, "failed to write concordance file")
	assert.NoFileExists(t, final)

	assert.NoError(t, os.Symlink("/dev/full", tmp))
	info := calc.Store(ConcCacheArgs{
		Path:         final,
		TmpPath:      tmp,
		MaxStoreSize: 1 << 40,
		StoreExpiry:  time.Now().Add(time.Hour),
	})
	assert.Equal(t, ConcCacheStoreFailed, info.Status)
	assert.NotEmpty(t, info.Err)
	assert.NoFileExists(t, final)
}
