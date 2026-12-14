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

// This file contains OpenAPI documentation of the POST variants of actions
// working with concordances. The handlers are the same as for GET (see
// e.g. Actions.Concordance), the functions below are documentation-only.

import (
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb/results"
)

// the types are referenced only by the documentation below
var (
	_ = concops.OpError{}
	_ = results.ConcordanceResponse{}
)

// concordancePostDoc godoc
// @Summary      Concordance (POST)
// @Description  Search in a corpus for concordances. See the GET variant for details.
// @Description  All the arguments are passed as a JSON object (ConcordanceRequest). The concordance is
// @Description  defined either by `q` or by `ops` - a chain of operations: a `query` followed by
// @Description  `filter`, `sort`, `sample`, `shuffle`, `removeNested`, `firstInStruct` and `swapKwicColl` operations.
// @Description  With `ops`, lines are not shuffled implicitly (use the `shuffle` operation).
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body ConcordanceRequest true "Concordance definition and view arguments"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`). With `ops`, the longest cached prefix of the chain is used and the response header reports e.g. `stored; prefix-hit=2`."
// @Success      200 {object} results.ConcordanceResponse
// @Success      200 {string} text/markdown
// @Failure      400 {object} concops.OpError
// @Router       /concordance/{corpusId} [post]
func concordancePostDoc() {}

// sentencesPostDoc godoc
// @Summary      Sentences (POST)
// @Description  Search in a corpus for matching sentences. See the GET variant and /concordance (POST) for details.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body SentencesRequest true "Concordance definition and view arguments"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.ConcordanceResponse
// @Success      200 {string} text/markdown
// @Failure      400 {object} concops.OpError
// @Router       /sentences/{corpusId} [post]
func sentencesPostDoc() {}

// termFrequencyPostDoc godoc
// @Summary      TermFrequency (POST)
// @Description  Frequency, IPM and ARF of a concordance. See the GET variant and /concordance (POST) for details.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body TermFrequencyRequest true "Concordance definition"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.ConcSizeResponse
// @Failure      400 {object} concops.OpError
// @Router       /term-frequency/{corpusId} [post]
func termFrequencyPostDoc() {}

// freqsPostDoc godoc
// @Summary      FreqDistrib (POST)
// @Description  Frequency distribution of a concordance. See the GET variant and /concordance (POST) for details.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body FreqsRequest true "Concordance definition and frequency arguments"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.FreqDistribResponse
// @Failure      400 {object} concops.OpError
// @Router       /freqs/{corpusId} [post]
func freqsPostDoc() {}

// collocationsPostDoc godoc
// @Summary      Collocations (POST)
// @Description  Collocations of a concordance. See the GET variant and /concordance (POST) for details.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body CollocationsRequest true "Concordance definition and collocation arguments"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.CollocationsResponse
// @Failure      400 {object} concops.OpError
// @Router       /collocations/{corpusId} [post]
func collocationsPostDoc() {}

// textTypesPostDoc godoc
// @Summary      TextTypes (POST)
// @Description  Text type frequencies of a concordance. See the GET variant and /concordance (POST) for details.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body TextTypesRequest true "Concordance definition and text type arguments"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.FreqDistribResponse
// @Failure      400 {object} concops.OpError
// @Router       /text-types/{corpusId} [post]
func textTypesPostDoc() {}

// freqsMLPostDoc godoc
// @Summary      FreqsML (POST)
// @Description  Calculate a multi-level frequency distribution of a concordance. See the GET variant for details.
// @Description  All the arguments are passed as a JSON object (FreqsMLRequest); `levels` is a list of objects
// @Description  (e.g. `[{"attr":"word","ignoreCase":true,"ctx":"-1<0"},{"attr":"lemma","ctx":"0~0>0"}]`).
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body FreqsMLRequest true "Concordance definition and frequency levels"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`)."
// @Success      200 {object} results.FreqsMLResponse
// @Failure      400 {object} concops.OpError
// @Router       /freqs-ml/{corpusId} [post]
func freqsMLPostDoc() {}

// wordListPostDoc godoc
// @Summary      WordList (POST)
// @Description  Word list with additional options: excluding non-words (corpus NONWORDRE), lists of included/excluded values and complete word lists (all the matching values in the lexicon order with exact frequencies, the same as KonText's word lists). See the GET variant for details.
// @Accept       json
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        request body WordListRequest true "Word list arguments"
// @Success      200 {object} results.WordListResponse
// @Router       /word-list/{corpusId} [post]
func wordListPostDoc() {}
