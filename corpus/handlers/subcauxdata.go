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
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

// errCodeSubcAuxData identifies (in a JSON error response) a failed
// preparation of subcorpus auxiliary data
const errCodeSubcAuxData = "subcAuxDataError"

// structAttrRegexp matches names of structural attributes. The names are used
// in file paths and as command arguments so anything else must be refused.
var structAttrRegexp = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*$`)

// subcAuxDataError is an error response for a failed on-demand preparation
// of subcorpus auxiliary data
type subcAuxDataError struct {
	Msg  string `json:"error"`
	Code string `json:"code"`
} // @name SubcAuxDataError

type SubcAuxDataStatus string

const (
	SubcAuxDataStatusExisting SubcAuxDataStatus = "existing"
	SubcAuxDataStatusCreated  SubcAuxDataStatus = "created"
)

type SubcAuxDataResponse struct {
	Corpus    string                       `json:"corpus"`
	Subcorpus string                       `json:"subcorpus"`
	Attrs     map[string]SubcAuxDataStatus `json:"attrs"`
}

// SubcAuxData godoc
// @Summary      Prepare auxiliary frequency data for a subcorpus
// @Description  Calculate auxiliary frequency data for positional attributes of a saved subcorpus.
// @Description  Such data are required by Manatee for some operations on subcorpora (e.g.
// @Description  collocations). The action is idempotent - in case the data already exist, nothing
// @Description  is calculated.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus"
// @Param        subcorpus query string true "An ID of a saved subcorpus"
// @Param        attr query []string false "a positional attribute to calculate the data for (can be repeated)" default(lemma)
// @Success      200 {object} SubcAuxDataResponse
// @Router       /subc-aux-data/{corpusId} [post]
func (a *Actions) SubcAuxData(ctx *gin.Context) {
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

	subc := ctx.Query("subcorpus")
	if subc == "" {
		uniresp.RespondWithErrorJSON(
			ctx, errors.New("missing `subcorpus` argument"), http.StatusBadRequest)
		return
	}
	if _, ok := corpusConf.Subcorpora[subc]; ok {
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf("subcorpus %s is defined by text types and does not require auxiliary data", subc),
			http.StatusUnprocessableEntity,
		)
		return
	}
	subcPath, ok := corpus.CheckSavedSubcorpus(a.conf.SavedSubcorporaDir, corpusID, subc)
	if !ok {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("subcorpus %s not found", subc), http.StatusNotFound)
		return
	}

	attrs := ctx.QueryArray("attr")
	if len(attrs) == 0 {
		attrs = []string{CollDefaultAttr}
	}
	ans := SubcAuxDataResponse{
		Corpus:    corpusID,
		Subcorpus: subc,
		Attrs:     make(map[string]SubcAuxDataStatus),
	}
	missing := make([]string, 0, len(attrs))
	for _, attr := range attrs {
		if corpusConf.GetPosAttr(attr).Name == "" {
			uniresp.RespondWithErrorJSON(
				ctx, fmt.Errorf("unknown positional attribute %s", attr), http.StatusBadRequest)
			return
		}
		exists, err := corpus.SubcFreqDataExists(subcPath, attr)
		if err != nil {
			uniresp.RespondWithErrorJSON(ctx, err, http.StatusInternalServerError)
			return
		}
		if exists {
			ans.Attrs[attr] = SubcAuxDataStatusExisting

		} else if _, ok := ans.Attrs[attr]; !ok {
			ans.Attrs[attr] = SubcAuxDataStatusCreated
			missing = append(missing, attr)
		}
	}

	if len(missing) > 0 {
		wait, err := a.radapter.PublishQuery(
			rdb.Query{
				Func: "calcCollFreqData",
				Args: rdb.CalcCollFreqDataArgs{
					CorpusPath: a.conf.GetRegistryPath(corpusID),
					SubcPath:   subcPath,
					Attrs:      missing,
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
		if _, ok := TypedOrRespondError[results.CollFreqData](ctx, rawResult); !ok {
			return
		}
	}
	uniresp.WriteJSONResponse(ctx.Writer, ans)
}

// missingSubcNorms tests whether a frequency distribution by `attr` (the first
// level of a frequency criterion) requires subcorpus norms data which are not
// available yet.
func missingSubcNorms(qp queryProps, attr string) (bool, error) {
	if qp.savedSubcorpus == "" || !structAttrRegexp.MatchString(attr) {
		// (Manatee itself reports invalid attributes)
		return false, nil
	}
	if qp.activeConf != qp.corpusConf {
		// a concordance switched to an aligned corpus - the subcorpus does not apply
		return false, nil
	}
	exists, err := corpus.SubcNormsDataExists(qp.savedSubcorpus, attr)
	return !exists, err
}

// calcSubcNorms calculates norms data of all the attributes of a structure
// within a subcorpus and waits for the result.
func (a *Actions) calcSubcNorms(corpusID, subcPath, structure string, timeout time.Duration) error {
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "calcCollFreqData",
			Args: rdb.CalcCollFreqDataArgs{
				CorpusPath:     a.conf.GetRegistryPath(corpusID),
				SubcPath:       subcPath,
				Structs:        []string{structure},
				MktokencovPath: a.conf.MktokencovPath,
			},
		},
		timeout,
	)
	if err != nil {
		return err
	}
	rawResult := <-wait
	if rawResult.Value == nil {
		return errors.New("no result of subcorpus norms calculation")
	}
	return rawResult.Value.Err()
}

// ensureSubcNormsOrFail makes sure that data required by Manatee to calculate
// a frequency distribution by a structural attribute within a saved subcorpus
// (sizes of the attribute values) exist. Missing data are calculated.
// In case of an error, the function writes an error response and returns false.
func (a *Actions) ensureSubcNormsOrFail(ctx *gin.Context, qp queryProps, attr string) bool {
	missing, err := missingSubcNorms(qp, attr)
	if err == nil && missing {
		structure, _, _ := strings.Cut(attr, ".")
		timeout := GetCTXStoredTimeout(ctx)
		_, err, _ = a.subcNormsCalc.Do(qp.savedSubcorpus+"\x00"+structure, func() (any, error) {
			// the data may have been created by a calculation finished in the meantime
			if missing, err := missingSubcNorms(qp, attr); err != nil || !missing {
				return nil, err
			}
			return nil, a.calcSubcNorms(qp.corpus, qp.savedSubcorpus, structure, timeout)
		})
	}
	if err != nil {
		// note: the error may contain server paths which must not be exposed
		log.Error().
			Err(err).
			Str("corpus", qp.corpus).
			Str("subcorpus", qp.savedSubcorpus).
			Str("attr", attr).
			Msg("failed to prepare subcorpus norms data")
		uniresp.WriteJSONResponseWithStatus(
			ctx.Writer,
			http.StatusInternalServerError,
			subcAuxDataError{
				Msg:  "failed to prepare text type data of the subcorpus",
				Code: errCodeSubcAuxData,
			},
		)
		return false
	}
	return true
}
