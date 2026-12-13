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

	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/merror"
	"github.com/czcorpus/mquery/rdb"
	"github.com/stretchr/testify/assert"
)

func TestCreateSubcorpusRequiresSingleDefinition(t *testing.T) {
	w := &Worker{}
	dir := t.TempDir()
	path := filepath.Join(dir, "ab", "abc", "data.subc")

	ans := w.createSubcorpus(rdb.CreateSubcorpusArgs{SubcPath: path})
	assert.IsType(t, merror.InputError{}, ans.Error)

	ans = w.createSubcorpus(rdb.CreateSubcorpusArgs{
		SubcPath:    path,
		Structure:   "doc",
		StructQuery: `id="a"`,
		Ops:         []concops.Op{{Op: concops.OpQuery, Q: "[]"}},
	})
	assert.IsType(t, merror.InputError{}, ans.Error)
	_, err := os.Stat(filepath.Dir(path))
	assert.True(t, os.IsNotExist(err))
}

func TestCreateSubcorpusExisting(t *testing.T) {
	w := &Worker{}
	dir := t.TempDir()
	path := filepath.Join(dir, "data.subc")
	assert.NoError(t, os.WriteFile(path, make([]byte, 16), 0644))

	ans := w.createSubcorpus(rdb.CreateSubcorpusArgs{SubcPath: path, Structure: "doc", StructQuery: `id="a"`})
	assert.IsType(t, merror.InputError{}, ans.Error)
	_, err := os.Stat(path)
	assert.NoError(t, err)
}

func TestClearSubcDir(t *testing.T) {
	dir := t.TempDir()
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "data.subc"), []byte{}, 0644))
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "data.word.frq"), []byte{}, 0644))
	assert.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0755))
	assert.NoError(t, clearSubcDir(dir))
	items, err := os.ReadDir(dir)
	assert.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "sub", items[0].Name())
}
