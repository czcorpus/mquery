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

// Package concops defines concordances described by a chain
// of operations (a query followed by filters, sorting, sampling,...).
// Each operation maps to a single Manatee call so that results
// are identical to other Manatee-based tools (e.g. KonText).
package concops

import (
	"fmt"
	"strings"
)

type OpType string // @name ConcOpType

const (
	OpQuery         OpType = "query"
	OpFilter        OpType = "filter"
	OpSort          OpType = "sort"
	OpSample        OpType = "sample"
	OpShuffle       OpType = "shuffle"
	OpRemoveNested  OpType = "removeNested"
	OpFirstInStruct OpType = "firstInStruct"
	OpSwapKwicColl  OpType = "swapKwicColl"
	OpFilterAligned OpType = "filterAligned"
	OpSwitchAligned OpType = "switchAligned"
)

// DefaultFilterRank is used for filters with unspecified rank
// (1 = the first occurrence of the filter query within the range)
const DefaultFilterRank = 1

// SortLevel is a single sorting criterion. Multiple levels
// are applied in their order (the first one has the highest priority).
type SortLevel struct {
	Attr       string `json:"attr"`
	IgnoreCase bool   `json:"ignoreCase,omitempty"`
	Retrograde bool   `json:"retrograde,omitempty"`
	// Ctx is a Manatee context position (e.g. `1>0`, `-1<0`)
	// or a range of such positions (`-3<0~-1<0`)
	Ctx string `json:"ctx"`
} // @name ConcSortLevel

// Op is a single concordance operation. Only fields related
// to the operation type (`Op`) are relevant, the rest is ignored
// (and rejected by Validate if set).
type Op struct {
	Op OpType `json:"op"`

	// Q is a CQL query (query, filter)
	Q string `json:"q,omitempty"`

	// DefaultAttr is an attribute used for query parts without
	// an explicit attribute (query); it applies also to subsequent
	// filter queries
	DefaultAttr string `json:"defaultAttr,omitempty"`

	// Positive - true for a positive filter, false for a negative one (filter)
	Positive *bool `json:"positive,omitempty"`

	// From and To define a search range of a filter in Manatee
	// context position format (e.g. `-3<0`, `1>0`, `-1:s`)
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`

	// Rank specifies which occurrence of the filter query within
	// the range is considered (1 = first, -1 = last); 0 means default (filter)
	Rank int `json:"rank,omitempty"`

	// ExcludeKwic - if true, KWIC is not searched by the filter (filter)
	ExcludeKwic bool `json:"excludeKwic,omitempty"`

	// Levels are sorting criteria (sort)
	Levels []SortLevel `json:"levels,omitempty"`

	// Size is a required number of lines (sample)
	Size int64 `json:"size,omitempty"`

	// Seed is a random seed (shuffle); required so that
	// replaying the chain always produces the same order
	Seed *uint64 `json:"seed,omitempty"`

	// Struct is a structure name (firstInStruct)
	Struct string `json:"struct,omitempty"`

	// Coll is a collocation (filter) number (swapKwicColl)
	Coll int `json:"coll,omitempty"`

	// Corpus is an ID of an aligned corpus:
	//   - filterAligned removes lines without a respective aligned segment
	//     in the corpus (KonText's `X` operation used for aligned corpora
	//     without a query)
	//   - switchAligned makes the aligned corpus the active one - subsequent
	//     operations, KWIC lines and statistics (freqs, colls) refer to it
	//     (KonText's `x-` operation; the KWIC of a line is the whole aligned
	//     segment)
	Corpus string `json:"corpus,omitempty"`
} // @name ConcOp

// EffectiveRank returns filter rank with the default applied
func (op Op) EffectiveRank() int {
	if op.Rank == 0 {
		return DefaultFilterRank
	}
	return op.Rank
}

// FromQuery creates a chain consisting of a single query
func FromQuery(q string) []Op {
	return []Op{{Op: OpQuery, Q: q}}
}

// IsPlainQuery tests whether the chain is just a query
// with no additional settings (i.e. the "classic" MQuery request)
func IsPlainQuery(ops []Op) bool {
	return len(ops) == 1 && ops[0].Op == OpQuery && ops[0].DefaultAttr == ""
}

// SortCrit creates a Manatee sorting criterion (e.g. `word/i 1>0 lemma -1<0`)
func SortCrit(levels []SortLevel) string {
	var ans strings.Builder
	for i, lev := range levels {
		if i > 0 {
			ans.WriteString(" ")
		}
		ans.WriteString(lev.Attr)
		if lev.IgnoreCase || lev.Retrograde {
			ans.WriteString("/")
			if lev.IgnoreCase {
				ans.WriteString("i")
			}
			if lev.Retrograde {
				ans.WriteString("r")
			}
		}
		ans.WriteString(" ")
		ans.WriteString(lev.Ctx)
	}
	return ans.String()
}

// Describe provides a short human-readable description of a chain
// (e.g. for logging)
func Describe(ops []Op) string {
	items := make([]string, len(ops))
	for i, op := range ops {
		switch op.Op {
		case OpQuery:
			items[i] = op.Q
		case OpFilter:
			items[i] = fmt.Sprintf("filter(%s)", op.Q)
		case OpSort:
			items[i] = fmt.Sprintf("sort(%s)", SortCrit(op.Levels))
		case OpSample:
			items[i] = fmt.Sprintf("sample(%d)", op.Size)
		case OpFirstInStruct:
			items[i] = fmt.Sprintf("firstInStruct(%s)", op.Struct)
		case OpSwapKwicColl:
			items[i] = fmt.Sprintf("swapKwicColl(%d)", op.Coll)
		case OpFilterAligned:
			items[i] = fmt.Sprintf("filterAligned(%s)", op.Corpus)
		case OpSwitchAligned:
			items[i] = fmt.Sprintf("switchAligned(%s)", op.Corpus)
		default:
			items[i] = string(op.Op)
		}
	}
	return strings.Join(items, " | ")
}
