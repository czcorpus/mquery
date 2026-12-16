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
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

// clientTimeoutMargin is added to the longest possible processing time
// of a request when recommending a timeout to proxies and clients
// (connection overhead, transfer of the response)
const clientTimeoutMargin = 10 * time.Second

func (conf *Conf) serverWriteTimeout() time.Duration {
	return time.Duration(conf.ServerWriteTimeoutSecs) * time.Second
}

// timeoutProblems checks that the configured timeouts fit together, i.e. that
// each outer layer waits longer than the inner one:
//
//	async. concordance calculation < waiting for a worker < HTTP response
//
// The method expects default values to be already filled in.
func (conf *Conf) timeoutProblems() []string {
	ans := make([]string, 0, 2)
	answerTimeout := conf.Redis.QueryAnswerTimeout()
	// note: negative serverWriteTimeoutSecs means "no limit"
	if conf.ServerWriteTimeoutSecs >= 0 && conf.serverWriteTimeout() <= answerTimeout {
		ans = append(ans, fmt.Sprintf(
			"`serverWriteTimeoutSecs` (%v) should be greater than `redis.queryAnswerTimeoutSecs` (%v), "+
				"otherwise connections of long running queries are closed without any response",
			conf.serverWriteTimeout(), answerTimeout))
	}
	if conf.CorporaSetup != nil && conf.CorporaSetup.ConcCache.Enabled() {
		asyncLimit := conf.CorporaSetup.ConcCache.AsyncTimeLimit()
		if asyncLimit >= answerTimeout {
			ans = append(ans, fmt.Sprintf(
				"`corpora.concCache.asyncTimeLimitSecs` (%v) should be less than `redis.queryAnswerTimeoutSecs` (%v), "+
					"otherwise requests waiting for an asynchronously calculated concordance may time out "+
					"before the calculation finishes",
				asyncLimit, answerTimeout))
		}
	}
	return ans
}

// MinClientTimeout returns the minimum recommended response read timeout
// for proxies and clients of the API server.
func (conf *Conf) MinClientTimeout() time.Duration {
	return max(conf.serverWriteTimeout(), conf.Redis.QueryAnswerTimeout()) + clientTimeoutMargin
}

// LogClientTimeoutRecommendation informs an administrator how to set up
// software communicating with the API server.
func (conf *Conf) LogClientTimeoutRecommendation() {
	secs := int(conf.MinClientTimeout().Seconds())
	log.Info().
		Int("minTimeoutSecs", secs).
		Msgf("minimum recommended response read timeout on proxies and clients is %d seconds "+
			"(e.g. proxy_read_timeout in Nginx, timeout_secs of a KonText search backend)", secs)
}
