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

package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/gin-gonic/gin"
)

const (
	// MaxFreqsMLLevels is the max. number of levels of a multi-level
	// frequency criterion (KonText supports 5 levels)
	MaxFreqsMLLevels = 5

	DefaultFreqsMLMaxItems = 100
)

// freqsMLReq are arguments of the /freqs-ml action
type freqsMLReq struct {
	concSpecArgs
	// LevelsJSON is a JSON-encoded list of levels (GET)
	LevelsJSON string              `form:"levels" json:"-"`
	Levels     []concops.FreqLevel `form:"-" json:"levels"`
	FreqLimit  int                 `form:"flimit" json:"flimit"`
	MaxItems   int                 `form:"maxItems" json:"maxItems"`
} // @name FreqsMLRequest

// resolveLevels returns frequency levels from either the JSON body
// or the JSON-encoded URL argument
func (req freqsMLReq) resolveLevels() ([]concops.FreqLevel, error) {
	if req.LevelsJSON != "" {
		if len(req.Levels) > 0 {
			return nil, errors.New("ambiguous `levels` argument")
		}
		var ans []concops.FreqLevel
		if err := decodeStrictJSON(strings.NewReader(req.LevelsJSON), &ans); err != nil {
			return nil, fmt.Errorf("invalid `levels` argument: %w", err)
		}
		return ans, nil
	}
	return req.Levels, nil
}

func freqCritValidation(conf *corpus.MQCorpusSetup) concops.FreqCritValidation {
	ans := concops.FreqCritValidation{MaxLevels: MaxFreqsMLLevels}
	if attrs := corpusPosAttrIDs(conf); len(attrs) > 0 {
		ans.PosAttrs = attrs
	}
	if attrs := conf.FullConcTextPropsAttrs(); len(attrs) > 0 {
		ans.StructAttrs = attrs
	}
	return ans
}

// FreqsML godoc
// @Summary      FreqsML
// @Description  Calculate a multi-level frequency distribution of a concordance
// @Description  (e.g. `word` of the token on the left of KWIC + `lemma` of KWIC).
// @Description  Each level is defined by an attribute (positional or structural, e.g. `doc.genre`),
// @Description  an optional case-insensitivity flag and a Manatee context position or range
// @Description  (e.g. `-1`, `1>0`, `-1<0`, `0~0>0`; the default is `0~0>0`, i.e. the whole KWIC).
// @Description  In URL, `levels` is a JSON-encoded list (e.g. `[{"attr":"word","ignoreCase":true,"ctx":"-1<0"},{"attr":"lemma"}]`).
// @Description  Items are ordered by frequency (descending), then by values. In case the first level
// @Description  is a structural attribute, `base` and `ipm` relate to the size of the structures
// @Description  with the respective value; otherwise to the (sub)corpus size.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`)"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        levels query string true "A JSON-encoded list of frequency levels (max. 5)"
// @Param        flimit query int false "minimum frequency of result items to be included in the result set" minimum(0) default(1)
// @Param        maxItems query int false "maximum number of result items" default(100)
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.FreqsMLResponse
// @Failure      400 {object} concops.OpError
// @Failure      500 {object} subcAuxDataError "e.g. failed to prepare text type data of a subcorpus"
// @Router       /freqs-ml/{corpusId} [get]
func (a *Actions) FreqsML(ctx *gin.Context) {
	args := freqsMLReq{
		FreqLimit: DefaultFreqLimit,
		MaxItems:  DefaultFreqsMLMaxItems,
	}
	if !bindArgs(ctx, &args) {
		return
	}
	queryProps := a.determineQueryProps(ctx, args.concSpecArgs)
	if queryProps.hasError() {
		respondWithQueryPropsError(ctx, queryProps)
		return
	}
	levels, err := args.resolveLevels()
	if err == nil {
		err = concops.ValidateFreqLevels(levels, freqCritValidation(queryProps.activeConf))
	}
	if err == nil && args.MaxItems <= 0 {
		err = errors.New("maxItems must be a positive number")
	}
	if err == nil && args.FreqLimit < 0 {
		err = errors.New("flimit must not be negative")
	}
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	ccTTL, ok := a.concCacheTTL(ctx)
	if !ok {
		return
	}
	// (Manatee needs norms only for the first level)
	if !a.ensureSubcNormsOrFail(ctx, queryProps, levels[0].Attr) {
		return
	}
	fcrit := concops.FreqCrit(levels)
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "freqDistrib",
			Args: rdb.FreqDistribArgs{
				CorpusPath:      a.conf.GetRegistryPath(queryProps.corpus),
				SubcPath:        queryProps.savedSubcorpus,
				Ops:             queryProps.ops,
				Crit:            fcrit,
				UseManateeNorms: true,
				FreqLimit:       args.FreqLimit,
				MaxItems:        args.MaxItems,
				ConcCacheTTL:    ccTTL,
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
	result, ok := TypedOrRespondError[results.FreqDistrib](ctx, rawResult)
	if !ok {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("invalid result type"), http.StatusInternalServerError,
		)
		return
	}
	setConcCacheHeader(ctx, result.ConcCacheStatus)
	uniresp.WriteJSONResponse(ctx.Writer, freqsMLResponse(&result, fcrit))
}

func freqsMLResponse(result *results.FreqDistrib, fcrit string) *results.FreqsMLResponse {
	ans := &results.FreqsMLResponse{
		ConcSize:   result.ConcSize,
		CorpusSize: result.CorpusSize,
		SubcSize:   result.SubcSize,
		Fcrit:      fcrit,
		Items:      make([]results.FreqsMLItem, len(result.Freqs)),
		ResultType: rdb.ResultTypeFreqsML,
	}
	for i, item := range result.Freqs {
		values := item.Values
		if values == nil {
			values = []string{item.Word}
		}
		ans.Items[i] = results.FreqsMLItem{
			Values: values,
			Freq:   item.Freq,
			Base:   item.Base,
			IPM:    item.IPM,
		}
	}
	return ans
}
