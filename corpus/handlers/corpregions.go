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
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/gin-gonic/gin"
)

const (
	maxCorpRegions      = 10
	maxCorpRegionTokens = 10000
)

// corpRegionsReq specifies corpus regions to be returned
type corpRegionsReq struct {
	// Attrs are positional attributes of tokens (default: `word`)
	Attrs []string `json:"attrs"`
	// Structs are structures (or structural attributes, e.g. `doc.id`) whose tags are included
	Structs []string `json:"structs"`
	// Regions are pairs of [from, to) positions
	Regions [][2]int64 `json:"regions"`
	// Refs are attributes (typically structural ones, e.g. `doc.title`) whose values at `refsPos` are returned
	Refs []string `json:"refs"`
	// RefsPos is a position the `refs` values are obtained for
	RefsPos int64 `json:"refsPos"`
} // @name CorpRegionsRequest

func (req corpRegionsReq) validate() error {
	if len(req.Regions) > maxCorpRegions {
		return fmt.Errorf("too many regions (max. %d)", maxCorpRegions)
	}
	for _, r := range req.Regions {
		if r[0] < 0 || r[1] < r[0] {
			return fmt.Errorf("invalid region [%d, %d)", r[0], r[1])
		}
		if r[1]-r[0] > maxCorpRegionTokens {
			return fmt.Errorf("region [%d, %d) is too long (max. %d tokens)", r[0], r[1], maxCorpRegionTokens)
		}
	}
	if len(req.Refs) > 0 && req.RefsPos < 0 {
		return errors.New("invalid refsPos")
	}
	for _, v := range append(append(append([]string{}, req.Attrs...), req.Structs...), req.Refs...) {
		if v == "" || strings.Contains(v, ",") {
			return fmt.Errorf("invalid attribute or structure name `%s`", v)
		}
	}
	return nil
}

// CorpRegions godoc
// @Summary      CorpRegions
// @Description  Returns raw contents of corpus regions as provided by Manatee's CorpRegion: a list of
// @Description  alternating strings and their classes (e.g. `{}` or a structure tag class) for each region.
// @Description  Optionally, it returns values of attributes (e.g. `doc.title`) at a position (`refs`, `refsPos`).
// @Description  This is a low-level endpoint intended for clients like KonText (detail of a concordance line).
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        request body corpRegionsReq true "Regions specification"
// @Success      200 {object} results.CorpRegions
// @Router       /corp-regions/{corpusId} [post]
func (a *Actions) CorpRegions(ctx *gin.Context) {
	corpusID := ctx.Param("corpusId")
	corpusConf := a.conf.GetCorp(corpusID)
	if corpusConf == nil {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrNotFound, http.StatusNotFound)
		return
	}
	if !a.canAccessCorpusConf(ctx, corpusConf) {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrAccessDenied, http.StatusForbidden)
		return
	}
	var req corpRegionsReq
	if err := decodeStrictJSON(ctx.Request.Body, &req); err != nil {
		uniresp.RespondWithErrorJSON(ctx, fmt.Errorf("invalid request: %w", err), http.StatusBadRequest)
		return
	}
	if err := req.validate(); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	if len(req.Attrs) == 0 {
		req.Attrs = []string{"word"}
	}
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "corpRegions",
			Args: rdb.CorpRegionsArgs{
				CorpusPath: a.conf.GetRegistryPath(corpusID),
				Attrs:      req.Attrs,
				Structs:    req.Structs,
				Regions:    req.Regions,
				Refs:       req.Refs,
				RefsPos:    req.RefsPos,
			},
		},
		GetCTXStoredTimeout(ctx),
	)
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusInternalServerError)
		return
	}
	rawResult := <-wait
	if ok := HandleWorkerError(ctx, rawResult); !ok {
		return
	}
	result, ok := TypedOrRespondError[results.CorpRegions](ctx, rawResult)
	if !ok {
		return
	}
	// empty values do not survive the transfer from a worker (gob),
	// but clients expect lists/objects
	if len(result.Regions) < len(req.Regions) {
		result.Regions = append(result.Regions, make([][]string, len(req.Regions)-len(result.Regions))...)
	}
	for i, r := range result.Regions {
		if r == nil {
			result.Regions[i] = []string{}
		}
	}
	if result.Refs == nil {
		result.Refs = map[string]string{}
	}
	uniresp.WriteJSONResponse(ctx.Writer, result)
}
