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
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
)

const (
	DefaultWordListAttr     = "word"
	DefaultWordListMaxItems = 50
	MaxWordListItems        = 1000

	// MaxCompleteWordListItems is a safety limit of a complete word list
	MaxCompleteWordListItems = 10000000

	// maxWordListFilterValues is the max. number of `include` or `exclude` values
	maxWordListFilterValues = 100000
)

var wordListSortTypes = map[string]bool{"frq": true, "arf": true, "docf": true}

// wordListReq contains word list arguments (URL arguments for GET, JSON body for POST)
type wordListReq struct {
	// Pattern is a regular expression the attribute values must match
	Pattern string `json:"pattern"`
	// Attr is a positional attribute (default: word)
	Attr string `json:"attr"`
	// Subcorpus is an ID of a saved subcorpus
	Subcorpus string `json:"subcorpus"`
	// SortBy is a frequency type (frq, arf, docf)
	SortBy  string `json:"sortBy"`
	MinFreq int64  `json:"minFreq"`
	MaxFreq int64  `json:"maxFreq"`
	// MaxItems is a max. number of returned items (ignored for complete word lists)
	MaxItems int `json:"maxItems"`
	// ExcludeNonWords excludes values matching the corpus NONWORDRE (e.g. punctuation)
	ExcludeNonWords bool `json:"excludeNonWords"`
	// Include restricts the result to the listed values
	Include []string `json:"include"`
	// Exclude removes the listed values from the result
	Exclude []string `json:"exclude"`
	// Complete - if true, all the matching values are returned (instead of the most frequent
	// ones) in the attribute lexicon order and with exact frequencies (e.g. ARF is not truncated).
	// If `include` is used with the pattern `.*`, `.+` or empty, the values are returned in the `include`
	// order. This is the same as KonText's word lists.
	Complete bool `json:"complete"`
} // @name WordListRequest

func wordListReqFromURL(ctx *gin.Context) (wordListReq, error) {
	req := wordListReq{
		Pattern:   ctx.Query("pattern"),
		Attr:      ctx.Query("attr"),
		Subcorpus: ctx.Query("subcorpus"),
		SortBy:    ctx.Query("sortBy"),
		MinFreq:   1,
		MaxItems:  DefaultWordListMaxItems,
	}
	intArg := func(name string, dst *int64) error {
		if v := ctx.Query(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return fmt.Errorf("invalid `%s` value: %s", name, v)
			}
			*dst = n
		}
		return nil
	}
	maxItems := int64(req.MaxItems)
	for name, dst := range map[string]*int64{"minFreq": &req.MinFreq, "maxFreq": &req.MaxFreq, "maxItems": &maxItems} {
		if err := intArg(name, dst); err != nil {
			return req, err
		}
	}
	req.MaxItems = int(maxItems)
	return req, nil
}

func (req *wordListReq) validate() error {
	if req.Pattern == "" && len(req.Include) == 0 {
		return errors.New("missing `pattern` argument")
	}
	if req.Attr == "" {
		req.Attr = DefaultWordListAttr
	}
	if req.SortBy == "" {
		req.SortBy = "frq"
	}
	if !wordListSortTypes[req.SortBy] {
		return fmt.Errorf("invalid `sortBy` value: %s", req.SortBy)
	}
	if len(req.Include) > maxWordListFilterValues || len(req.Exclude) > maxWordListFilterValues {
		return fmt.Errorf("too many `include` or `exclude` values (max. %d)", maxWordListFilterValues)
	}
	if req.Complete {
		req.MaxItems = MaxCompleteWordListItems
	}
	if req.MinFreq < 0 || req.MaxFreq < 0 || req.MaxItems < 1 ||
		(!req.Complete && req.MaxItems > MaxWordListItems) {
		return fmt.Errorf(
			"invalid frequency limits or maxItems (must be between 1 and %d)", MaxWordListItems)
	}
	return nil
}

// WordList godoc
// @Summary      WordList
// @Description  Find values of a positional attribute matching a regular expression and return them along with their frequencies. Unlike `/freqs`, no concordance is calculated - only the attribute lexicon and precalculated frequencies are used, which makes this much faster for patterns matching many tokens. The pattern is matched against whole values and it is case-sensitive (for case-insensitive search, use a lowercased attribute, if available). Only saved subcorpora are supported. The POST variant (see WordListRequest) supports also excluding non-words, lists of included/excluded values and complete word lists.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        pattern query string true "A regular expression the attribute values must match (e.g. `.*ing`)"
// @Param        attr query string false "A positional attribute (e.g. `word`, `lemma`, `tag`)" default(word)
// @Param        subcorpus query string false "An ID of a saved subcorpus"
// @Param        sortBy query string false "frequency type to sort and filter by; `arf` and `docf` require precalculated data" enums(frq, arf, docf) default(frq)
// @Param        minFreq query int false "minimum frequency of result items" minimum(0) default(1)
// @Param        maxFreq query int false "maximum frequency of result items (0 = no limit)" minimum(0) default(0)
// @Param        maxItems query int false "maximum number of result items" minimum(1) maximum(1000) default(50)
// @Success      200 {object} results.WordListResponse
// @Router       /word-list/{corpusId} [get]
func (a *Actions) WordList(ctx *gin.Context) {
	corpusID := ctx.Param("corpusId")
	if !a.canAccessCorpusOrFail(ctx, corpusID) {
		return
	}
	corpusConf := a.conf.GetCorp(corpusID)
	if corpusConf == nil {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrNotFound, http.StatusNotFound)
		return
	}

	var req wordListReq
	var err error
	if ctx.Request.Method == http.MethodPost {
		req = wordListReq{MinFreq: 1, MaxItems: DefaultWordListMaxItems}
		err = decodeStrictJSON(ctx.Request.Body, &req)

	} else {
		req, err = wordListReqFromURL(ctx)
	}
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	if err := req.validate(); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusUnprocessableEntity)
		return
	}

	var subcPath string
	if req.Subcorpus != "" {
		var ok bool
		// note: text type-defined subcorpora cannot be supported here as
		// they are applied via CQL (and we do not create any concordance)
		subcPath, ok = corpus.CheckSavedSubcorpus(a.conf.SavedSubcorporaDir, corpusID, req.Subcorpus)
		if !ok {
			// note: subcPath is a server path which must not be exposed
			uniresp.RespondWithErrorJSON(
				ctx,
				fmt.Errorf("invalid subcorpus specification (only saved subcorpora are supported): %s", req.Subcorpus),
				http.StatusUnprocessableEntity,
			)
			return
		}
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "wordList",
			Args: rdb.WordListArgs{
				CorpusPath:      a.conf.GetRegistryPath(corpusID),
				SubcPath:        subcPath,
				Attr:            req.Attr,
				Pattern:         req.Pattern,
				SortBy:          req.SortBy,
				MinFreq:         req.MinFreq,
				MaxFreq:         req.MaxFreq,
				MaxItems:        req.MaxItems,
				ExcludeNonWords: req.ExcludeNonWords,
				Include:         req.Include,
				Exclude:         req.Exclude,
				Complete:        req.Complete,
			},
		},
		GetCTXStoredTimeout(ctx),
	)
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer,
			uniresp.NewActionErrorFrom(err),
			http.StatusInternalServerError,
		)
		return
	}
	rawResult := <-wait
	if ok := HandleWorkerError(ctx, rawResult); !ok {
		return
	}
	result, ok := TypedOrRespondError[results.WordList](ctx, rawResult)
	if !ok {
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, result)
}
