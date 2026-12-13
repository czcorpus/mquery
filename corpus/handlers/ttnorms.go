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
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"net/http"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
)

// CorpusRegistry godoc
// @Summary      CorpusRegistry
// @Description  Provides corpus configuration values (Manatee registry file items) needed by clients
// @Description  working with the corpus in detail (e.g. KonText): corpus-level keys (ATTRLIST, STRUCTATTRLIST,
// @Description  DEFAULTATTR, FULLREF, SUBCORPATTRS,...) and keys of all the positional attributes, structures
// @Description  and structural attributes (e.g. `lemma.LABEL`, `doc.title.MULTISEP`). Empty values are omitted;
// @Description  server-side paths are not exported.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Success      200 {object} results.CorpusRegistry
// @Router       /registry/{corpusId} [get]
func (a *Actions) CorpusRegistry(ctx *gin.Context) {
	corpusID := ctx.Param("corpusId")
	if a.conf.GetCorp(corpusID) == nil {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrNotFound, http.StatusNotFound)
		return
	}
	if !a.canAccessCorpusOrFail(ctx, corpusID) {
		return
	}
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "corpusRegistry",
			Args: rdb.CorpusRegistryArgs{
				CorpusPath: a.conf.GetRegistryPath(corpusID),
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
	result, ok := TypedOrRespondError[results.CorpusRegistry](ctx, rawResult)
	if !ok {
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, result)
}

// TextTypesNorms godoc
// @Summary      TextTypesNorms
// @Description  Provides sizes (in tokens) of all the values of a structural attribute
// @Description  (e.g. number of tokens per each `doc.genre` value).
// @Description  The values can be used to normalize text type frequencies.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        attr query string true "A structural attribute (e.g. `doc.pubyear`, `text.author`,...)"
// @Success      200 {object} results.TextTypeNorms
// @Router       /text-types-norms/{corpusId} [get]
func (a *Actions) TextTypesNorms(ctx *gin.Context) {
	corpusID := ctx.Param("corpusId")
	if !a.canAccessCorpusOrFail(ctx, corpusID) {
		return
	}
	corpusPath := a.conf.GetRegistryPath(corpusID)
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "textTypeNorms",
			Args: rdb.TextTypeNormsArgs{
				CorpusPath: corpusPath,
				StructAttr: ctx.Query("attr"),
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
	result, ok := TypedOrRespondError[results.TextTypeNorms](ctx, rawResult)
	if !ok {
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, result)
}
