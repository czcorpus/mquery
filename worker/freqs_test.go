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
package worker

import (
	"testing"

	"github.com/czcorpus/mquery/mango"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileFreqResultKeepsManateeOrderOfTies(t *testing.T) {
	freqs := &mango.Freqs{
		Words: []string{"c", "a b", "b", "a b", "d"},
		Levels: [][]string{
			{"c"}, {"a b", ""}, {"b"}, {"a", "b"}, {"d"},
		},
		Freqs: []int64{5, 7, 7, 7, 1},
		Norms: []int64{0, 0, 0, 0, 0},
	}
	ans, err := CompileFreqResult(freqs, 100, 4, nil, false)
	require.NoError(t, err)
	require.Len(t, ans, 4)
	assert.Equal(t, []string{"a b", ""}, ans[0].Values)
	assert.Equal(t, "b", ans[1].Word)
	assert.Equal(t, []string{"a", "b"}, ans[2].Values)
	assert.Equal(t, "c", ans[3].Word)
}

func TestCompileFreqResultZeroFreqValuesOrder(t *testing.T) {
	freqs := &mango.Freqs{
		Words: []string{"news"},
		Freqs: []int64{3},
		Norms: []int64{0},
	}
	norms := map[string]int64{"news": 10, "poetry": 20, "fiction": 30, "drama": 40}
	ans, err := CompileFreqResult(freqs, 100, 10, norms, false)
	require.NoError(t, err)
	words := make([]string, len(ans))
	for i, item := range ans {
		words[i] = item.Word
	}
	assert.Equal(t, []string{"news", "drama", "fiction", "poetry"}, words)
}

func TestDropAbsentValues(t *testing.T) {
	norms := map[string]int64{"fiction": 100, "news": 0, "poetry": 50, "drama": 0}
	dropAbsentValues(norms, []string{"fiction", "drama"})
	assert.Equal(t, map[string]int64{"fiction": 100, "poetry": 50, "drama": 0}, norms)
}

func TestCompileFreqResultManateeNorms(t *testing.T) {
	freqs := &mango.Freqs{
		Words: []string{"fiction", "news"},
		Freqs: []int64{2, 1},
		Norms: []int64{1000, 0},
	}
	ans, err := CompileFreqResult(freqs, 1e6, 10, nil, true)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), ans[0].Base)
	assert.InDelta(t, 2000.0, ans[0].IPM, 0.01)
	assert.Equal(t, int64(1e6), ans[1].Base) // no norm => corpus size
	ans, err = CompileFreqResult(freqs, 1e6, 10, nil, false)
	require.NoError(t, err)
	assert.Equal(t, int64(1e6), ans[0].Base)
}
