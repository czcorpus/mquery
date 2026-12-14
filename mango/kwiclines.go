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

package mango

// #include <stdlib.h>
// #include "mango.h"
import "C"

import (
	"strconv"
	"strings"
	"unsafe"

	"github.com/czcorpus/mquery/corpus/concops"
)

// KWICLine is a concordance line in Manatee's KWICLines form.
// Left, KWIC and Right contain alternating strings and their classes
// (e.g. "word", "{}", "<p>", "{strc}").
type KWICLine struct {
	Pos       int64    `json:"pos"`
	KWICLen   int64    `json:"kwiclen"`
	CtxBeg    int64    `json:"ctxbeg"`
	CtxEnd    int64    `json:"ctxend"`
	LineGroup int      `json:"linegroup"`
	Left      []string `json:"left"`
	KWIC      []string `json:"kwic"`
	Right     []string `json:"right"`
	Refs      []string `json:"refs"`
} // @name KWICLine

// KWICView specifies how KWICLines are created (all the values are
// in Manatee format; lists are comma-separated)
type KWICView struct {
	LeftCtx  string
	RightCtx string
	Attrs    string
	CtxAttrs string
	Structs  string
	Refs     string
	// AlignedCorpus - if set, lines of the aligned corpus are returned
	// (the corpus is added to the concordance if not already present)
	AlignedCorpus string
}

// CollFilter is a positive filter applied after a chain of operations
// (the legacy `coll` argument); an empty Query means "no filter"
type CollFilter struct {
	Query  string
	LftCtx int
	RgtCtx int
}

type GoKWICLines struct {
	Lines      []KWICLine
	ConcSize   int
	CorpusSize int
	SearchSize int
	ConcCache  ConcCacheInfo
	// AlignedCorpora are aligned corpora which are part of the concordance
	// (e.g. via `within corp2: [...]`)
	AlignedCorpora []string
}

// rawStrVectorToSlice converts a C++ vector<string> without any
// normalization of the values (unlike StrVectorToSlice)
func rawStrVectorToSlice(v C.MVector) []string {
	if v == nil {
		return []string{}
	}
	size := int(C.str_vector_get_size(v))
	ans := make([]string, size)
	for i := 0; i < size; i++ {
		ans[i] = C.GoString(C.str_vector_get_element(v, C.int(i)))
	}
	return ans
}

// GetKWICLines returns concordance lines [fromLine, fromLine + maxItems)
// in Manatee's KWICLines form
func GetKWICLines(
	corpusPath, subcPath string,
	ops []concops.Op,
	coll CollFilter,
	view KWICView,
	fromLine, maxItems int,
	shuffle bool,
	shuffleSeed uint64,
	cache ConcCacheArgs,
) (GoKWICLines, error) {
	if fromLine < 0 {
		panic("GetKWICLines - invalid fromLine value")
	}
	if maxItems < 0 {
		panic("GetKWICLines - invalid maxItems value")
	}
	var cs cStrings
	defer cs.free()
	ans := C.conc_kwiclines(
		cs.new(corpusPath),
		cs.new(subcPath),
		concSpecToC(ops, &cs),
		cs.new(coll.Query),
		cs.new(strconv.Itoa(coll.LftCtx)),
		cs.new(strconv.Itoa(coll.RgtCtx)),
		cs.new(view.LeftCtx),
		cs.new(view.RightCtx),
		cs.new(view.Attrs),
		cs.new(view.CtxAttrs),
		cs.new(view.Structs),
		cs.new(view.Refs),
		cs.new(view.AlignedCorpus),
		C.longlong(fromLine),
		C.longlong(maxItems),
		boolToCInt(shuffle),
		C.ulonglong(shuffleSeed),
		cache.toC(&cs))
	ret := GoKWICLines{
		ConcSize:   int(ans.concSize),
		CorpusSize: int(ans.corpusSize),
		SearchSize: int(ans.searchSize),
		ConcCache:  importConcCacheInfo(ans.concCache),
		Lines:      []KWICLine{},
	}
	if ans.alignedCorpora != nil {
		if v := C.GoString(ans.alignedCorpora); v != "" {
			ret.AlignedCorpora = strings.Split(v, ",")
		}
		C.free(unsafe.Pointer(ans.alignedCorpora))
	}
	if ans.err != nil {
		if ans.errorCode == 1 {
			C.free(unsafe.Pointer(ans.err))
			return ret, ErrRowsRangeOutOfConc
		}
		return ret, importErr(ans.err, ans.errOp, ans.errOpKind)
	}
	if ans.lines == nil || ans.size == 0 {
		return ret, nil
	}
	defer C.kwiclines_free(ans.lines, C.int(ans.size))
	items := unsafe.Slice(ans.lines, int(ans.size))
	ret.Lines = make([]KWICLine, len(items))
	for i, item := range items {
		ret.Lines[i] = KWICLine{
			Pos:       int64(item.pos),
			KWICLen:   int64(item.kwiclen),
			CtxBeg:    int64(item.ctxbeg),
			CtxEnd:    int64(item.ctxend),
			LineGroup: int(item.linegroup),
			Left:      rawStrVectorToSlice(item.left),
			KWIC:      rawStrVectorToSlice(item.kwic),
			Right:     rawStrVectorToSlice(item.right),
			Refs:      rawStrVectorToSlice(item.refs),
		}
	}
	return ret, nil
}
