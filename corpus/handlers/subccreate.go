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
	"os"
	"path/filepath"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

var (
	errSubcExists       = errors.New("subcorpus already exists")
	errSubcEmpty        = errors.New("empty subcorpus")
	errSubcInvalidID    = errors.New("invalid subcorpus ID (allowed characters: A-Z, a-z, 0-9, _, -; min. length: 2)")
	errSubcNotSupported = errors.New("saved subcorpora are not supported (savedSubcorporaDir not configured)")
)

// createSubcReq defines a new saved subcorpus. Either `structure` with
// `structQuery` or a concordance (`q` or `ops`) must be provided.
type createSubcReq struct {
	// Structure is a structure the subcorpus consists of (e.g. `doc`)
	Structure string `json:"structure"`
	// StructQuery selects structures, e.g. `txtype="fiction" & pubyear="2020"`
	StructQuery string `json:"structQuery"`
	// Q is a CQL query; the subcorpus consists of positions of all the matching tokens/phrases
	Q string `json:"q"`
	// Ops is an alternative to Q - a chain of operations (see /concordance)
	Ops []concops.Op `json:"ops"`
	// Replace - if true, an existing subcorpus with the same ID is replaced
	Replace bool `json:"replace"`
} // @name CreateSubcorpusRequest

func (a *Actions) savedSubcPathOrFail(ctx *gin.Context) (*corpus.MQCorpusSetup, string, bool) {
	if a.conf.SavedSubcorporaDir == "" {
		uniresp.RespondWithErrorJSON(ctx, errSubcNotSupported, http.StatusNotImplemented)
		return nil, "", false
	}
	corpusID := ctx.Param("corpusId")
	subcID := ctx.Param("subcorpusId")
	corpusConf := a.conf.GetCorp(corpusID)
	if corpusConf == nil {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrNotFound, http.StatusNotFound)
		return nil, "", false
	}
	if !a.canAccessCorpusConf(ctx, corpusConf) {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrAccessDenied, http.StatusForbidden)
		return nil, "", false
	}
	if !corpus.IsValidSavedSubcorpusID(subcID) {
		uniresp.RespondWithErrorJSON(ctx, errSubcInvalidID, http.StatusBadRequest)
		return nil, "", false
	}
	if _, ok := corpusConf.Subcorpora[subcID]; ok {
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf("subcorpus %s is defined in configuration and cannot be modified", subcID),
			http.StatusConflict,
		)
		return nil, "", false
	}
	return corpusConf, corpus.SavedSubcorpusPath(a.conf.SavedSubcorporaDir, subcID), true
}

// CreateSubcorpus godoc
// @Summary      CreateSubcorpus
// @Description  Creates a saved subcorpus which can be used via the `subcorpus` argument of other endpoints.
// @Description  The subcorpus is defined either by structures matching a query (`structure` and `structQuery`,
// @Description  e.g. `doc` and `txtype="fiction"`) or by positions of a concordance (`q` or `ops`, e.g.
// @Description  `[] within <doc txtype="fiction" />`). The latter is more general but also much slower
// @Description  for large subcorpora.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        subcorpusId path string true "An ID of the new subcorpus (A-Z, a-z, 0-9, _, -)"
// @Param        request body createSubcReq true "Subcorpus definition"
// @Success      200 {object} subcInfoResponse
// @Failure      409 "subcorpus already exists"
// @Failure      422 "empty subcorpus"
// @Router       /tools/subcorpus/{corpusId}/{subcorpusId} [post]
func (a *Actions) CreateSubcorpus(ctx *gin.Context) {
	_, subcPath, ok := a.savedSubcPathOrFail(ctx)
	if !ok {
		return
	}
	var req createSubcReq
	if err := decodeStrictJSON(ctx.Request.Body, &req); err != nil {
		uniresp.RespondWithErrorJSON(ctx, fmt.Errorf("invalid request: %w", err), http.StatusBadRequest)
		return
	}
	args := rdb.CreateSubcorpusArgs{
		CorpusPath: a.conf.GetRegistryPath(ctx.Param("corpusId")),
		SubcPath:   subcPath,
		Replace:    req.Replace,
	}
	isConcSpec := req.Q != "" || len(req.Ops) > 0
	switch {
	case req.Structure != "" && isConcSpec:
		uniresp.RespondWithErrorJSON(
			ctx, errors.New("`structure` cannot be combined with `q` or `ops`"), http.StatusBadRequest)
		return
	case req.Structure != "":
		if req.StructQuery == "" {
			uniresp.RespondWithErrorJSON(
				ctx, errors.New("missing `structQuery`"), http.StatusBadRequest)
			return
		}
		args.Structure = req.Structure
		args.StructQuery = req.StructQuery
	case isConcSpec:
		qp := a.determineQueryProps(ctx, concSpecArgs{Q: req.Q, Ops: req.Ops})
		if qp.hasError() {
			respondWithQueryPropsError(ctx, qp)
			return
		}
		args.Ops = qp.ops
	default:
		uniresp.RespondWithErrorJSON(
			ctx, errors.New("missing subcorpus definition (`structure` or `q`/`ops`)"), http.StatusBadRequest)
		return
	}
	if !req.Replace {
		if _, err := os.Stat(subcPath); err == nil {
			uniresp.RespondWithErrorJSON(ctx, errSubcExists, http.StatusConflict)
			return
		}
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{Func: "createSubcorpus", Args: args},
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
	result, ok := TypedOrRespondError[results.CreateSubcorpus](ctx, rawResult)
	if !ok {
		return
	}
	if result.Empty {
		uniresp.RespondWithErrorJSON(ctx, errSubcEmpty, http.StatusUnprocessableEntity)
		return
	}
	cinfo, err := a.infoProvider.LoadCorpusInfo(ctx.Param("corpusId"), a.locales.DefaultLocale())
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusInternalServerError)
		return
	}
	uniresp.WriteJSONResponse(
		ctx.Writer,
		subcInfoResponse{
			ID:         ctx.Param("subcorpusId"),
			CorpusID:   ctx.Param("corpusId"),
			Type:       subcTypeSaved,
			Size:       result.Size,
			NumRanges:  result.NumRanges,
			CorpusSize: cinfo.Data.Size,
		},
	)
}

// DeleteSubcorpus godoc
// @Summary      DeleteSubcorpus
// @Description  Deletes a saved subcorpus including its auxiliary data.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        subcorpusId path string true "An ID of the subcorpus"
// @Success      200 {object} map[string]any
// @Failure      404 "subcorpus not found"
// @Router       /tools/subcorpus/{corpusId}/{subcorpusId} [delete]
func (a *Actions) DeleteSubcorpus(ctx *gin.Context) {
	_, subcPath, ok := a.savedSubcPathOrFail(ctx)
	if !ok {
		return
	}
	if _, err := os.Stat(subcPath); errors.Is(err, os.ErrNotExist) {
		uniresp.RespondWithErrorJSON(ctx, errSubcNotFound, http.StatusNotFound)
		return

	} else if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusInternalServerError)
		return
	}
	if err := os.RemoveAll(filepath.Dir(subcPath)); err != nil {
		// the path is logged only (it must not be exposed)
		log.Error().Err(err).Str("path", subcPath).Msg("failed to delete saved subcorpus")
		uniresp.RespondWithErrorJSON(
			ctx, errors.New("failed to delete the subcorpus"), http.StatusInternalServerError)
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, map[string]any{"ok": true})
}
