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

package handlers

import (
	"fmt"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"net/http"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
)

const (
	CollDefaultAttr        = "lemma"
	DefaultSrchLeft        = 5
	DefaultSrchRight       = 5
	DefaultMinCollFreq     = 3
	DefaultCollocationFunc = "logDice"
	DefaultCollMaxItems    = 20
	DefaultCollMinItems    = 0

	// SrchRangeBoth is a search range around the KWIC
	// (srchLeft positions to the left and srchRight positions to the right)
	SrchRangeBoth = "both"

	// SrchRangeLeft is a search range to the left of the KWIC
	// (srchLeft positions; srchRight is ignored)
	SrchRangeLeft = "left"

	// SrchRangeRight is a search range to the right of the KWIC
	// (srchRight positions; srchLeft is ignored)
	SrchRangeRight = "right"
)

type collArgs struct {
	queryProps queryProps
	measure    string
	srchAttr   string
	// srchRange is the collocation window in Manatee's notation
	// (positions relative to the KWIC; e.g. [-5, 5], [1, 2])
	srchRange   [2]int
	minCollFreq int
	minCorpFreq int
	maxItems    int
	minItems    int
	event       string
}

// collsReq are arguments of the /collocations action
type collsReq struct {
	concSpecArgs
	Measure   string `form:"measure" json:"measure"`
	SrchAttr  string `form:"srchAttr" json:"srchAttr"`
	SrchLeft  int    `form:"srchLeft" json:"srchLeft"`
	SrchRight int    `form:"srchRight" json:"srchRight"`
	// SrchRangeType specifies the position of the search range relative
	// to the KWIC (see SrchRangeBoth, SrchRangeLeft, SrchRangeRight)
	SrchRangeType string `form:"srchRangeType" json:"srchRangeType"`
	MinCollFreq   int    `form:"minCollFreq" json:"minCollFreq"`
	// MinCorpFreq defaults to MinCollFreq
	MinCorpFreq *int   `form:"minCorpFreq" json:"minCorpFreq"`
	MaxItems    int    `form:"maxItems" json:"maxItems"`
	MinItems    int    `form:"minItems" json:"minItems"`
	Event       string `form:"event" json:"event"`
} // @name CollocationsRequest

// searchRange creates a collocation window in Manatee's notation (positions
// relative to the KWIC) out of the range type and its left and right sizes
func searchRange(rangeType string, srchLeft, srchRight int) ([2]int, error) {
	switch rangeType {
	case SrchRangeBoth, "":
		if srchLeft < 0 {
			return [2]int{}, fmt.Errorf("invalid srchLeft: %d, value must be greater or equal to 0", srchLeft)
		}
		if srchRight < 0 {
			return [2]int{}, fmt.Errorf("invalid srchRight: %d, value must be greater or equal to 0", srchRight)
		}
		if srchLeft == 0 && srchRight == 0 {
			return [2]int{}, fmt.Errorf("at least one of srchRight and srchLeft must be greater than 0")
		}
		return [2]int{-srchLeft, srchRight}, nil
	case SrchRangeLeft:
		if srchLeft < 1 {
			return [2]int{}, fmt.Errorf("invalid srchLeft: %d, value must be greater or equal to 1", srchLeft)
		}
		return [2]int{-srchLeft, -1}, nil
	case SrchRangeRight:
		if srchRight < 1 {
			return [2]int{}, fmt.Errorf("invalid srchRight: %d, value must be greater or equal to 1", srchRight)
		}
		return [2]int{1, srchRight}, nil
	default:
		return [2]int{}, fmt.Errorf(
			"invalid srchRangeType: `%s` (allowed values: %s, %s, %s)",
			rangeType, SrchRangeBoth, SrchRangeLeft, SrchRangeRight)
	}
}

func (a *Actions) fetchCollActionArgs(ctx *gin.Context) (collArgs, bool) {
	var ans collArgs
	req := collsReq{
		Measure:     DefaultCollocationFunc,
		SrchAttr:    CollDefaultAttr,
		SrchLeft:    DefaultSrchLeft,
		SrchRight:   DefaultSrchRight,
		MinCollFreq: DefaultMinCollFreq,
		MaxItems:    DefaultCollMaxItems,
		MinItems:    DefaultCollMinItems,
	}
	if !bindArgs(ctx, &req) {
		return ans, false
	}

	ans.queryProps = a.determineQueryProps(ctx, req.concSpecArgs)
	if ans.queryProps.hasError() {
		respondWithQueryPropsError(ctx, ans.queryProps)
		return ans, false
	}

	ans.measure = req.Measure
	if ans.measure == "" {
		ans.measure = DefaultCollocationFunc
	}
	ans.srchAttr = req.SrchAttr
	if ans.srchAttr == "" {
		ans.srchAttr = CollDefaultAttr
	}

	srchRange, err := searchRange(req.SrchRangeType, req.SrchLeft, req.SrchRight)
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return ans, false
	}
	ans.srchRange = srchRange

	ans.minCollFreq = req.MinCollFreq
	ans.minCorpFreq = ans.minCollFreq
	if req.MinCorpFreq != nil {
		ans.minCorpFreq = *req.MinCorpFreq
	}
	ans.maxItems = req.MaxItems
	ans.minItems = req.MinItems
	ans.event = req.Event
	return ans, true
}

// Collocations godoc
// @Summary      Collocations
// @Description  Calculate a defined collocation profile of a searched expression. Values are sorted
// @Description  in descending order by their collocation score.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`); with POST, see CollocationsRequest"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        measure query string false "a collocation measure" enums(absFreq, logLikelihood, logDice, minSensitivity, mutualInfo, mutualInfo3, mutualInfoLogF, relFreq, tScore) default(logDice)
// @Param        srchLeft query int false "left range for candidates searching; values must be greater or equal to 1 (1 stands for words right before the searched term)" default(5)
// @Param        srchRight query int false "right range for candidates searching; values must be greater or equal to 1 (1 stands for words right after the searched term)" default(5)
// @Param        srchRangeType query string false "position of the search range relative to the searched term: `both` (srchLeft positions to the left and srchRight positions to the right), `left` (srchLeft positions to the left; srchRight is ignored), `right` (srchRight positions to the right; srchLeft is ignored)" enums(both, left, right) default(both)
// @Param        srchAttr query string false "a positional attribute considered when collocations are calculated ()" default(lemma)
// @Param        minCollFreq query int false " the minimum frequency that a collocate must have in the searched range." default(3)
// @Param        maxItems query int false "maximum number of result items" default(20)
// @Param        minItems query int false "minimum number of items for not empty response" default(0)
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`; capped by the server configuration). A cached concordance (if any) is used even without this header. The response header of the same name reports what happened (`hit`, `miss`, `stored`, `skipped; reason=...`, `disabled`)."
// @Success      200 {object} results.CollocationsResponse
// @Router       /collocations/{corpusId} [get]
func (a *Actions) Collocations(ctx *gin.Context) {
	collArgs, ok := a.fetchCollActionArgs(ctx)
	if !ok {
		return
	}

	corpusPath := a.conf.GetRegistryPath(collArgs.queryProps.corpus)
	srchAttr := collArgs.srchAttr

	ccTTL, ok := a.concCacheTTL(ctx)
	if !ok {
		return
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "collocations",
			Args: rdb.CollocationsArgs{
				CorpusPath: corpusPath,
				SubcPath:   collArgs.queryProps.savedSubcorpus,
				Ops:        collArgs.queryProps.ops,
				Attr:       srchAttr,
				Measure:    collArgs.measure,
				// Note: see the range below and note that the left context
				// is published differently (as a positive number) in contrast
				// with the "internals" where a negative number is required
				SrchRange:    collArgs.srchRange,
				MinFreq:      int64(collArgs.minCollFreq),
				MinCorpFreq:  int64(collArgs.minCorpFreq),
				MaxItems:     collArgs.maxItems,
				ConcCacheTTL: ccTTL,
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
	result, ok := TypedOrRespondError[results.Collocations](ctx, rawResult)
	if !ok {
		return
	}
	setConcCacheHeader(ctx, result.ConcCacheStatus)
	if len(result.Colls) < collArgs.minItems {
		return
	}
	result.SrchRange[0] = -1 * result.SrchRange[0] // note: HTTP and internal API are different
	uniresp.WriteJSONResponse(
		ctx.Writer,
		&result,
	)
}
