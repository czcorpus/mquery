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

package rdb

import (
	"encoding/json"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/merror"
	"math"
	"strings"
	"time"
)

const (
	ResultWorkerPerformance = "workerPerformance"
)

type JobLog struct {
	WorkerID string    `json:"workerId"`
	Func     string    `json:"func"`
	Begin    time.Time `json:"begin"`
	End      time.Time `json:"end"`
	Err      error     `json:"error"`

	// IsUserError marks errors caused by user input (e.g. CQL syntax),
	// so that monitoring can tell them apart from system failures.
	IsUserError bool `json:"isUserError"`

	// IsTimeout marks jobs for which no worker result arrived in time.
	IsTimeout bool `json:"isTimeout"`

	// QueueWait is the time between publishing the query and a worker
	// starting to process it. It is nil if unknown (e.g. timeout).
	QueueWait *time.Duration `json:"queueWait,omitempty"`
}

func (jl *JobLog) TimeSpent() time.Duration {
	return jl.End.Sub(jl.Begin)
}

func (jl *JobLog) ToJSON() (string, error) {
	ans, err := json.Marshal(jl)
	if err != nil {
		return "", err
	}
	return string(ans), nil
}

// NormRound performs a normalized rounding to
// the three decimal places so we can provide
// consistent rounding across all the results
func NormRound(val float64) float64 {
	return math.Round(val*1000) / 1000
}

// IsUserError tells whether err has been caused by the user's input (e.g.
// an invalid query) rather than by a system failure. Besides MQuery's own
// input errors, these are Manatee's query errors - syntax errors and
// references to attributes or structures the corpus does not have
// (AttrNotFound). The latter counts only along with a position in the query,
// as Manatee reports also an attribute missing due to a corpus misconfiguration
// as AttrNotFound, which is a system error.
//
// Errors of operations of a chain following the base query are considered
// user errors too, as they are caused by the operation arguments.
func IsUserError(err error) bool {
	switch tErr := err.(type) {
	case *merror.InputError, merror.InputError:
		return true
	case *concops.OpError:
		if tErr.Code == concops.ErrCodeCQLSyntaxError || tErr.Code == concops.ErrCodeInvalidOp ||
			tErr.Index > 0 {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "syntax error,") {
		return true
	}
	return strings.Contains(msg, "attrnotfound") && strings.Contains(msg, "near position")
}
