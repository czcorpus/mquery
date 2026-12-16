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
	"github.com/czcorpus/mquery/cnf"
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/edit"
	"github.com/czcorpus/mquery/corpus/infoload"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"net/http"
	"sync"

	"github.com/czcorpus/cnc-gokit/unireq"
	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"
)

const (
	DfltNumSamples                     = 30
	SplitCorpus    corpusStructVariant = "split"
)

type corpusStructVariant string

func (variant corpusStructVariant) Validate() bool {
	return variant == SplitCorpus
}

type multiSubcCorpus interface {
	GetSubcorpora() []string
}

type Actions struct {
	conf          *corpus.CorporaSetup
	authConf      *cnf.AuthConf
	radapter      *rdb.Adapter
	infoProvider  *infoload.Manatee
	locales       cnf.LocalesConf
	listenAddress string

	// subcNormsCalc prevents concurrent calculations of the same
	// subcorpus norms data (see ensureSubcNorms)
	subcNormsCalc singleflight.Group
}

func (a *Actions) isLocalNetworkReq(ctx *gin.Context) bool {
	return a.authConf.IsInternalRequest(ctx.Request, a.listenAddress)
}

// DeleteSplit godoc
// @Summary      DeleteSplit
// @Description  Removes a split (chunked) variant of a corpus. This is an admin action which may
// @Description  require authentication.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Success      200 {object} map[string]bool
// @Failure      404 {object} uniresp.ActionError
// @Failure      409 {object} uniresp.ActionError
// @Router       /tools/split/{corpusId} [delete]
func (a *Actions) DeleteSplit(ctx *gin.Context) {
	corpPath := a.conf.GetRegistryPath(ctx.Param("corpusId"))
	exists, err := edit.SplitCorpusExists(a.conf.SplitCorporaDir, corpPath)
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionErrorFrom(err), http.StatusConflict)
		return
	}
	if !exists {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionError("split does not exist"), http.StatusNotFound)
		return
	}
	err = edit.DeleteSplit(a.conf.SplitCorporaDir, corpPath)
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionErrorFrom(err), http.StatusInternalServerError)
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, map[string]any{"ok": true})

}

// SplitCorpus godoc
// @Summary      SplitCorpus
// @Description  Splits a corpus into chunks (subcorpora) so that some calculations (e.g. `/freqs2`,
// @Description  `/text-types2`, `/text-types-streamed`, `/freqs-by-year-streamed`) can be performed
// @Description  in parallel. Collocation frequency data for the chunks are precalculated too. This
// @Description  is an admin action which may require authentication.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        chunkSize query int false "Size of a chunk in tokens. Default is server-configured."
// @Param        precalcAttr query []string false "Positional attributes to precalculate collocation frequency data for" collectionFormat(multi)
// @Param        precalcStruct query []string false "Structures to precalculate collocation frequency data for" collectionFormat(multi)
// @Success      200 {object} corpus.SplitCorpus
// @Failure      409 {object} uniresp.ActionError
// @Router       /tools/split/{corpusId} [post]
func (a *Actions) SplitCorpus(ctx *gin.Context) {
	corpPath := a.conf.GetRegistryPath(ctx.Param("corpusId"))
	precalcAttr := ctx.QueryArray("precalcAttr")
	precalcStruct := ctx.QueryArray("precalcStruct")
	exists, err := edit.SplitCorpusExists(a.conf.SplitCorporaDir, corpPath)
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionErrorFrom(err), http.StatusConflict)
		return
	}
	if exists {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionError("split corpus already exists"), http.StatusConflict)
		return
	}

	chunkSize, ok := unireq.GetURLIntArgOrFail(ctx, "chunkSize", int(a.conf.MultiprocChunkSize))
	if !ok {
		return
	}

	// note: `splitCorpus` is very fast so there is no need to delegate it to a worker
	corp, err := edit.SplitCorpus(a.conf.SplitCorporaDir, corpPath, int64(chunkSize))
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionErrorFrom(err), http.StatusConflict)
		return
	}

	wg := sync.WaitGroup{}
	wg.Add(len(corp.Subcorpora))
	errs := make([]error, 0, len(corp.Subcorpora))
	for _, subc := range corp.Subcorpora {
		wait, err := a.radapter.PublishQuery(
			rdb.Query{
				Func: "calcCollFreqData",
				Args: rdb.CalcCollFreqDataArgs{
					CorpusPath:     corpPath,
					SubcPath:       subc,
					Attrs:          precalcAttr,
					Structs:        precalcStruct,
					MktokencovPath: a.conf.MktokencovPath,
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
		go func() {
			defer wg.Done()
			ans := <-wait
			if err := ans.Value.Err(); err != nil {
				errs = append(errs, err)
				log.Error().Err(err).Msg("failed to execute action calcCollFreqData")
			}
			_, ok := ans.Value.(results.CollFreqData)
			if !ok {
				err := fmt.Errorf("invalid type for CollFreqData")
				errs = append(errs, err)
				log.Error().Err(err).Msg("failed to execute action calcCollFreqData")
			}

		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer, uniresp.NewActionErrorFrom(errs[0]), http.StatusInternalServerError)
		return
	}
	uniresp.WriteJSONResponse(ctx.Writer, corp)
}
