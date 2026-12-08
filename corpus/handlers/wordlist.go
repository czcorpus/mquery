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
	"fmt"
	"net/http"

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"

	"github.com/czcorpus/cnc-gokit/unireq"
	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
)

const (
	DefaultWordListAttr     = "word"
	DefaultWordListMaxItems = 50
	MaxWordListItems        = 1000
)

var wordListSortTypes = map[string]bool{"frq": true, "arf": true, "docf": true}

// WordList godoc
// @Summary      WordList
// @Description  Find values of a positional attribute matching a regular expression and return them along with their frequencies. Unlike `/freqs`, no concordance is calculated - only the attribute lexicon and precalculated frequencies are used, which makes this much faster for patterns matching many tokens. The pattern is matched against whole values and it is case-sensitive (for case-insensitive search, use a lowercased attribute, if available). Only saved subcorpora are supported.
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

	pattern := ctx.Query("pattern")
	if pattern == "" {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("missing `pattern` argument"), http.StatusBadRequest)
		return
	}
	attr := ctx.Query("attr")
	if attr == "" {
		attr = DefaultWordListAttr
	}
	sortBy := ctx.Query("sortBy")
	if sortBy == "" {
		sortBy = "frq"
	}
	if !wordListSortTypes[sortBy] {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("invalid `sortBy` value: %s", sortBy), http.StatusUnprocessableEntity)
		return
	}

	var subcPath string
	if subc := ctx.Query("subcorpus"); subc != "" {
		var ok bool
		// note: text type-defined subcorpora cannot be supported here as
		// they are applied via CQL (and we do not create any concordance)
		subcPath, ok = corpus.CheckSavedSubcorpus(a.conf.SavedSubcorporaDir, corpusID, subc)
		if !ok {
			// note: subcPath is a server path which must not be exposed
			uniresp.RespondWithErrorJSON(
				ctx,
				fmt.Errorf("invalid subcorpus specification (only saved subcorpora are supported): %s", subc),
				http.StatusUnprocessableEntity,
			)
			return
		}
	}

	minFreq, ok := unireq.GetURLIntArgOrFail(ctx, "minFreq", 1)
	if !ok {
		return
	}
	maxFreq, ok := unireq.GetURLIntArgOrFail(ctx, "maxFreq", 0)
	if !ok {
		return
	}
	maxItems, ok := unireq.GetURLIntArgOrFail(ctx, "maxItems", DefaultWordListMaxItems)
	if !ok {
		return
	}
	if minFreq < 0 || maxFreq < 0 || maxItems < 1 || maxItems > MaxWordListItems {
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf(
				"invalid frequency limits or maxItems (must be between 1 and %d)", MaxWordListItems),
			http.StatusUnprocessableEntity,
		)
		return
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "wordList",
			Args: rdb.WordListArgs{
				CorpusPath: a.conf.GetRegistryPath(corpusID),
				SubcPath:   subcPath,
				Attr:       attr,
				Pattern:    pattern,
				SortBy:     sortBy,
				MinFreq:    int64(minFreq),
				MaxFreq:    int64(maxFreq),
				MaxItems:   maxItems,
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
