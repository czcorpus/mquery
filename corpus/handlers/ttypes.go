// Copyright 2023 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2023 Martin Zimandl <martin.zimandl@gmail.com>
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
	textTypesInternalMaxResults = 20
)

// textTypesReq are arguments of the /text-types action
type textTypesReq struct {
	concSpecArgs
	Attr         string `form:"attr" json:"attr"`
	TextProperty string `form:"textProperty" json:"textProperty"`
	MaxItems     int    `form:"maxItems" json:"maxItems"`
	FreqLimit    int    `form:"flimit" json:"flimit"`
} // @name TextTypesRequest

// TextTypes godoc
// @Summary      TextTypes
// @Description  Calculates frequencies of all the values of a requested structural attribute found
// @Description  in structures matching required query
// @Description  (e.g. all the authors found in &lt;doc.author=\"...\"&gt;)
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`); with POST, see TextTypesRequest"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        attr query string false "a structural attribute the frequencies will be calculated for (e.g. `doc.pubyear`, `text.author`,...)"
// @Param        maxItems query int false "maximum result size" default(20)
// @Param        flimit query int false "minimum accepted frequency" default(1)
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`; capped by the server configuration). A cached concordance (if any) is used even without this header. The response header of the same name reports what happened (`hit`, `miss`, `stored`, `skipped; reason=...`, `disabled`)."
// @Success      200 {object} results.FreqDistribResponse
// @Router       /text-types/{corpusId} [get]
func (a *Actions) TextTypes(ctx *gin.Context) {
	args := textTypesReq{
		MaxItems:  textTypesInternalMaxResults,
		FreqLimit: DefaultFreqLimit,
	}
	if !bindArgs(ctx, &args) {
		return
	}
	queryProps := a.determineQueryProps(ctx, args.concSpecArgs)
	if queryProps.hasError() {
		respondWithQueryPropsError(ctx, queryProps)
		return
	}

	attr, ok := a.DecodeTextTypeAttrOrFail(ctx, queryProps.corpus, args.Attr, args.TextProperty)
	if !ok {
		return
	}
	flimit := args.FreqLimit
	maxResults := args.MaxItems

	corpusPath := a.conf.GetRegistryPath(ctx.Param("corpusId"))
	freqArgs := rdb.FreqDistribArgs{
		CorpusPath:  corpusPath,
		SubcPath:    queryProps.savedSubcorpus,
		Ops:         queryProps.ops,
		Crit:        fmt.Sprintf("%s 0", attr),
		IsTextTypes: true,
		FreqLimit:   flimit,
		MaxItems:    maxResults,
	}
	// TODO this probably needs some work
	if ctx.Request.URL.Query().Has("subc") {
		freqArgs.SubcPath = ctx.Request.URL.Query().Get("subc")
	}
	if freqArgs.ConcCacheTTL, ok = a.concCacheTTL(ctx); !ok {
		return
	}
	if freqArgs.SubcPath == queryProps.savedSubcorpus {
		if !a.ensureSubcNormsOrFail(ctx, queryProps, attr) {
			return
		}
		// (in case of a switched aligned corpus, the subcorpus does not apply)
		freqArgs.UseSubcNorms = queryProps.savedSubcorpus != "" &&
			queryProps.activeConf == queryProps.corpusConf
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "freqDistrib",
			Args: freqArgs,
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
		return
	}
	setConcCacheHeader(ctx, result.ConcCacheStatus)
	uniresp.WriteJSONResponse(
		ctx.Writer,
		&result,
	)
}
