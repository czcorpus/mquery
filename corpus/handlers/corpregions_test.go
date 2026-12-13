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

package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCorpRegionsReqValidate(t *testing.T) {
	ok := corpRegionsReq{
		Attrs:   []string{"word", "lemma"},
		Structs: []string{"p", "doc.id"},
		Regions: [][2]int64{{0, 10}, {5, 5}},
		Refs:    []string{"doc.id"},
		RefsPos: 3,
	}
	assert.NoError(t, ok.validate())

	invalid := []corpRegionsReq{
		{Regions: [][2]int64{{-1, 3}}},
		{Regions: [][2]int64{{5, 3}}},
		{Regions: [][2]int64{{0, maxCorpRegionTokens + 1}}},
		{Regions: make([][2]int64, maxCorpRegions+1)},
		{Attrs: []string{"word,lemma"}},
		{Structs: []string{""}},
		{Refs: []string{"doc.id"}, RefsPos: -1},
	}
	for _, req := range invalid {
		assert.Error(t, req.validate(), "%+v", req)
	}
}
