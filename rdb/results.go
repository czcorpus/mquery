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

package rdb

import "time"

const (
	ResultTypeConcordance              ResultType = "conc"
	ResultTypeConcSize                 ResultType = "termFrequency"
	ResultTypeCollocations             ResultType = "coll"
	ResultTypeCOllocationsWithExamples ResultType = "collWithExamples"
	ResultTypeCollFreqData             ResultType = "collFreqData"
	ResultTypeFreqs                    ResultType = "freqs"
	ResultTypeMultipleFreqs            ResultType = "multipleFreqs"
	ResultTypeFreqsML                  ResultType = "freqsML"
	ResultTypeCorpusInfo               ResultType = "corpusInfo"
	ResultTypeTextTypeNorms            ResultType = "textTypeNorms"
	ResultTypeCorpusRegistry           ResultType = "corpusRegistry"
	ResultTypeCreateSubcorpus          ResultType = "createSubcorpus"
	ResultTypeCorpRegions              ResultType = "corpRegions"
	ResultTypeConcDistribution         ResultType = "concDistribution"
	ResultTypeTokenContext             ResultType = "tokenContext"
	ResultTypeTextTypesAvailValues     ResultType = "textTypesAvailValues"
	ResultTypeWordList                 ResultType = "wordList"
	ResultTypeKeywords                 ResultType = "keywords"
	ResultTypeError                    ResultType = "error"
)

type ResultType string // @name ResultType

func (rt ResultType) String() string {
	return string(rt)
}

// ----------------

type FuncResult interface {
	Err() error
	Type() ResultType
}

type WorkerResult struct {
	ID           string
	Value        FuncResult
	HasUserError bool
	ProcBegin    time.Time
	ProcEnd      time.Time
}

// WorkerResult is a flag equivalent
// to res.Value == nil - i.e. the result
// has no value at all (which is not the
// same as e.g. a concordance with zero lines).
func (res WorkerResult) IsEmpty() bool {
	return res.Value == nil
}
