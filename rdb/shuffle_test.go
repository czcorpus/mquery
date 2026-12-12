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

package rdb

import (
	"github.com/czcorpus/mquery/corpus/concops"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Note: the paths in these tests are never accessed - the seed is computed
// just from their components (corpus and subcorpus IDs), so the tests do not
// depend on any files.

func concArgs() ConcordanceArgs {
	return ConcordanceArgs{
		CorpusPath:        "/example/install-a/registry/syn2020",
		SubcPath:          "/example/install-a/subc/JG/JGa4AcIg/data.subc",
		Ops:               concops.FromQuery(`[lemma="pes"]`),
		Attrs:             []string{"word", "lemma"},
		RowsOffset:        0,
		MaxItems:          50,
		MaxContext:        20,
		ViewContextStruct: "s",
	}
}

func TestShuffleSeedSameConcordance(t *testing.T) {
	a := concArgs()
	b := concArgs()
	// paging and display options do not change the lines
	b.RowsOffset = 100
	b.MaxItems = 20
	b.MaxContext = 10
	b.Attrs = []string{"word"}
	b.ShowStructs = []string{"s", "p"}
	b.ViewContextStruct = ""
	assert.Equal(t, a.ShuffleSeed(), b.ShuffleSeed())

	// installations may differ in paths
	b.CorpusPath = "/example/install-b/registry/syn2020"
	b.SubcPath = "/example/install-b/subcorpora/JG/JGa4AcIg/data.subc"
	assert.Equal(t, a.ShuffleSeed(), b.ShuffleSeed())
}

func TestShuffleSeedDifferentConcordances(t *testing.T) {
	base := concArgs()
	variants := []func(*ConcordanceArgs){
		func(a *ConcordanceArgs) { a.CorpusPath = "/example/install-a/registry/syn2015" },
		func(a *ConcordanceArgs) { a.SubcPath = "" },
		func(a *ConcordanceArgs) { a.SubcPath = "/example/install-a/subc/LC/LcwOIcoy/data.subc" },
		func(a *ConcordanceArgs) { a.Ops = concops.FromQuery(`[lemma="kočka"]`) },
		func(a *ConcordanceArgs) { a.CollQuery = `[lemma="velký"]` },
		func(a *ConcordanceArgs) { a.CollQuery = `[lemma="velký"]`; a.CollLftCtx = -3 },
	}
	seen := map[uint64]bool{base.ShuffleSeed(): true}
	for i, change := range variants {
		a := concArgs()
		change(&a)
		seed := a.ShuffleSeed()
		assert.False(t, seen[seed], "variant %d", i)
		seen[seed] = true
	}
}

func TestShuffleSeedFieldBoundaries(t *testing.T) {
	a := concArgs()
	a.Ops, a.CollQuery = concops.FromQuery("ab"), "c"
	b := concArgs()
	b.Ops, b.CollQuery = concops.FromQuery("a"), "bc"
	assert.NotEqual(t, a.ShuffleSeed(), b.ShuffleSeed())
}

func TestSubcorpusID(t *testing.T) {
	assert.Equal(t, "JGa4AcIg", subcorpusID("/example/install-a/subc/JG/JGa4AcIg/data.subc"))
	assert.Equal(t, "", subcorpusID(""))
	assert.Equal(t, "/example/foo.subc", subcorpusID("/example/foo.subc"))
}
