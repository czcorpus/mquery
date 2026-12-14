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

package results

import (
	"encoding/json"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/rdb"
	"math"
	"slices"

	"github.com/czcorpus/mquery-common/concordance"
	"github.com/czcorpus/mquery-common/corp"
	"github.com/rs/zerolog/log"
)

type FreqDistribItemList []*FreqDistribItem

// Cut makes the list at most maxItems long (i.e. in case
// the list is shorter, no error is triggered)
func (flist FreqDistribItemList) Cut(maxItems int) FreqDistribItemList {
	if len(flist) > maxItems {
		return flist[:maxItems]
	}
	return flist
}

// BinAsDataSeries groups time-series items based on the provided toInt function converting
// values (e.g. calendar dates) to ints so we can sort them.
func (flist FreqDistribItemList) BinAsDataSeries(toInt func(string) (int, error), analysisWindowSize int) FreqDistribItemList {
	if len(flist) < 5 {
		return flist
	}
	if analysisWindowSize <= 1 {
		panic("BinAsDataSeries - analysisWindowSize must be > 1")
	}

	dates := make([]binData, len(flist))
	for i, item := range flist {
		idx, err := toInt(item.Word)
		if err != nil {
			log.Error().
				Err(err).
				Str("value", item.Word).
				Msg("failed to process data item during data series binning")
			return flist
		}
		dates[i] = binData{
			dateBucket: idx,
			freq:       item.Freq,
			base:       item.Base,
			label:      item.Word,
		}
	}
	slices.SortFunc(
		dates,
		func(d1, d2 binData) int {
			return d1.dateBucket - d2.dateBucket
		},
	)

	movingZScores := bdMovingZScores(dates, analysisWindowSize)
	var maxZScore float64

	for _, item := range movingZScores {
		maxZScore = max(maxZScore, math.Abs(item))
	}

	// here is a heuristic for automatic binning:
	//
	// too many zero values => less detailed view
	numBins := len(flist)
	numZero := bdNumZeroFreq(dates)
	if numBins > 10 {
		if maxZScore < 2.5 {
			if numZero > len(dates)/10 {
				numBins = int(math.Ceil(float64(len(flist)) / 10))

			} else {
				numBins = int(math.Ceil(float64(len(flist)) / 5))
			}

		} else if maxZScore < 3.5 {
			numBins = int(math.Ceil(float64(len(flist)) / 3))
		}
	}
	itemsPerBin := int(math.RoundToEven(float64(len(flist)) / float64(numBins)))

	log.Debug().
		Int("totalItems", len(flist)).
		Int("numBins", numBins).
		Int("numZero", numZero).
		Int("itemsPerBin", itemsPerBin).
		Float64("maxZScore", maxZScore).
		Msg("determined num of bins for BinAsDataSeries")

	result := make(FreqDistribItemList, 0, len(dates))
	var currBin binData
	var totalFreq float64
	for i, item := range dates {
		totalFreq += float64(item.freq)
		currBin.base += item.base
		currBin.freq += item.freq
		currBin.numGrouped++
		if currBin.label == "" {
			currBin.label = item.label
		}
		if (i+1)%itemsPerBin == 0 {
			result = append(result, &FreqDistribItem{
				Word: currBin.label,
				Freq: currBin.freq,
				IPM:  float32(currBin.freq) / float32(currBin.base) * 1e6,
				Base: currBin.base,
			})
			currBin = binData{}
		}
	}
	if currBin.freq > 0 {
		result = append(result, &FreqDistribItem{
			Word: currBin.label,
			Freq: currBin.freq,
			IPM:  float32(currBin.freq) / float32(currBin.base) * 1e6,
			Base: currBin.base,
		})
	}
	return result
}

// AlwaysAsList returns an empty list in case the original
// value is nil.
func (flist FreqDistribItemList) AlwaysAsList() []*FreqDistribItem {
	if flist != nil {
		return flist
	}
	return []*FreqDistribItem{}
}

type FreqDistribItem struct {
	Word string  `json:"word"`
	Freq int64   `json:"freq"`
	Base int64   `json:"base"`
	IPM  float32 `json:"ipm"`
	// Values contains values of individual levels for multi-level
	// criteria (nil otherwise); used by /freqs-ml
	Values []string `json:"-"`
}

type WordFormsItem struct {
	Lemma    string              `json:"lemma"`
	Sublemma string              `json:"sublemma,omitempty"`
	POS      string              `json:"pos"`
	Forms    FreqDistribItemList `json:"forms"`
}

// ----

type FreqDistribResponse struct {
	ConcSize         int64               `json:"concSize"`
	CorpusSize       int64               `json:"corpusSize"`
	SubcSize         int64               `json:"subcSize,omitempty"`
	Freqs            FreqDistribItemList `json:"freqs"`
	Fcrit            string              `json:"fcrit"`
	ExamplesQueryTpl string              `json:"examplesQueryTpl,omitempty"`
	ResultType       rdb.ResultType      `json:"resultType"`
	Error            error               `json:"error,omitempty"`
} // @name Freq

// FreqsMLItem is a single item of a multi-level frequency distribution
type FreqsMLItem struct {
	// Values contains a value for each frequency level
	Values []string `json:"values"`
	Freq   int64    `json:"freq"`
	// Base is the size of the (sub)corpus or, in case the first level
	// is a structural attribute, the size (in tokens) of all the structures
	// with the respective value
	Base int64   `json:"base"`
	IPM  float32 `json:"ipm"`
} // @name FreqsMLItem

// FreqsMLResponse is a response of the /freqs-ml action
type FreqsMLResponse struct {
	ConcSize   int64          `json:"concSize"`
	CorpusSize int64          `json:"corpusSize"`
	SubcSize   int64          `json:"subcSize,omitempty"`
	Fcrit      string         `json:"fcrit"`
	Items      []FreqsMLItem  `json:"items"`
	ResultType rdb.ResultType `json:"resultType"`
} // @name FreqsMLResponse

type FreqDistrib struct {

	// ConcSize represents number of matching concordance rows
	ConcSize int64 `json:"concSize"`

	// CorpusSize is always equal to the whole corpus size
	// (even if we work with a subcorpus)
	CorpusSize int64 `json:"corpusSize"`

	// SubcSize shows a subcorpus size in case a subcorpus
	// is involved
	SubcSize int64 `json:"subcSize,omitempty"`

	Freqs FreqDistribItemList `json:"freqs"`

	// ConcCacheStatus describes the concordance file cache usage
	// (it is exported via an HTTP header, not in the JSON body)
	ConcCacheStatus string `json:"-"`

	// Fcrit a Manatee-encoded freq. criterion used with
	// this result. This is mostly useful (as an info for
	// a client) in case a default criterion is applied.
	Fcrit string `json:"fcrit"`

	// ExamplesQueryTpl provides a (CQL) query template
	// for obtaining examples matching words from the `Freqs`
	// atribute (one by one).
	ExamplesQueryTpl string `json:"examplesQueryTpl,omitempty"`

	Error error `json:"error,omitempty"`
}

func (res FreqDistrib) Err() error {
	return res.Error
}

func (res FreqDistrib) Type() rdb.ResultType {
	return rdb.ResultTypeFreqs
}

func (res *FreqDistrib) MarshalJSON() ([]byte, error) {
	return json.Marshal(FreqDistribResponse{
		ConcSize:         res.ConcSize,
		CorpusSize:       res.CorpusSize,
		SubcSize:         res.SubcSize,
		Freqs:            res.Freqs.AlwaysAsList(),
		Fcrit:            res.Fcrit,
		ExamplesQueryTpl: res.ExamplesQueryTpl,
		ResultType:       res.Type(),
		Error:            res.Error,
	})
}

func (res *FreqDistrib) FindItem(w string) *FreqDistribItem {
	for _, v := range res.Freqs {
		if v.Word == w {
			return v
		}
	}
	return nil
}

func (res *FreqDistrib) MergeWith(other *FreqDistrib) {
	res.ConcSize += other.ConcSize
	res.CorpusSize = other.CorpusSize // always the same value but to resolve possible initial 0
	res.ExamplesQueryTpl = ""         // we cannot merge two CQL queries so we remove it
	for _, v2 := range other.Freqs {
		v1 := res.FindItem(v2.Word)
		if v1 != nil {
			v1.Freq += v2.Freq
			v1.IPM = float32(v1.Freq) / float32(v1.Base) * 1e6

		} else {
			// orig IPM should be OK for the first item so no need to set it here
			res.Freqs = append(res.Freqs, v2)
		}
	}
}

// ----

type ConcSizeResponse struct {
	Total int64   `json:"total"`
	ARF   float64 `json:"arf"`
	// IPM is relative to the subcorpus size if a subcorpus is involved
	IPM float64 `json:"ipm"`
	// CorpusSize is always the whole corpus size
	CorpusSize int64 `json:"corpusSize"`
	// SubcSize is the subcorpus size (only if a subcorpus is involved)
	SubcSize   int64          `json:"subcSize,omitempty"`
	ResultType rdb.ResultType `json:"resultType"`
	Error      error          `json:"error,omitempty"`
} // @name ConcSize

type ConcSize struct {
	Total      int64   `json:"total"`
	ARF        float64 `json:"arf"`
	CorpusSize int64   `json:"corpusSize"`
	// SubcSize is the subcorpus size in case a subcorpus is involved
	SubcSize int64 `json:"subcSize,omitempty"`
	Error    error `json:"error,omitempty"`

	// ConcCacheStatus describes the concordance file cache usage
	// (it is exported via an HTTP header, not in the JSON body)
	ConcCacheStatus string `json:"-"`
}

// searchSize returns the size of the searched (sub)corpus
func searchSize(corpusSize, subcSize int64) int64 {
	if subcSize > 0 {
		return subcSize
	}
	return corpusSize
}

func (res ConcSize) Err() error {
	return res.Error
}

func (res ConcSize) Type() rdb.ResultType {
	return rdb.ResultTypeConcSize
}

func (res *ConcSize) MarshalJSON() ([]byte, error) {
	var ipm float64
	if size := searchSize(res.CorpusSize, res.SubcSize); size > 0 {
		ipm = float64(res.Total) / float64(size) * 1000000
	}
	return json.Marshal(
		ConcSizeResponse{
			Total:      res.Total,
			ARF:        rdb.NormRound(res.ARF),
			IPM:        rdb.NormRound(ipm),
			CorpusSize: res.CorpusSize,
			SubcSize:   res.SubcSize,
			ResultType: res.Type(),
			Error:      res.Error,
		},
	)
}

// ----

type CollocationsResponse struct {
	Corpname   string              `json:"corpname"`
	CorpusSize int64               `json:"corpusSize"`
	ConcSize   int64               `json:"concSize"`
	SubcSize   int64               `json:"subcSize,omitempty"`
	Colls      []*mango.GoCollItem `json:"colls"`
	ResultType rdb.ResultType      `json:"resultType"`
	Measure    string              `json:"measure"`
	SrchRange  [2]int              `json:"srchRange"`
	Error      error               `json:"error,omitempty"`
} // @name Collocations

type Collocations struct {
	ConcSize   int64
	Corpname   string
	CorpusSize int64
	SubcSize   int64
	Colls      []*mango.GoCollItem
	Measure    string
	SrchRange  [2]int
	Error      error

	// ConcCacheStatus describes the concordance file cache usage
	// (it is exported via an HTTP header, not in the JSON body)
	ConcCacheStatus string `json:"-"`
}

func (res Collocations) Err() error {
	return res.Error
}

func (res Collocations) Type() rdb.ResultType {
	return rdb.ResultTypeCollocations
}

func (res *Collocations) MarshalJSON() ([]byte, error) {
	colls := res.Colls
	if colls == nil {
		colls = []*mango.GoCollItem{}
	}
	return json.Marshal(
		CollocationsResponse{
			ConcSize:   res.ConcSize,
			Corpname:   res.Corpname,
			CorpusSize: res.CorpusSize,
			SubcSize:   res.SubcSize,
			Colls:      colls,
			ResultType: res.Type(),
			Measure:    res.Measure,
			SrchRange:  res.SrchRange,
			Error:      res.Error,
		},
	)
}

// ----

type CollFreqData struct {
	Error error `json:"error,omitempty"`
}

func (res CollFreqData) Err() error {
	return res.Error
}

func (res CollFreqData) Type() rdb.ResultType {
	return rdb.ResultTypeCollFreqData
}

// ----

type ConcordanceResponse struct {
	Lines    []concordance.Line `json:"lines"`
	ConcSize int                `json:"concSize"`
	Corpname string             `json:"corpname"`
	// CorpusSize is always the whole corpus size
	CorpusSize int `json:"corpusSize"`
	// SubcSize is the subcorpus size (only if a subcorpus is involved)
	SubcSize int `json:"subcSize,omitempty"`
	// IPM is relative to the subcorpus size if a subcorpus is involved
	IPM        float64        `json:"ipm"`
	ResultType rdb.ResultType `json:"resultType"`
	Error      error          `json:"error,omitempty"`
}

type ConcordanceLines []concordance.Line

func (cl ConcordanceLines) alwaysAsList() ConcordanceLines {
	if cl == nil {
		return []concordance.Line{}
	}
	return cl
}

// @name Concordance
type Concordance struct {
	Lines ConcordanceLines

	// KWICLines are filled instead of Lines if lines in Manatee's
	// KWICLines form are requested
	KWICLines []mango.KWICLine

	// AlignedCorpora are aligned corpora which are part of the concordance
	// (filled only along with KWICLines)
	AlignedCorpora []string

	ConcSize   int
	Corpname   string
	CorpusSize int
	// SubcSize is the subcorpus size in case a subcorpus is involved
	SubcSize int
	IPM      float64
	Error    error

	// ConcCacheStatus describes the concordance file cache usage
	// (it is exported via an HTTP header, not in the JSON body)
	ConcCacheStatus string `json:"-"`

	// Unfinished is true for an incomplete concordance which is still
	// being calculated (see rdb.ConcordanceArgs.Async); ConcSize
	// is the current size in such case
	Unfinished bool
}

func (res Concordance) Err() error {
	return res.Error
}

func (res Concordance) Type() rdb.ResultType {
	return rdb.ResultTypeConcordance
}

func (res Concordance) MarshalJSON() ([]byte, error) {
	return json.Marshal(
		ConcordanceResponse{
			Lines:      res.Lines.alwaysAsList(),
			ConcSize:   res.ConcSize,
			Corpname:   res.Corpname,
			CorpusSize: res.CorpusSize,
			SubcSize:   res.SubcSize,
			IPM:        res.ipm(),
			ResultType: res.Type(),
			Error:      res.Error,
		},
	)
}

// KWICLinesResponse is a concordance with lines in Manatee's KWICLines form
type KWICLinesResponse struct {
	Lines      []mango.KWICLine `json:"lines"`
	ConcSize   int              `json:"concSize"`
	Corpname   string           `json:"corpname"`
	CorpusSize int              `json:"corpusSize"`
	// SubcSize is the subcorpus size (only if a subcorpus is involved)
	SubcSize int `json:"subcSize,omitempty"`
	// IPM is relative to the subcorpus size if a subcorpus is involved
	IPM float64 `json:"ipm"`
	// AlignedCorpora are aligned corpora which are part of the concordance
	// (e.g. via `within corp2: [...]`)
	AlignedCorpora []string `json:"alignedCorpora"`
	// Finished is false for an incomplete concordance which is still being
	// calculated (see the `async` argument); concSize is the current size
	// in such case (see /conc-calc-status for the progress)
	Finished   bool           `json:"finished"`
	ResultType rdb.ResultType `json:"resultType"`
} // @name KWICLinesResponse

// AsKWICLinesResponse exports the concordance with lines
// in Manatee's KWICLines form
func (res Concordance) AsKWICLinesResponse() KWICLinesResponse {
	lines := res.KWICLines
	if lines == nil {
		lines = []mango.KWICLine{}
	}
	// note: gob (worker -> API server) decodes empty slices as nil
	nonNil := func(v []string) []string {
		if v == nil {
			return []string{}
		}
		return v
	}
	for i := range lines {
		lines[i].Left = nonNil(lines[i].Left)
		lines[i].KWIC = nonNil(lines[i].KWIC)
		lines[i].Right = nonNil(lines[i].Right)
		lines[i].Refs = nonNil(lines[i].Refs)
	}
	return KWICLinesResponse{
		Lines:          lines,
		ConcSize:       res.ConcSize,
		Corpname:       res.Corpname,
		CorpusSize:     res.CorpusSize,
		SubcSize:       res.SubcSize,
		Finished:       !res.Unfinished,
		IPM:            res.ipm(),
		AlignedCorpora: nonNil(res.AlignedCorpora),
		ResultType:     res.Type(),
	}
}

func (res Concordance) ipm() float64 {
	size := searchSize(int64(res.CorpusSize), int64(res.SubcSize))
	if size <= 0 {
		return 0
	}
	return float64(res.ConcSize) / float64(size) * 1e6
}

// --------

type CorpusInfo struct {
	Data  corp.Overview
	Error error
}

func (res CorpusInfo) Err() error {
	return res.Error
}

func (res CorpusInfo) Type() rdb.ResultType {
	return rdb.ResultTypeCorpusInfo

}

func (res CorpusInfo) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Data       corp.Overview  `json:"data"`
		ResultType rdb.ResultType `json:"resultType"`
		Error      error          `json:"error,omitempty"`
	}{
		Data:       res.Data,
		ResultType: res.Type(),
		Error:      res.Error,
	})
}

// -----------------

// ConcDistribution describes positions of concordance lines within
// equally sized parts (bins) of a corpus
type ConcDistribution struct {
	// Begs contains (for each bin) an index of the first concordance
	// line located in the bin (0 if there is none) - as provided by Manatee
	Begs []int64 `json:"begs"`
	// Freqs contains numbers of concordance lines in the bins
	Freqs    []int64 `json:"freqs"`
	ConcSize int64   `json:"concSize"`
	// ConcCacheStatus describes the concordance file cache usage
	// (it is exported via an HTTP header, not in JSON)
	ConcCacheStatus string `json:"-"`
	Error           error  `json:"error,omitempty"`
}

func (res ConcDistribution) Err() error {
	return res.Error
}

func (res ConcDistribution) Type() rdb.ResultType {
	return rdb.ResultTypeConcDistribution
}

// -----------------

// CorpRegions contains raw contents of corpus regions (alternating strings
// and their classes) and values of reference attributes at a position
type CorpRegions struct {
	Regions [][]string        `json:"regions"`
	Refs    map[string]string `json:"refs"`
	Error   error             `json:"error,omitempty"`
}

func (res CorpRegions) Err() error {
	return res.Error
}

func (res CorpRegions) Type() rdb.ResultType {
	return rdb.ResultTypeCorpRegions
}

// -----------------

// CreateSubcorpus describes a newly created saved subcorpus
type CreateSubcorpus struct {
	// Empty is true if no position matched the subcorpus specification
	// (no subcorpus has been created in such case)
	Empty     bool  `json:"empty"`
	Size      int64 `json:"size"`
	NumRanges int64 `json:"numRanges"`
	Error     error `json:"error,omitempty"`
}

func (res CreateSubcorpus) Err() error {
	return res.Error
}

func (res CreateSubcorpus) Type() rdb.ResultType {
	return rdb.ResultTypeCreateSubcorpus
}

// -----------------

// CorpusRegistry contains corpus configuration values (registry file items)
type CorpusRegistry struct {
	Registry map[string]string `json:"registry"`
	Error    error             `json:"error,omitempty"`
}

func (res CorpusRegistry) Err() error {
	return res.Error
}

func (res CorpusRegistry) Type() rdb.ResultType {
	return rdb.ResultTypeCorpusRegistry
}

func (res CorpusRegistry) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Registry   map[string]string `json:"registry"`
		ResultType rdb.ResultType    `json:"resultType"`
		Error      error             `json:"error,omitempty"`
	}{
		Registry:   res.Registry,
		ResultType: res.Type(),
		Error:      res.Error,
	})
}

// ----------------------------

type TextTypeNorms struct {
	Sizes map[string]int64 `json:"sizes"`
	Error error            `json:"error,omitempty"`
}

func (res TextTypeNorms) Err() error {
	return res.Error
}

func (res TextTypeNorms) Type() rdb.ResultType {
	return rdb.ResultTypeTextTypeNorms
}

func (res TextTypeNorms) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Sizes      map[string]int64 `json:"sizes"`
		ResultType rdb.ResultType   `json:"resultType"`
		Error      error            `json:"error,omitempty"`
	}{
		Sizes:      res.Sizes,
		ResultType: res.Type(),
		Error:      res.Error,
	})
}

// ----------------------------

type TokenContext struct {
	Context concordance.Line `json:"context"`
	Error   error            `json:"error,omitempty"`
}

func (res TokenContext) Err() error {
	return res.Error
}

func (res TokenContext) Type() rdb.ResultType {
	return rdb.ResultTypeTokenContext
}

func (res TokenContext) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Context    concordance.Line `json:"context"`
		ResultType rdb.ResultType   `json:"resultType"`
		Error      error            `json:"error,omitempty"`
	}{
		Context:    res.Context,
		ResultType: res.Type(),
		Error:      res.Error,
	})
}

// ---------------------------------

type TextTypesAvailValues struct {
	Attributes []mango.GoStructAttr
	Error      error
}

func (res TextTypesAvailValues) Err() error {
	return res.Error
}

func (res TextTypesAvailValues) Type() rdb.ResultType {
	return rdb.ResultTypeTextTypesAvailValues
}

func (res TextTypesAvailValues) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Attributes []mango.GoStructAttr `json:"attributes"`
		ResultType rdb.ResultType       `json:"resultType"`
		Error      error                `json:"error,omitempty"`
	}{
		Attributes: res.Attributes,
		ResultType: res.Type(),
		Error:      res.Error,
	})
}

// ---------------------------------

type WordListResponse struct {
	Items []mango.WordListItem `json:"items"`

	// TotalTypes is the number of all the values matching the pattern and
	// frequency limits (i.e. including the ones cut by maxItems)
	TotalTypes int64 `json:"totalTypes"`

	// TotalFreq is the sum of frequencies of all the matching values
	TotalFreq  int64          `json:"totalFreq"`
	Attr       string         `json:"attr"`
	SortBy     string         `json:"sortBy"`
	ResultType rdb.ResultType `json:"resultType"`
	Error      string         `json:"error,omitempty"`
} // @name WordList

type WordList struct {
	Items      []mango.WordListItem
	TotalTypes int64
	TotalFreq  int64
	Attr       string
	SortBy     string
	Error      error
}

func (res WordList) Err() error {
	return res.Error
}

func (res WordList) Type() rdb.ResultType {
	return rdb.ResultTypeWordList
}

func (res WordList) MarshalJSON() ([]byte, error) {
	var errStr string
	if res.Error != nil {
		errStr = res.Error.Error()
	}
	return json.Marshal(WordListResponse{
		Items:      res.Items,
		TotalTypes: res.TotalTypes,
		TotalFreq:  res.TotalFreq,
		Attr:       res.Attr,
		SortBy:     res.SortBy,
		ResultType: res.Type(),
		Error:      errStr,
	})
}

// -----

type KeywordsResponse struct {
	Items      []mango.KeywordItem `json:"items"`
	Attr       string              `json:"attr"`
	ScoreType  string              `json:"scoreType"`
	ResultType rdb.ResultType      `json:"resultType"`
	Error      string              `json:"error,omitempty"`
} // @name Keywords

type Keywords struct {
	Items     []mango.KeywordItem
	Attr      string
	ScoreType string
	Error     error
}

func (res Keywords) Err() error {
	return res.Error
}

func (res Keywords) Type() rdb.ResultType {
	return rdb.ResultTypeKeywords
}

func (res Keywords) MarshalJSON() ([]byte, error) {
	var errStr string
	if res.Error != nil {
		errStr = res.Error.Error()
	}
	items := res.Items
	if items == nil {
		items = []mango.KeywordItem{} // gob transfers an empty slice as nil
	}
	return json.Marshal(KeywordsResponse{
		Items:      items,
		Attr:       res.Attr,
		ScoreType:  res.ScoreType,
		ResultType: res.Type(),
		Error:      errStr,
	})
}
