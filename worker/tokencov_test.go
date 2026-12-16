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

package worker

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

// fakeMktokencov creates a script called the same way as mktokencov:
// CORPUS STRUCT -s SUBCPATH -o BASE
func fakeMktokencov(t *testing.T, body string) string {
	path := filepath.Join(t.TempDir(), "mktokencov")
	assert.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0755))
	return path
}

func dirItems(t *testing.T, dir string) []string {
	items, err := os.ReadDir(dir)
	assert.NoError(t, err)
	ans := make([]string, len(items))
	for i, item := range items {
		ans[i] = item.Name()
	}
	return ans
}

func TestTokenCoverage(t *testing.T) {
	dir := t.TempDir()
	// (split corpora use names different from data.subc)
	subcPath := filepath.Join(dir, "chunk_01.subc")
	assert.NoError(t, os.WriteFile(subcPath, []byte{}, 0644))
	cmd := fakeMktokencov(t, `[ "$4" = "`+subcPath+`" ] || exit 3
echo -n "$1" > "$6$2.genre.token"
echo -n "$1" > "$6$2.id.token"`)

	assert.NoError(t, (&Worker{}).tokenCoverage(cmd, subcPath, "/reg/corp", "doc"))
	assert.Equal(
		t,
		[]string{"chunk_01.doc.genre.token", "chunk_01.doc.id.token", "chunk_01.subc"},
		dirItems(t, dir),
	)
	data, err := os.ReadFile(filepath.Join(dir, "chunk_01.doc.genre.token"))
	assert.NoError(t, err)
	assert.Equal(t, "/reg/corp", string(data))
}

func TestTokenCoverageFailureLeavesNoData(t *testing.T) {
	dir := t.TempDir()
	subcPath := filepath.Join(dir, "data.subc")
	assert.NoError(t, os.WriteFile(subcPath, []byte{}, 0644))
	cmd := fakeMktokencov(t, `echo -n "partial" > "$6$2.genre.token"; echo "something broke" >&2; exit 1`)

	err := (&Worker{}).tokenCoverage(cmd, subcPath, "/reg/corp", "doc")
	assert.ErrorContains(t, err, "something broke")
	assert.Equal(t, []string{"data.subc"}, dirItems(t, dir))
}
