// Copyright 2023 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2023 Martin Zimandl <martin.zimandl@gmail.com>
// Copyright 2023 Institute of the Czech National Corpus,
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
	"embed"
	"fmt"
	"github.com/czcorpus/mquery/cmd/mquery/docs"
	"github.com/czcorpus/mquery/cnf"
	corpusActions "github.com/czcorpus/mquery/corpus/handlers"
	"github.com/czcorpus/mquery/corpus/infoload"
	"github.com/czcorpus/mquery/monitoring"
	"github.com/czcorpus/mquery/proxied"
	"github.com/czcorpus/mquery/rdb"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/czcorpus/cnc-gokit/logging"
	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

type apiServer struct {
	server       *http.Server
	conf         *cnf.Conf
	radapter     *rdb.Adapter
	infoProvider *infoload.Manatee
	statusWriter rdb.StatusWriter
}

//go:embed docs/swagger.json
var swaggerJSON embed.FS

func (api *apiServer) Start(ctx context.Context) {
	if !api.conf.Logging.Level.IsDebugMode() {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.New()
	engine.Use(gin.Recovery())
	engine.Use(additionalLogEvents())
	engine.Use(logging.GinMiddleware())
	engine.Use(uniresp.AlwaysJSONContentType())
	engine.Use(CORSMiddleware(api.conf))
	if api.conf.Auth.IsDefined() && !api.conf.Auth.ApplyToAdminActionsOnly {
		engine.Use(AuthRequired(api.conf))
	}
	if api.conf.Redis.AllowCustomTimeouts {
		engine.Use(CustomTimeoutMiddleware())
	}
	engine.NoMethod(uniresp.NoMethodHandler)
	engine.NoRoute(uniresp.NotFoundHandler)

	protectedRouter := engine.Group("/tools")
	if api.conf.Auth.IsDefined() {
		if api.conf.Auth.ApplyToAdminActionsOnly {
			protectedRouter.Use(AuthRequired(api.conf))

		}
	} else {
		protectedRouter.Use(func(ctx *gin.Context) {
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		})
	}

	ceActions := corpusActions.NewActions(
		api.conf, api.radapter, api.infoProvider, api.conf.Locales)

	engine.GET("/", mkServerInfo(api.conf))

	engine.GET("/health", mkHealthCheck(api.radapter))

	engine.GET("/privacy-policy", mkPrivacyPolicy(api.conf))

	if api.conf.APIDocsURLPath != "" {
		docs.SwaggerInfo.BasePath = api.conf.APIDocsURLPath
		log.Info().Str("prefix", docs.SwaggerInfo.BasePath).Msg("using custom path prefix for API Docs")
	}

	engine.GET("/docs/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	// also serve the JSON variant of the docs on the legacy URL:
	engine.GET(
		"/openapi",
		func(ctx *gin.Context) {
			jsonFile, err := swaggerJSON.ReadFile("docs/swagger.json")
			if err != nil {
				err = fmt.Errorf("Failed to read Swagger file: %w", err)
				uniresp.RespondWithErrorJSON(ctx, err, http.StatusInternalServerError)
				return
			}
			uniresp.WriteRawJSONResponse(ctx.Writer, jsonFile)
		},
	)

	protectedRouter.POST(
		"/split/:corpusId", ceActions.SplitCorpus)

	protectedRouter.DELETE(
		"/split/:corpusId", ceActions.DeleteSplit)

	protectedRouter.POST(
		"/subcorpus/:corpusId/:subcorpusId", ceActions.CreateSubcorpus)

	protectedRouter.DELETE(
		"/subcorpus/:corpusId/:subcorpusId", ceActions.DeleteSubcorpus)

	engine.POST(
		"/subc-aux-data/:corpusId", ceActions.SubcAuxData)

	engine.GET(
		"/info/:corpusId", ceActions.CorpusInfo)

	engine.GET(
		"/registry/:corpusId", ceActions.CorpusRegistry)

	engine.GET(
		"/corplist", ceActions.Corplist)

	engine.GET(
		"/subcorpus/:corpusId/:subcorpusId", ceActions.SubcorpusInfo)

	engine.GET(
		"/term-frequency/:corpusId", ceActions.TermFrequency)
	engine.POST(
		"/term-frequency/:corpusId", ceActions.TermFrequency)

	engine.GET(
		"/freqs/:corpusId", ceActions.FreqDistrib)
	engine.POST(
		"/freqs/:corpusId", ceActions.FreqDistrib)

	engine.GET(
		"/freqs-ml/:corpusId", ceActions.FreqsML)
	engine.POST(
		"/freqs-ml/:corpusId", ceActions.FreqsML)

	engine.GET(
		"/freqs2/:corpusId", ceActions.FreqDistribParallel)

	engine.GET(
		"/text-types-norms/:corpusId", ceActions.TextTypesNorms)

	engine.GET(
		"/text-types-streamed/:corpusId", ceActions.TextTypesStreamed)

	engine.GET(
		"/freqs-by-year-streamed/:corpusId", ceActions.FreqsByYears)

	engine.GET(
		"/text-types/:corpusId", ceActions.TextTypes)
	engine.POST(
		"/text-types/:corpusId", ceActions.TextTypes)

	engine.GET(
		"/text-types2/:corpusId", ceActions.TextTypesParallel)

	engine.GET(
		"/text-types-overview/:corpusId", ceActions.TextTypesOverview)

	engine.GET(
		"/text-types-avail-values/:corpusId", ceActions.TextTypesAvailValues)

	engine.GET(
		"/word-list/:corpusId", ceActions.WordList)
	engine.POST(
		"/word-list/:corpusId", ceActions.WordList)

	engine.POST(
		"/keywords/:corpusId", ceActions.Keywords)

	engine.GET(
		"/collocations/:corpusId", ceActions.Collocations)
	engine.POST(
		"/collocations/:corpusId", ceActions.Collocations)

	engine.GET(
		"/collocations-extended/:corpusId", ceActions.CollocationsExtended)

	engine.GET(
		"/word-forms/:corpusId/:lemma", ceActions.WordForms)

	engine.GET(
		"/other-forms/:corpusId/:wordForm", ceActions.OtherForms)

	engine.GET(
		"/conc-examples/:corpusId", ceActions.SyntaxConcordance) // TODO rename API endpoint (where is `syntax`?)

	engine.GET(
		"/conc-calc-status/:corpusId", ceActions.ConcCalcStatus)
	engine.POST(
		"/conc-calc-status/:corpusId", ceActions.ConcCalcStatus)

	engine.GET(
		"/concordance/:corpusId", ceActions.Concordance)
	engine.POST(
		"/concordance/:corpusId", ceActions.Concordance)

	engine.GET(
		"/token-context/:corpusId", ceActions.TokenContext)

	engine.POST(
		"/corp-regions/:corpusId", ceActions.CorpRegions)

	engine.GET(
		"/conc-distribution/:corpusId", ceActions.ConcDistribution)
	engine.POST(
		"/conc-distribution/:corpusId", ceActions.ConcDistribution)

	engine.GET(
		"/sentences/:corpusId", ceActions.Sentences)
	engine.POST(
		"/sentences/:corpusId", ceActions.Sentences)

	if api.conf.CorporaSetup.AudioFilesDir != "" {
		engine.GET(
			"/audio/:corpusId", ceActions.Audio)

	} else {
		log.Warn().Msg("the audio files location not specified, endpoint /audio/:corpusId will be disabled")
	}

	if api.conf.CQLTranslatorURL != "" {
		ctActions := proxied.NewActions(api.conf.CQLTranslatorURL)
		engine.GET("/translate", ctActions.RemoteQueryTranslator)
		log.Info().Str("url", api.conf.CQLTranslatorURL).Msg("enabling CQL translator proxy")

	} else {
		log.Info().Msg("CQL translator proxy not specified - /translate endpoint will be disabled")
	}

	log.Info().Msgf("starting to listen at %s:%d", api.conf.ListenAddress, api.conf.ListenPort)
	api.server = &http.Server{
		Handler:      engine,
		Addr:         fmt.Sprintf("%s:%d", api.conf.ListenAddress, api.conf.ListenPort),
		WriteTimeout: time.Duration(api.conf.ServerWriteTimeoutSecs) * time.Second,
		ReadTimeout:  time.Duration(api.conf.ServerReadTimeoutSecs) * time.Second,
	}
	go func() {
		if err := api.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("server error")
		}
	}()

}

func (s *apiServer) Stop(ctx context.Context) error {
	log.Warn().Msg("shutting down MQuery HTTP API server")
	return s.server.Shutdown(ctx)
}

func runApiServer(
	conf *cnf.Conf,
) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var statusWriter rdb.StatusWriter
	var tsWriter *monitoring.TimescaleDBWriter
	var err error

	if conf.Monitoring != nil {
		tsWriter, err = monitoring.NewTimescaleDBWriter(
			ctx,
			conf.Monitoring.DB,
			conf.TimezoneLocation(),
			monitoringInstanceName(conf),
		)
		if err != nil {
			log.Fatal().Err(err).Msg("failed to initialize status writer")
			return
		}
		tsWriter.Start(ctx)
		statusWriter = tsWriter
		log.Warn().Str("host", conf.Monitoring.DB.Host).Msg("initialized status writer")

	} else {
		log.Warn().Msg("status writer not specified - NullStatusWriter will be used")
		statusWriter = new(NullStatusWriter)
	}

	radapter := rdb.NewAdapter(conf.Redis, ctx, statusWriter)
	err = radapter.TestConnection(redisConnectionTestTimeout)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to connect to Redis")
		return
	}
	infoProvider := infoload.NewManatee(radapter, conf.CorporaSetup)
	server := newAPIServer(conf, radapter, infoProvider, statusWriter)

	services := []service{server}
	if tsWriter != nil {
		services = append(
			services,
			monitoring.NewWorkersSampler(radapter, tsWriter, conf.Monitoring.WorkersSampleInterval()),
		)
	}
	for _, m := range services {
		m.Start(ctx)
	}
	<-ctx.Done()
	log.Warn().Msg("shutdown signal received")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for _, s := range services {
		wg.Add(1)
		go func(srv service) {
			defer wg.Done()
			if err := srv.Stop(shutdownCtx); err != nil {
				log.Error().Err(err).Type("service", srv).Msg("Error shutting down service")
			}
		}(s)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		log.Info().Msg("Graceful shutdown completed")
	case <-shutdownCtx.Done():
		log.Warn().Msg("Shutdown timed out")
	}
}

// monitoringInstanceName returns a name identifying this instance
// in monitoring data
func monitoringInstanceName(conf *cnf.Conf) string {
	if conf.Monitoring.InstanceName != "" {
		return conf.Monitoring.InstanceName
	}
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	ans := fmt.Sprintf("%s:%d", host, conf.ListenPort)
	log.Warn().
		Str("instanceName", ans).
		Msg("monitoring.instanceName not specified, using default")
	return ans
}

func newAPIServer(
	conf *cnf.Conf,
	radapter *rdb.Adapter,
	infoProvider *infoload.Manatee,
	statusWriter rdb.StatusWriter,
) *apiServer {
	return &apiServer{
		conf:         conf,
		radapter:     radapter,
		infoProvider: infoProvider,
		statusWriter: statusWriter,
	}
}
