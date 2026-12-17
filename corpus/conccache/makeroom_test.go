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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeRoomEnv creates a cache on a fake disk of the specified size with three
// 100 byte files expiring in 1, 2 and 3 minutes and an expired one
func makeRoomEnv(t *testing.T, diskSize int64) (*Cache, func() []string) {
	cache, _, _ := testEnv(t)
	dir := filepath.Join(cache.conf.Dir, "testcorp")
	require.NoError(t, os.MkdirAll(dir, 0755))
	now := time.Now()
	// (names are intentionally not ordered by expiration)
	for name, ttl := range map[string]time.Duration{
		"c.conc": time.Minute, "a.conc": 2 * time.Minute, "b.conc": 3 * time.Minute, "x.conc": -time.Minute,
	} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, make([]byte, 100), 0644))
		require.NoError(t, os.Chtimes(path, now.Add(ttl), now.Add(ttl)))
	}
	list := func() []string {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		ans := []string{}
		for _, v := range entries {
			ans = append(ans, v.Name())
		}
		return ans
	}
	cache.freeSpace = func(string) (int64, error) {
		return diskSize - int64(100*len(list())), nil
	}
	return cache, list
}

func TestMakeRoom(t *testing.T) {
	tests := []struct {
		name     string
		diskSize int64
		required int64 // (+ 10% reserve)
		expected []string
	}{
		{"enough space", 1000, 100, []string{"a.conc", "b.conc", "c.conc", "x.conc"}},
		{"nothing required", 400, 0, []string{"a.conc", "b.conc", "c.conc", "x.conc"}},
		{"expired is sufficient", 420, 100, []string{"a.conc", "b.conc", "c.conc"}},
		{"soonest expiring", 400, 100, []string{"a.conc", "b.conc"}},
		{"two soonest expiring", 400, 200, []string{"b.conc"}},
		{"can never fit", 400, 1000, []string{"a.conc", "b.conc", "c.conc"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cache, list := makeRoomEnv(t, tc.diskSize)
			assert.NoError(t, cache.MakeRoom(tc.required, time.Now()))
			assert.Equal(t, tc.expected, list())
		})
	}
}

func TestMakeRoomDisabledCache(t *testing.T) {
	var cache *Cache
	assert.NoError(t, cache.MakeRoom(100, time.Now()))
}

func TestDiskFreeSpace(t *testing.T) {
	v, err := diskFreeSpace(t.TempDir())
	assert.NoError(t, err)
	assert.Greater(t, v, int64(0))
}
