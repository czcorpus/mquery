// Copyright 2023 Tomas Machalek <tomas.machalek@gmail.com>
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

package monitoring

import (
	"time"

	"github.com/czcorpus/hltscl"
)

type Conf struct {
	DB hltscl.PgConf `json:"db"`

	// InstanceName identifies this MQuery instance in the monitoring data
	// (all instances may write to the same tables). If empty,
	// "[hostname]:[listenPort]" is used.
	InstanceName string `json:"instanceName"`

	// WorkersSampleIntervalSecs specifies how often the API server stores
	// the state of workers and of the query queue (default: 30)
	WorkersSampleIntervalSecs int `json:"workersSampleIntervalSecs"`
}

func (conf *Conf) WorkersSampleInterval() time.Duration {
	return time.Duration(conf.WorkersSampleIntervalSecs) * time.Second
}
