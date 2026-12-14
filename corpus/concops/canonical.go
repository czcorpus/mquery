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

package concops

import (
	"encoding/json"
	"strings"
)

// canonicalPrefix marks (and versions) the canonical form so that
// it cannot be confused with a plain CQL query
const canonicalPrefix = "ops1\x00"

// canonicalOp returns a representation of an operation with a fixed
// order of items and defaults applied which contains only data
// affecting the resulting concordance.
func canonicalOp(op Op) []any {
	switch op.Op {
	case OpQuery:
		return []any{op.Op, op.Q, op.DefaultAttr}
	case OpFilter:
		return []any{
			op.Op, op.Positive != nil && *op.Positive, op.Q, op.From, op.To,
			op.EffectiveRank(), op.ExcludeKwic,
		}
	case OpSort:
		// Manatee works with the encoded criterion anyway
		return []any{op.Op, SortCrit(op.Levels)}
	case OpSample:
		return []any{op.Op, op.Size}
	case OpShuffle:
		var seed uint64
		if op.Seed != nil {
			seed = *op.Seed
		}
		return []any{op.Op, seed}
	case OpFirstInStruct:
		return []any{op.Op, op.Struct}
	case OpSwapKwicColl:
		return []any{op.Op, op.Coll}
	case OpFilterAligned, OpSwitchAligned:
		return []any{op.Op, op.Corpus}
	default:
		return []any{op.Op}
	}
}

// Canonical returns a canonical form of a chain. Two chains
// producing the same concordance (as far as their encoding is
// concerned) have the same canonical form.
func Canonical(ops []Op) string {
	items := make([][]any, len(ops))
	for i, op := range ops {
		items[i] = canonicalOp(op)
	}
	var buff strings.Builder
	enc := json.NewEncoder(&buff)
	enc.SetEscapeHTML(false)
	enc.Encode(items) // cannot fail for the types used above
	return strings.TrimSuffix(buff.String(), "\n")
}

// CacheQuery returns a string identifying a concordance defined by
// the chain to be used as the `query` part of a concordance cache key.
// For a plain query, the query itself is returned so concordances
// cached before chains were introduced remain valid.
func CacheQuery(ops []Op) string {
	if IsPlainQuery(ops) {
		return ops[0].Q
	}
	return canonicalPrefix + Canonical(ops)
}

// PrefixCacheQueries returns CacheQuery values for all prefixes
// of the chain, starting with the longest one (= the whole chain).
// At most maxItems values are returned (maxItems <= 0 means no limit);
// the base query (the shortest prefix) is always included as it is the
// most likely one to be cached.
func PrefixCacheQueries(ops []Op, maxItems int) []string {
	n := len(ops)
	if maxItems <= 0 || maxItems > n {
		maxItems = n
	}
	ans := make([]string, 0, maxItems)
	for i := n; i > 0 && len(ans) < maxItems-1; i-- {
		ans = append(ans, CacheQuery(ops[:i]))
	}
	if n > 0 {
		ans = append(ans, CacheQuery(ops[:1]))
	}
	return ans
}
