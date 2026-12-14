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
	"github.com/czcorpus/mquery/corpus/conccache"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb"
	"github.com/gin-gonic/gin"
)

// ConcCalcStatusResponse describes a progress of an asynchronous
// concordance calculation
type ConcCalcStatusResponse struct {
	Finished bool   `json:"finished"`
	ConcSize int64  `json:"concSize"`
	FullSize int64  `json:"fullSize"`
	Error    string `json:"error,omitempty"`
} // @name ConcCalcStatusResponse

// ConcCalcStatus godoc
// @Summary      ConcCalcStatus
// @Description  Get a progress of an asynchronous concordance calculation (see the `async` argument
// @Description  of /concordance). The concordance is defined in the same way as in /concordance.
// @Description  The response is cheap (no corpus data are accessed) so it can be polled.
// @Description  A failed calculation is reported with the `error` value. Status 404 means that no
// @Description  asynchronous calculation of the concordance is known (anymore).
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`)"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Success      200 {object} ConcCalcStatusResponse
// @Router       /conc-calc-status/{corpusId} [get]
func (a *Actions) ConcCalcStatus(ctx *gin.Context) {
	var spec concSpecArgs
	if !bindArgs(ctx, &spec) {
		return
	}
	queryProps := a.determineQueryProps(ctx, spec)
	if queryProps.hasError() {
		respondWithQueryPropsError(ctx, queryProps)
		return
	}
	key := conccache.Key(
		a.conf.GetRegistryPath(queryProps.corpusConf.ID),
		queryProps.savedSubcorpus,
		concops.CacheQuery(queryProps.ops),
	)
	st, err := a.radapter.GetConcCalc(key)
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusInternalServerError)
		return
	}
	if st == nil {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("no asynchronous calculation of the concordance found"), http.StatusNotFound)
		return
	}
	ans := ConcCalcStatusResponse{
		Finished: st.State != rdb.ConcCalcRunning,
		ConcSize: st.ConcSize,
		FullSize: st.FullSize,
		Error:    st.Error,
	}
	uniresp.WriteJSONResponse(ctx.Writer, ans)
}
