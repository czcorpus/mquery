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

import (
	"fmt"
	"time"
)

type Conf struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	DB       int    `json:"db"`
	Password string `json:"password"`
	// ChannelQuery is a Pub/Sub channel used to notify workers about new queries.
	// Note that Redis Pub/Sub is shared by all the databases of a Redis server
	// so if multiple MQuery instances use the same server, each must have its
	// own channel. If empty, "mqueryQueries:db[DB number]" is used.
	ChannelQuery           string `json:"channelQuery"`
	ChannelResultPrefix    string `json:"channelResultPrefix"`
	QueryAnswerTimeoutSecs int    `json:"queryAnswerTimeoutSecs"`
	AllowCustomTimeouts    bool   `json:"allowCustomTimeouts"`
}

// QueryAnswerTimeout returns a configured (or default) max. time
// the API server waits for a worker result.
func (conf *Conf) QueryAnswerTimeout() time.Duration {
	if conf.QueryAnswerTimeoutSecs == 0 {
		return DefaultQueryAnswerTimeout
	}
	return time.Duration(conf.QueryAnswerTimeoutSecs) * time.Second
}

func (conf *Conf) ServerInfo() string {
	return fmt.Sprintf("%s:%d", conf.Host, conf.Port)
}
