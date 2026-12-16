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
	"github.com/czcorpus/mquery/corpus/infoload"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/merror"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"path/filepath"
	"strings"

	"github.com/czcorpus/cnc-gokit/fs"
	"github.com/czcorpus/mquery-common/concordance"
	"github.com/czcorpus/mquery-common/corp"
	"github.com/rs/zerolog/log"
)

func (w *Worker) corpusInfo(args rdb.CorpusInfoArgs) results.CorpusInfo {
	var ans results.CorpusInfo
	ans.Data = corp.Overview{Corpname: filepath.Base(args.CorpusPath)}
	t, err := fs.IsFile(args.CorpusPath)
	if err != nil {
		ans.Error = err
		return ans
	}
	if !t {
		ans.Error = merror.InputError{
			Msg: fmt.Sprintf("Invalid corpus path: %s", args.CorpusPath)}
		return ans
	}
	err = infoload.FillStructAndAttrs(args.CorpusPath, &ans.Data)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Data.Size, err = mango.GetCorpusSize(args.CorpusPath)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Data.Description, err = mango.GetCorpusConf(args.CorpusPath, "INFO")
	if err != nil {
		ans.Error = err
		return ans
	}
	return ans
}

func (w *Worker) freqDistrib(args rdb.FreqDistribArgs) results.FreqDistrib {
	ans := results.FreqDistrib{Freqs: []*results.FreqDistribItem{}}
	if args.MaxItems <= 0 {
		ans.Error = merror.InputError{
			Msg: "maxItems must be a positive number"}
		return ans
	}
	ccUsage, ccArgs := w.prepareConcCache(
		args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)
	freqs, err := mango.CalcFreqDist(
		args.CorpusPath, args.SubcPath, args.Ops, args.Crit, args.FreqLimit, ccArgs)
	ans.ConcCacheStatus = w.finishConcCache(ccUsage, freqs.ConcCache)
	if err != nil {
		ans.Error = err
		return ans
	}

	var norms map[string]int64
	if args.IsTextTypes {
		attr := extractAttrFromTTCrit(args.Crit)

		var ok bool
		if args.UseSubcNorms && args.SubcPath != "" {
			// (fast - no caching needed)
			norms, err = mango.GetSubcTextTypesNorms(args.CorpusPath, args.SubcPath, attr)
			if err != nil {
				ans.Error = err
				return ans
			}
			dropAbsentValues(norms, freqs.Words)

		} else if norms, ok = w.normsCache.Get(args.CorpusPath, attr); ok {
			log.Debug().
				Str("corp", args.CorpusPath).
				Str("attr", attr).
				Msg("norms cache hit")
		} else {
			var err error
			norms, err = mango.GetTextTypesNorms(args.CorpusPath, attr)
			if err != nil {
				ans.Error = err
			}
		}
	}
	mergedFreqs, err := CompileFreqResult(
		freqs, freqs.SubcSize, args.MaxItems, norms, args.UseManateeNorms)
	ans.Freqs = mergedFreqs
	ans.ConcSize = freqs.ConcSize
	ans.CorpusSize = freqs.CorpusSize
	if args.SubcPath != "" {
		ans.SubcSize = freqs.SubcSize
	}
	ans.Fcrit = args.Crit
	return ans
}

func (w *Worker) collocations(args rdb.CollocationsArgs) results.Collocations {
	var ans results.Collocations
	msr, err := mango.ImportCollMeasure(args.Measure)
	if err != nil {
		ans.Error = err
		return ans
	}
	ccUsage, ccArgs := w.prepareConcCache(
		args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)
	colls, err := mango.GetCollcations(
		args.CorpusPath,
		args.SubcPath,
		args.Ops,
		args.Attr,
		msr,
		args.SrchRange,
		args.MinFreq,
		args.MinCorpFreq,
		args.MaxItems,
		ccArgs,
	)
	ans.ConcCacheStatus = w.finishConcCache(ccUsage, colls.ConcCache)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Colls = colls.Colls
	ans.ConcSize = colls.ConcSize
	ans.CorpusSize = colls.CorpusSize
	ans.SubcSize = colls.SubcSize
	ans.Measure, err = mango.NormalizeCollMeasureName(args.Measure)
	if err != nil {
		extErr := fmt.Errorf("cannot export collocation measure identifier: %w", err)
		log.Error().Err(extErr).Send()
		if ans.Error == nil {
			ans.Error = extErr
		}
		ans.Measure = "??"
	}
	ans.SrchRange = args.SrchRange
	return ans
}

func (w *Worker) concSize(args rdb.ConcordanceArgs) results.ConcSize {
	var ans results.ConcSize
	ccUsage, ccArgs := w.prepareConcCache(
		args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)
	concSizeInfo, err := mango.GetConcSize(args.CorpusPath, args.SubcPath, args.Ops, ccArgs)
	ans.ConcCacheStatus = w.finishConcCache(ccUsage, concSizeInfo.ConcCache)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Total = concSizeInfo.Value
	ans.CorpusSize = concSizeInfo.CorpusSize
	if args.SubcPath != "" {
		ans.SubcSize = concSizeInfo.SearchSize
	}
	ans.ARF = concSizeInfo.ARF
	return ans
}

func (w *Worker) concordance(args rdb.ConcordanceArgs) results.Concordance {
	if args.KWICView != nil {
		return w.kwicLines(args)
	}
	ans := results.Concordance{
		Lines: []concordance.Line{},
	}
	if len(args.Attrs) == 0 {
		ans.Error = merror.InputError{Msg: "No positional attributes selected for the concordance"}
		return ans
	}
	var concEx mango.GoConcordance
	var err error
	ccUsage, ccArgs := w.prepareConcCache(
		args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)

	if args.CollQuery != "" {
		concEx, err = mango.GetConcordanceWithCollPhrase(
			args.CorpusPath,
			args.SubcPath,
			args.Ops,
			args.CollQuery,
			args.CollLftCtx,
			args.CollRgtCtx,
			args.Attrs,
			args.ShowStructs,
			args.ShowRefs,
			args.RowsOffset,
			args.MaxItems,
			args.MaxContext,
			args.Shuffle,
			args.ShuffleSeed(),
			args.ViewContextStruct,
			ccArgs,
		)

	} else {
		concEx, err = mango.GetConcordance(
			args.CorpusPath,
			args.SubcPath,
			args.Ops,
			args.Attrs,
			args.ShowStructs,
			args.ShowRefs,
			args.RowsOffset,
			args.MaxItems,
			args.MaxContext,
			args.Shuffle,
			args.ShuffleSeed(),
			args.ViewContextStruct,
			ccArgs,
		)
	}
	ans.ConcCacheStatus = w.finishConcCache(ccUsage, concEx.ConcCache)
	if err == mango.ErrRowsRangeOutOfConc {
		ans.Error = merror.InputError{Msg: "invalid rows range"}

	} else if opErr, ok := concops.AsOpError(err); ok {
		ans.Error = opErr
		return ans

	} else if err != nil {
		ans.Error = merror.InternalError{Msg: fmt.Sprintf("query %s: %s", args.AsDescription(), err.Error())}
		return ans
	}
	parser := concordance.NewLineParser(args.Attrs)
	ans.Lines = parser.Parse(concEx.Lines)
	if len(concEx.AlignedLines) > 0 {
		for i := range ans.Lines {
			parser.ParseAlignedLine(concEx.AlignedLines[i], &ans.Lines[i])
		}
	}
	ans.ConcSize = concEx.ConcSize
	ans.CorpusSize = concEx.CorpusSize
	if args.SubcPath != "" {
		ans.SubcSize = concEx.SearchSize
	}
	return ans
}

func (w *Worker) calcCollFreqData(args rdb.CalcCollFreqDataArgs) results.CollFreqData {
	for _, attr := range args.Attrs {
		err := mango.CompileSubcFreqs(args.CorpusPath, args.SubcPath, attr)
		if err != nil {
			return results.CollFreqData{Error: err}
		}
	}
	for _, strct := range args.Structs {
		err := w.tokenCoverage(args.MktokencovPath, args.SubcPath, args.CorpusPath, strct)
		if err != nil {
			return results.CollFreqData{Error: err}
		}
	}
	return results.CollFreqData{}
}

func (w *Worker) concDistribution(args rdb.ConcDistributionArgs) results.ConcDistribution {
	var ans results.ConcDistribution
	ccUsage, ccArgs := w.prepareConcCache(
		args.CorpusPath, args.SubcPath, args.Ops, args.ConcCacheTTL)
	distrib, err := mango.ConcDistribution(
		args.CorpusPath, args.SubcPath, args.Ops, args.Resolution, ccArgs)
	ans.ConcCacheStatus = w.finishConcCache(ccUsage, distrib.ConcCache)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Begs = distrib.Begs
	ans.Freqs = distrib.Freqs
	ans.ConcSize = distrib.ConcSize
	return ans
}

func (w *Worker) corpRegions(args rdb.CorpRegionsArgs) results.CorpRegions {
	var ans results.CorpRegions
	data, err := mango.GetCorpRegions(
		args.CorpusPath, args.Attrs, args.Structs, args.Regions, args.Refs, args.RefsPos)
	if err != nil {
		if strings.Contains(err.Error(), "AttrNotFound") {
			// an unknown attribute or structure provided by a user
			err = merror.InputError{Msg: err.Error()}
		}
		ans.Error = err
		return ans
	}
	ans.Regions = data.Regions
	ans.Refs = make(map[string]string, len(args.Refs))
	for i, ref := range args.Refs {
		ans.Refs[ref] = data.RefValues[i]
	}
	return ans
}

func (w *Worker) corpusRegistry(args rdb.CorpusRegistryArgs) results.CorpusRegistry {
	var ans results.CorpusRegistry
	ans.Registry, ans.Error = mango.GetCorpusRegistry(args.CorpusPath)
	return ans
}

func (w *Worker) textTypeNorms(args rdb.TextTypeNormsArgs) results.TextTypeNorms {
	var ans results.TextTypeNorms
	norms, ok := w.normsCache.Get(args.CorpusPath, args.StructAttr)
	if ok {
		log.Debug().
			Str("corp", args.CorpusPath).
			Str("attr", args.StructAttr).
			Msg("norms cache hit")
	} else {
		var err error
		norms, err = mango.GetTextTypesNorms(args.CorpusPath, args.StructAttr)
		if err != nil {
			ans.Error = err
			return ans
		}
		w.normsCache.Set(args.CorpusPath, args.StructAttr, norms)
	}
	ans.Sizes = norms
	return ans
}

// joinErrMsgs combines parsing error messages of multiple
// concordance regions into a single message
func joinErrMsgs(msgs ...string) string {
	nonEmpty := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if m != "" {
			nonEmpty = append(nonEmpty, m)
		}
	}
	return strings.Join(nonEmpty, "; ")
}

func (w *Worker) tokenContext(args rdb.TokenContextArgs) results.TokenContext {
	var ans results.TokenContext
	res1, err := mango.GetCorpRegion(
		args.CorpusPath,
		int64(max(0, args.Idx-args.LeftCtx)),
		int64(max(0, args.Idx)),
		args.Structs,
		args.Attrs,
	)
	if err != nil {
		ans.Error = err
		return ans
	}
	parser := concordance.NewLineParser(args.Attrs)
	tmp := parser.Parse([]string{res1.Text})
	if len(tmp) > 0 {
		ans.Context = tmp[0]
	}

	res2, err := mango.GetCorpRegion(
		args.CorpusPath,
		int64(args.Idx),
		int64(args.Idx+args.KWICLen),
		args.Structs,
		args.Attrs,
	)
	if err != nil {
		ans.Error = err
		return ans
	}
	tmp = parser.Parse([]string{res2.Text})
	if len(tmp) > 0 {
		for _, v := range tmp[0].Text {
			if vt, ok := v.(*concordance.Token); ok {
				vt.Strong = true
			}
		}
		ans.Context.Text = append(ans.Context.Text, tmp[0].Text...)
		ans.Context.ErrMsg = joinErrMsgs(ans.Context.ErrMsg, tmp[0].ErrMsg)
	}

	res3, err := mango.GetCorpRegion(
		args.CorpusPath,
		int64(args.Idx+args.KWICLen),
		int64(args.Idx+args.RightCtx+args.KWICLen),
		args.Structs,
		args.Attrs,
	)
	if err != nil {
		ans.Error = err
		return ans
	}
	tmp = parser.Parse([]string{res3.Text})
	if len(tmp) > 0 {
		ans.Context.Text = append(ans.Context.Text, tmp[0].Text...)
		ans.Context.ErrMsg = joinErrMsgs(ans.Context.ErrMsg, tmp[0].ErrMsg)
	}

	ans.Context.Ref = fmt.Sprintf("#%d", args.Idx)
	return ans
}

func (w *Worker) textTypesAvailValues(args rdb.TextTypesAvailValuesArgs) results.TextTypesAvailValues {
	var ans results.TextTypesAvailValues
	values, err := mango.GetStructAttrValues(args.CorpusPath, args.MaxValueListSize)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Attributes = make([]mango.GoStructAttr, 0, len(values))
	for _, v := range values {
		if !v.Truncated || !args.SkipTruncated {
			ans.Attributes = append(ans.Attributes, v)
		}
	}
	return ans
}

func (w *Worker) wordList(args rdb.WordListArgs) results.WordList {
	ans := results.WordList{
		Items:  []mango.WordListItem{},
		Attr:   args.Attr,
		SortBy: args.SortBy,
	}
	if args.MaxItems <= 0 {
		ans.Error = merror.InputError{Msg: "maxItems must be a positive number"}
		return ans
	}
	wl, err := mango.GetWordList(
		args.CorpusPath, args.SubcPath, args.Attr, args.Pattern, args.SortBy,
		args.MinFreq, args.MaxFreq, args.MaxItems,
		mango.WordListOpts{
			ExcludeNonWords: args.ExcludeNonWords,
			Include:         args.Include,
			Exclude:         args.Exclude,
			Complete:        args.Complete,
		},
	)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Items = wl.Items
	ans.TotalTypes = wl.TotalTypes
	ans.TotalFreq = wl.TotalFreq
	return ans
}

func (w *Worker) keywords(args rdb.KeywordsArgs) results.Keywords {
	ans := results.Keywords{
		Items:     []mango.KeywordItem{},
		Attr:      args.Attr,
		ScoreType: args.ScoreType,
	}
	if args.MaxItems <= 0 {
		ans.Error = merror.InputError{Msg: "maxItems must be a positive number"}
		return ans
	}
	items, err := mango.GetKeywords(mango.KeywordsOpts{
		CorpusPath:      args.CorpusPath,
		SubcPath:        args.SubcPath,
		RefCorpusPath:   args.RefCorpusPath,
		RefSubcPath:     args.RefSubcPath,
		Attr:            args.Attr,
		Pattern:         args.Pattern,
		MinFreq:         args.MinFreq,
		MaxFreq:         args.MaxFreq,
		ExcludeNonWords: args.ExcludeNonWords,
		MaxItems:        args.MaxItems,
		ScoreType:       args.ScoreType,
		FilterType:      args.FilterType,
		FilterMin:       args.FilterMin,
		FilterMax:       args.FilterMax,
	})
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Items = items
	return ans
}
