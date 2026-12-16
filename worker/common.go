// Copyright 2023 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2023 Institute of the Czech National Corpus,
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
	"fmt"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/merror"
	"github.com/czcorpus/mquery/rdb/results"
	"slices"
	"sort"
	"strings"
)

// CompileFreqResult merges three vectors holding words, freqs and norms
// (as provided by Manatee), sorts the values and returns at most
// maxItems.
// The order is deterministic: by frequency (descending), then by value.
// If useManateeNorms is true (and no text type norms are provided), nonzero
// norms provided by Manatee are used instead of corpSize.
// Please note that the function sorts the frequency results in RAM so it
// may be quite demanding based on corpus size and underlying concordance.
func CompileFreqResult(
	freqs *mango.Freqs,
	corpSize int64,
	maxItems int,
	norms map[string]int64,
	useManateeNorms bool,
) ([]*results.FreqDistribItem, error) {
	ans := make([]*results.FreqDistribItem, 0, len(freqs.Freqs))
	isTT := len(norms) > 0
	presentValues := make(map[string]bool)
	for i := range freqs.Freqs {
		var norm int64
		if isTT {
			var ok bool
			norm, ok = norms[freqs.Words[i]]
			if !ok {
				return ans, fmt.Errorf("cannot find norm for `%s`", freqs.Words[i])
			}

		} else if useManateeNorms && i < len(freqs.Norms) && freqs.Norms[i] > 0 {
			norm = freqs.Norms[i]

		} else {
			norm = corpSize
		}
		if norm > 0 {
			item := &results.FreqDistribItem{
				Freq: freqs.Freqs[i],
				Base: norm,
				IPM:  float32(freqs.Freqs[i]) / float32(norm) * 1e6,
				Word: freqs.Words[i],
			}
			if freqs.Levels != nil {
				item.Values = freqs.Levels[i]
			}
			ans = append(ans, item)
			presentValues[freqs.Words[i]] = true
		}
	}
	// zero-frequency values are appended in a fixed (alphabetical) order
	// as map iteration order is random
	zeroValues := make([]string, 0, len(norms))
	for nName := range norms {
		if !presentValues[nName] {
			zeroValues = append(zeroValues, nName)
		}
	}
	slices.Sort(zeroValues)
	for _, nName := range zeroValues {
		ans = append(
			ans,
			&results.FreqDistribItem{
				Freq: 0,
				Base: norms[nName],
				IPM:  0.0,
				Word: nName,
			},
		)
	}
	lenLimit := len(ans)
	if maxItems < lenLimit {
		lenLimit = maxItems
	}
	// Items with the same frequency keep Manatee's order (which is deterministic).
	// This is the same order KonText's legacy backend produces (a stable sort
	// of Manatee's frequency distribution) so paginated results are identical.
	sort.SliceStable(ans, func(i, j int) bool {
		return ans[i].Freq > ans[j].Freq
	})
	return ans[:lenLimit], nil
}

// dropAbsentValues removes text types with zero size (i.e. the ones not present
// in a subcorpus) so they are not listed among zero-frequency values.
// Values found in a frequency distribution (`words`) are always kept.
func dropAbsentValues(norms map[string]int64, words []string) {
	found := make(map[string]bool, len(words))
	for _, w := range words {
		found[w] = true
	}
	for v, size := range norms {
		if size == 0 && !found[v] {
			delete(norms, v)
		}
	}
}

func extractAttrFromTTCrit(crit string) string {
	tmp := strings.Split(crit, " ")
	return tmp[0]
}

func wrapError(err error) error {
	switch err.(type) {
	case merror.InputError, merror.RecoveredError, merror.TimeoutError, *merror.InternalError,
		*concops.OpError:
		return err
	default:
		return merror.InternalError{Msg: err.Error()}
	}
}
