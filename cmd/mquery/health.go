// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//                Faculty of Arts, Charles University
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"net/http"
	"time"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery/rdb"
	"github.com/gin-gonic/gin"
)

const (
	healthCheckTimeout = 3 * time.Second

	HealthStatusOK      = "ok"
	HealthStatusFailing = "failing"
)

type healthAdapter interface {
	Ping(ctx context.Context) error
	NumQueryListeners(ctx context.Context) (int64, error)
	QueueLength(ctx context.Context) (int64, error)
	GetWorkerStatuses(ctx context.Context) ([]rdb.WorkerStatus, error)
}

type healthCheckItem struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type workersHealth struct {
	healthCheckItem
	Connected int64 `json:"connected"`

	// Busy is the number of workers currently processing a query
	// (based on worker heartbeats; nil if unavailable)
	Busy *int `json:"busy,omitempty"`
}

type queueHealth struct {
	healthCheckItem
	Length int64 `json:"length"`
}

type HealthResponse struct {
	Status  string          `json:"status"`
	Redis   healthCheckItem `json:"redis"`
	Workers workersHealth   `json:"workers"`
	Queue   queueHealth     `json:"queue"`
}

func checkHealth(ctx context.Context, radapter healthAdapter) HealthResponse {
	var ans HealthResponse

	if err := radapter.Ping(ctx); err != nil {
		ans.Redis.Error = err.Error()
		ans.Workers.Error = "Redis unavailable"
		ans.Queue.Error = "Redis unavailable"
		ans.Status = HealthStatusFailing
		return ans
	}
	ans.Redis.OK = true

	numWorkers, err := radapter.NumQueryListeners(ctx)
	if err != nil {
		ans.Workers.Error = err.Error()

	} else if numWorkers == 0 {
		ans.Workers.Error = "no workers connected"

	} else {
		ans.Workers.OK = true
		ans.Workers.Connected = numWorkers
	}

	// busy workers are informative only (older workers may not send heartbeats)
	if statuses, err := radapter.GetWorkerStatuses(ctx); err == nil {
		var numBusy int
		for _, st := range statuses {
			if st.IsBusy() {
				numBusy++
			}
		}
		ans.Workers.Busy = &numBusy
	}

	// queue length is informative only - it does not affect the overall status
	// as there is no universally valid threshold
	qLen, err := radapter.QueueLength(ctx)
	if err != nil {
		ans.Queue.Error = err.Error()

	} else {
		ans.Queue.OK = true
		ans.Queue.Length = qLen
	}

	if ans.Redis.OK && ans.Workers.OK {
		ans.Status = HealthStatusOK

	} else {
		ans.Status = HealthStatusFailing
	}
	return ans
}

// mkHealthCheck godoc
// @Summary      HealthCheck
// @Description  Tests whether the service is able to process queries, i.e. whether
// @Description  Redis is available and at least one worker is connected. Also reports
// @Description  the number of connected workers and the number of queries waiting
// @Description  in the queue. Responds with status 503 if the service is not operational.
// @Produce      json
// @Success      200 {object} HealthResponse
// @Failure      503 {object} HealthResponse
// @Router       /health [get]
func mkHealthCheck(radapter *rdb.Adapter) func(ctx *gin.Context) {
	return func(ctx *gin.Context) {
		tctx, cancel := context.WithTimeout(ctx.Request.Context(), healthCheckTimeout)
		defer cancel()
		ans := checkHealth(tctx, radapter)
		status := http.StatusOK
		if ans.Status != HealthStatusOK {
			status = http.StatusServiceUnavailable
		}
		uniresp.WriteJSONResponseWithStatus(ctx.Writer, status, ans)
	}
}
