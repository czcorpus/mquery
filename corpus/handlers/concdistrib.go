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
	"fmt"
	"net/http"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/gin-gonic/gin"
)

const (
	defaultConcDistribResolution = 100
	maxConcDistribResolution     = 1000
)

type concDistribReq struct {
	concSpecArgs
	// Resolution is the number of equally sized corpus parts (bins)
	Resolution int `form:"resolution" json:"resolution"`
} // @name ConcDistributionRequest

// the type is referenced only by the documentation below
var _ = concops.OpError{}

// ConcDistribution godoc
// @Summary      ConcDistribution
// @Description  Shows how concordance lines are distributed within a corpus. The corpus is divided into
// @Description  `resolution` equally sized parts (bins); for each bin, the number of concordance lines starting
// @Description  in the bin (`freqs`) and the index of the first such line (`begs`, 0 if there is none) is returned.
// @Description  Please note that the bins always divide the whole corpus (even if a subcorpus is used).
// @Description  The values are the same as provided by Manatee's Concordance::distribution.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`)"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        resolution query int false "Number of bins" minimum(1) maximum(1000) default(100)
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.ConcDistribution
// @Failure      400 {object} concops.OpError
// @Router       /conc-distribution/{corpusId} [get]
func (a *Actions) ConcDistribution(ctx *gin.Context) {
	args := concDistribReq{Resolution: defaultConcDistribResolution}
	if !bindArgs(ctx, &args) {
		return
	}
	queryProps := a.determineQueryProps(ctx, args.concSpecArgs)
	if queryProps.hasError() {
		respondWithQueryPropsError(ctx, queryProps)
		return
	}
	if args.Resolution < 1 || args.Resolution > maxConcDistribResolution {
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf("resolution must be between 1 and %d", maxConcDistribResolution),
			http.StatusBadRequest,
		)
		return
	}
	ccTTL, ok := a.concCacheTTL(ctx)
	if !ok {
		return
	}
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "concDistribution",
			Args: rdb.ConcDistributionArgs{
				CorpusPath:   a.conf.GetRegistryPath(queryProps.corpus),
				SubcPath:     queryProps.savedSubcorpus,
				Ops:          queryProps.ops,
				Resolution:   args.Resolution,
				ConcCacheTTL: ccTTL,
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
	result, ok := TypedOrRespondError[results.ConcDistribution](ctx, rawResult)
	if !ok {
		return
	}
	setConcCacheHeader(ctx, result.ConcCacheStatus)
	uniresp.WriteJSONResponse(ctx.Writer, result)
}
