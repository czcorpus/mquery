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

func TestKeywordsReqValidate(t *testing.T) {
	ok := keywordsReq{RefCorpus: "syn2020", MinFreq: 1, MaxItems: 100}
	assert.NoError(t, ok.validate())
	assert.Equal(t, "word", ok.Attr)
	assert.Equal(t, ".*", ok.Pattern)

	minVal := 3.84
	withFilter := keywordsReq{
		RefCorpus: "syn2020", MaxItems: 10, ScoreType: "din", FilterType: "logL", FilterMin: &minVal}
	assert.NoError(t, withFilter.validate())

	invalid := []keywordsReq{
		{MaxItems: 10},
		{RefCorpus: "syn2020", MaxItems: 0},
		{RefCorpus: "syn2020", MaxItems: MaxKeywordsItems + 1},
		{RefCorpus: "syn2020", MaxItems: 10, MinFreq: -1},
		{RefCorpus: "syn2020", MaxItems: 10, ScoreType: "foo"},
		{RefCorpus: "syn2020", MaxItems: 10, FilterType: "bar"},
		{RefCorpus: "syn2020", MaxItems: 10, FilterMin: &minVal},
	}
	for _, req := range invalid {
		assert.Error(t, req.validate(), "%+v", req)
	}
}
