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

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
)

const (
	DefaultKeywordsMaxItems = 100
	MaxKeywordsItems        = 10000
)

// keywordsScoreTypes are supported keyword score types
// (an empty value means the simple maths score)
var keywordsScoreTypes = map[string]bool{"": true, "logL": true, "chi2": true, "din": true}

type keywordsReq struct {
	// RefCorpus is an ID of the reference corpus (can be the same as the focus corpus)
	RefCorpus string `json:"refCorpus"`

	// Subcorpus is an ID of a saved subcorpus of the focus corpus
	Subcorpus string `json:"subcorpus"`

	// RefSubcorpus is an ID of a saved subcorpus of the reference corpus
	RefSubcorpus string `json:"refSubcorpus"`

	// Attr is a positional attribute the keywords are calculated for (default: word)
	Attr string `json:"attr"`

	// Pattern is a regular expression the keywords must match (default: .*)
	Pattern string `json:"pattern"`

	// MinFreq is the minimum frequency in the focus (sub)corpus (default: 1)
	MinFreq int64 `json:"minFreq"`

	// MaxFreq is the maximum frequency in the focus (sub)corpus (0 = no limit)
	MaxFreq int64 `json:"maxFreq"`

	// ExcludeNonWords excludes values matching the corpus NONWORDRE
	ExcludeNonWords bool `json:"excludeNonWords"`

	// MaxItems is the maximum number of returned keywords
	MaxItems int `json:"maxItems"`

	// ScoreType defines the order of keywords: "" (simple maths), "logL", "chi2", "din"
	ScoreType string `json:"scoreType"`

	// FilterType is a score type used by FilterMin and FilterMax (same values as ScoreType)
	FilterType string `json:"filterType"`

	// FilterMin is the minimum value of the FilterType score
	FilterMin *float64 `json:"filterMin"`

	// FilterMax is the maximum value of the FilterType score
	FilterMax *float64 `json:"filterMax"`
} // @name KeywordsRequest

func (req *keywordsReq) validate() error {
	if req.RefCorpus == "" {
		return errors.New("refCorpus is required")
	}
	if req.Attr == "" {
		req.Attr = DefaultWordListAttr
	}
	if req.Pattern == "" {
		req.Pattern = ".*"
	}
	if req.MinFreq < 0 || req.MaxFreq < 0 {
		return errors.New("minFreq and maxFreq must not be negative")
	}
	if req.MaxItems < 1 || req.MaxItems > MaxKeywordsItems {
		return fmt.Errorf("maxItems must be between 1 and %d", MaxKeywordsItems)
	}
	if !keywordsScoreTypes[req.ScoreType] {
		return fmt.Errorf("invalid scoreType: %s", req.ScoreType)
	}
	if !keywordsScoreTypes[req.FilterType] {
		return fmt.Errorf("invalid filterType: %s", req.FilterType)
	}
	if req.FilterType == "" && (req.FilterMin != nil || req.FilterMax != nil) {
		return errors.New("filterMin and filterMax require filterType")
	}
	return nil
}

// resolveSubcorpus returns a server path of a saved subcorpus (empty for no subcorpus)
func (a *Actions) resolveSubcorpus(corpusID, subcorpus string) (string, error) {
	if subcorpus == "" {
		return "", nil
	}
	subcPath, ok := corpus.CheckSavedSubcorpus(a.conf.SavedSubcorporaDir, corpusID, subcorpus)
	if !ok {
		// note: subcPath is a server path which must not be exposed
		return "", fmt.Errorf("invalid subcorpus specification (only saved subcorpora are supported): %s", subcorpus)
	}
	return subcPath, nil
}

// Keywords godoc
// @Summary      Keywords
// @Description  Calculate keywords of a corpus (or a saved subcorpus) compared with a reference corpus (or its saved subcorpus).
// @Description  Candidates are values of `attr` matching `pattern` (optionally without non-words as defined by the corpus NONWORDRE)
// @Description  with frequency in the focus corpus between `minFreq` and `maxFreq`. For each candidate, the simple maths score (N = 1),
// @Description  log-likelihood (`logL`), chi-squared (`chi2`) and the DIN effect size (`din`) are calculated. The keywords
// @Description  are sorted by `scoreType` (then by frequency and value) and can be filtered by a range of the `filterType` score.
// @Description  The calculation is the same as the one of KonText with CNC Manatee.
// @Description  Scores which cannot be calculated (e.g. logL for a value missing in the reference corpus) are `null`.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of the focus corpus"
// @Param        request body keywordsReq true "Keywords specification"
// @Success      200 {object} results.KeywordsResponse
// @Failure      422 {object} uniresp.ActionError
// @Router       /keywords/{corpusId} [post]
func (a *Actions) Keywords(ctx *gin.Context) {
	corpusID := ctx.Param("corpusId")
	if !a.canAccessCorpusOrFail(ctx, corpusID) {
		return
	}
	if a.conf.GetCorp(corpusID) == nil {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrNotFound, http.StatusNotFound)
		return
	}
	req := keywordsReq{MinFreq: 1, MaxItems: DefaultKeywordsMaxItems}
	if err := decodeStrictJSON(ctx.Request.Body, &req); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	if err := req.validate(); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusUnprocessableEntity)
		return
	}
	if !a.canAccessCorpusOrFail(ctx, req.RefCorpus) {
		return
	}
	if a.conf.GetCorp(req.RefCorpus) == nil {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("reference corpus %s: %w", req.RefCorpus, corpus.ErrNotFound), http.StatusNotFound)
		return
	}
	subcPath, err := a.resolveSubcorpus(corpusID, req.Subcorpus)
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusUnprocessableEntity)
		return
	}
	refSubcPath, err := a.resolveSubcorpus(req.RefCorpus, req.RefSubcorpus)
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusUnprocessableEntity)
		return
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "keywords",
			Args: rdb.KeywordsArgs{
				CorpusPath:      a.conf.GetRegistryPath(corpusID),
				SubcPath:        subcPath,
				RefCorpusPath:   a.conf.GetRegistryPath(req.RefCorpus),
				RefSubcPath:     refSubcPath,
				Attr:            req.Attr,
				Pattern:         req.Pattern,
				MinFreq:         req.MinFreq,
				MaxFreq:         req.MaxFreq,
				ExcludeNonWords: req.ExcludeNonWords,
				MaxItems:        req.MaxItems,
				ScoreType:       req.ScoreType,
				FilterType:      req.FilterType,
				FilterMin:       req.FilterMin,
				FilterMax:       req.FilterMax,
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
	result, ok := TypedOrRespondError[results.Keywords](ctx, rawResult)
	if !ok {
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, result)
}
