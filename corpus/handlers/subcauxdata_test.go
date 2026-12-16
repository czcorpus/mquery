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
	"os"
	"path/filepath"
	"testing"

	"github.com/czcorpus/mquery/corpus"
	"github.com/stretchr/testify/assert"
)

func TestMissingSubcNorms(t *testing.T) {
	subcPath := filepath.Join(t.TempDir(), "data.subc")
	conf := &corpus.MQCorpusSetup{}
	alignedConf := &corpus.MQCorpusSetup{}
	assert.NoError(t, os.WriteFile(
		corpus.SubcNormsDataPath(subcPath, "doc.existing"), []byte{}, 0644))

	for _, tst := range []struct {
		name     string
		qp       queryProps
		attr     string
		expected bool
	}{
		{"missing", queryProps{savedSubcorpus: subcPath, corpusConf: conf, activeConf: conf}, "doc.genre", true},
		{"existing", queryProps{savedSubcorpus: subcPath, corpusConf: conf, activeConf: conf}, "doc.existing", false},
		{"no subcorpus", queryProps{corpusConf: conf, activeConf: conf}, "doc.genre", false},
		{"positional attr", queryProps{savedSubcorpus: subcPath, corpusConf: conf, activeConf: conf}, "lemma", false},
		{"invalid attr", queryProps{savedSubcorpus: subcPath, corpusConf: conf, activeConf: conf}, "-o/tmp/x.genre", false},
		{"switched corpus", queryProps{savedSubcorpus: subcPath, corpusConf: conf, activeConf: alignedConf}, "doc.genre", false},
	} {
		ans, err := missingSubcNorms(tst.qp, tst.attr)
		assert.NoError(t, err, tst.name)
		assert.Equal(t, tst.expected, ans, tst.name)
	}
}
