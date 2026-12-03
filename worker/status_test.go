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

package worker

import (
	"errors"
	"testing"

	"github.com/czcorpus/mquery/merror"
	"github.com/stretchr/testify/assert"
)

func TestStatusTracker(t *testing.T) {
	st := newStatusTracker("1", "host", 123)

	st.jobStarted("concordance")
	snap := st.snapshot()
	assert.True(t, snap.IsBusy())
	assert.Equal(t, "concordance", snap.CurrentFunc)
	st.setOutcome(nil)
	st.jobFinished()

	st.jobStarted("freqDistrib")
	st.setOutcome(errors.New("manatee failure"))
	st.jobFinished()

	st.jobStarted("freqDistrib")
	st.setOutcome(merror.InputError{Msg: "bad query"})
	st.jobFinished()

	st.jobAbandoned()
	st.panicked()

	snap = st.snapshot()
	assert.False(t, snap.IsBusy())
	assert.True(t, snap.BusySince.IsZero())
	assert.Equal(t, int64(3), snap.JobsDone)
	assert.Equal(t, int64(1), snap.JobsFailed) // user errors are not failures
	assert.Equal(t, int64(1), snap.JobsAbandoned)
	assert.Equal(t, int64(1), snap.Panics)
	assert.Equal(t, "host:1", snap.Key())
}
