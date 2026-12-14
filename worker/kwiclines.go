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
	"fmt"

	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/merror"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
)

// kwicLines calculates a concordance with lines in Manatee's KWICLines form
func (w *Worker) kwicLines(args rdb.ConcordanceArgs) results.Concordance {
	return w.kwicLinesFrom(args, "")
}

// kwicLinesFrom calculates a concordance with lines in Manatee's KWICLines form.
// If partialPath is set (a snapshot of a running asynchronous calculation),
// the snapshot is used unless a complete cached concordance is found.
func (w *Worker) kwicLinesFrom(args rdb.ConcordanceArgs, partialPath string) results.Concordance {
	ans := results.Concordance{KWICLines: []mango.KWICLine{}}
	var ccUsage concCacheUsage
	var ccArgs mango.ConcCacheArgs
	if partialPath != "" {
		// reading a snapshot of a running calculation (it must not be waited for)
		ccUsage, ccArgs = w.prepareConcCacheNoWait(
			args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)
		ccArgs.PartialPath = partialPath

	} else {
		ccUsage, ccArgs = w.prepareConcCache(
			args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)
	}
	view := args.KWICView
	lines, err := mango.GetKWICLines(
		args.CorpusPath,
		args.SubcPath,
		args.Ops,
		mango.CollFilter{Query: args.CollQuery, LftCtx: args.CollLftCtx, RgtCtx: args.CollRgtCtx},
		mango.KWICView{
			LeftCtx:  view.LeftCtx,
			RightCtx: view.RightCtx,
			Attrs:    view.Attrs,
			CtxAttrs: view.CtxAttrs,
			Structs:  view.Structs,
			Refs:     view.Refs,
			// note: the aligned corpus is resolved by Manatee via the registry
			AlignedCorpus: view.AlignedCorpus,
		},
		args.RowsOffset,
		args.MaxItems,
		args.Shuffle,
		args.ShuffleSeed(),
		ccArgs,
	)
	ans.ConcCacheStatus = w.finishConcCache(ccUsage, lines.ConcCache)
	if err == mango.ErrRowsRangeOutOfConc {
		ans.Error = merror.InputError{Msg: "invalid rows range"}
		return ans

	} else if opErr, ok := concops.AsOpError(err); ok {
		ans.Error = opErr
		return ans

	} else if err != nil {
		ans.Error = merror.InternalError{Msg: fmt.Sprintf("query %s: %s", args.AsDescription(), err.Error())}
		return ans
	}
	ans.Unfinished = lines.ConcCache.Status == mango.ConcCachePartial
	ans.KWICLines = lines.Lines
	ans.AlignedCorpora = lines.AlignedCorpora
	ans.ConcSize = lines.ConcSize
	ans.CorpusSize = lines.CorpusSize
	if args.SubcPath != "" {
		ans.SubcSize = lines.SearchSize
	}
	return ans
}
