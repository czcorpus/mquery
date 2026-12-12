// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//
//	              Faculty of Arts, Charles University
//	 This file is part of MQUERY.
//
//	MQUERY is free software: you can redistribute it and/or modify
//	it under the terms of the GNU General Public License as published by
//	the Free Software Foundation, either version 3 of the License, or
//	(at your option) any later version.
//
//	MQUERY is distributed in the hope that it will be useful,
//	but WITHOUT ANY WARRANTY; without even the implied warranty of
//	MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
//	GNU General Public License for more details.
//
//	You should have received a copy of the GNU General Public License
//	along with MQUERY.  If not, see <https://www.gnu.org/licenses/>.
package handlers

import (
	"net/url"
	"testing"

	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFreqsMLBindGet(t *testing.T) {
	ctx, _ := mkGetCtx(url.Values{
		"q":      {"[lemma=\"pes\"]"},
		"levels": {`[{"attr":"word","ignoreCase":true,"ctx":"-1<0"},{"attr":"lemma"}]`},
		"flimit": {"2"},
	})
	args := freqsMLReq{MaxItems: DefaultFreqsMLMaxItems}
	require.True(t, bindArgs(ctx, &args))
	assert.Equal(t, 2, args.FreqLimit)
	assert.Equal(t, DefaultFreqsMLMaxItems, args.MaxItems)
	levels, err := args.resolveLevels()
	require.NoError(t, err)
	assert.Equal(t, []concops.FreqLevel{
		{Attr: "word", IgnoreCase: true, Ctx: "-1<0"},
		{Attr: "lemma"},
	}, levels)
}

func TestFreqsMLBindPost(t *testing.T) {
	ctx, _ := mkPostCtx(`{
		"ops": [{"op":"query","q":"[lemma=\"pes\"]"}],
		"levels": [{"attr":"doc.genre","ctx":"0"}],
		"maxItems": 10
	}`)
	var args freqsMLReq
	require.True(t, bindArgs(ctx, &args))
	levels, err := args.resolveLevels()
	require.NoError(t, err)
	assert.Equal(t, []concops.FreqLevel{{Attr: "doc.genre", Ctx: "0"}}, levels)
	assert.Equal(t, 10, args.MaxItems)
}

func TestFreqsMLBindPostRejectsUnknownLevelField(t *testing.T) {
	ctx, w := mkPostCtx(`{"q":"\"pes\"","levels":[{"attr":"word","retrograde":true}]}`)
	var args freqsMLReq
	assert.False(t, bindArgs(ctx, &args))
	assert.Equal(t, 400, w.Code)
}

func TestFreqsMLResolveLevelsErrors(t *testing.T) {
	_, err := freqsMLReq{LevelsJSON: "[{"}.resolveLevels()
	assert.ErrorContains(t, err, "invalid `levels`")
	_, err = freqsMLReq{LevelsJSON: `[{"attr":"word","foo":1}]`}.resolveLevels()
	assert.Error(t, err)
	_, err = freqsMLReq{
		LevelsJSON: `[{"attr":"word"}]`,
		Levels:     []concops.FreqLevel{{Attr: "lemma"}},
	}.resolveLevels()
	assert.ErrorContains(t, err, "ambiguous")
}

func TestFreqsMLResponse(t *testing.T) {
	ans := freqsMLResponse(&results.FreqDistrib{
		ConcSize:   10,
		CorpusSize: 1000,
		Freqs: results.FreqDistribItemList{
			{Word: "malý pes", Values: []string{"malý", "pes"}, Freq: 3, Base: 1000, IPM: 3000},
			{Word: "pes", Freq: 1, Base: 1000, IPM: 1000},
		},
	}, "word -1 lemma 0~0>0")
	assert.Equal(t, "word -1 lemma 0~0>0", ans.Fcrit)
	assert.Equal(t, []string{"malý", "pes"}, ans.Items[0].Values)
	assert.Equal(t, []string{"pes"}, ans.Items[1].Values)
	assert.Equal(t, int64(3), ans.Items[0].Freq)
}
