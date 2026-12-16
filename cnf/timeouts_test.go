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

package cnf

import (
	"testing"
	"time"

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/conccache"
	"github.com/czcorpus/mquery/rdb"
	"github.com/stretchr/testify/assert"
)

func mkTimeoutsConf(write, answer, async int) *Conf {
	conf := &Conf{
		ServerWriteTimeoutSecs: write,
		Redis:                  &rdb.Conf{QueryAnswerTimeoutSecs: answer},
		CorporaSetup:           &corpus.CorporaSetup{},
	}
	if async > 0 {
		conf.CorporaSetup.ConcCache = &conccache.Conf{Dir: "/cache", AsyncTimeLimitSecs: async}
	}
	return conf
}

func TestTimeoutProblems(t *testing.T) {
	tests := []struct {
		name                 string
		write, answer, async int
		expected             []string
	}{
		{"ok", 1830, 1800, 1200, nil},
		{"ok without cache", 130, 120, 0, nil},
		{"unlimited write", -1, 1800, 1200, nil},
		{"write equals answer", 120, 120, 0, []string{"serverWriteTimeoutSecs"}},
		{"default answer timeout", 30, 0, 0, []string{"serverWriteTimeoutSecs"}},
		{"async too long", 130, 120, 600, []string{"asyncTimeLimitSecs"}},
		{"both", 60, 120, 600, []string{"serverWriteTimeoutSecs", "asyncTimeLimitSecs"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			problems := mkTimeoutsConf(tc.write, tc.answer, tc.async).timeoutProblems()
			if assert.Len(t, problems, len(tc.expected)) {
				for i, v := range tc.expected {
					assert.Contains(t, problems[i], v)
				}
			}
		})
	}
}

func TestMinClientTimeout(t *testing.T) {
	assert.Equal(t, 1840*time.Second, mkTimeoutsConf(1830, 1800, 0).MinClientTimeout())
	assert.Equal(t, 1810*time.Second, mkTimeoutsConf(-1, 1800, 0).MinClientTimeout())
	assert.Equal(t, 70*time.Second, mkTimeoutsConf(30, 0, 0).MinClientTimeout())
}
