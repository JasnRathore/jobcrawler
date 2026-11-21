package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"db"
)

const dashboardMaxRunLogBytes = 256 << 10

type dashboardRunKind string

const (
	dashboardRunDiscover    dashboardRunKind = "discover"
	dashboardRunUpdateJobs  dashboardRunKind = "update-jobs"
	dashboardRunBenchmark   dashboardRunKind = "benchmark"
	dashboardRunProxyGather dashboardRunKind = "proxy-refresh"
	dashboardRunProxyFilter dashboardRunKind = "proxy-filter"
)

func dashboardRunLabel(kind dashboardRunKind) string {
	switch kind {
	case dashboardRunDiscover:
		return "Discover companies"
	case dashboardRunUpdateJobs:
		return "Update jobs"
	case dashboardRunBenchmark:
		return "Benchmark"
	case dashboardRunProxyGather:
		return "Gather proxy lists"
	case dashboardRunProxyFilter:
		return "Filter proxy list"
	}
	return string(kind)
}

type dashboardRunStatus string

const (
	dashboardRunIdle      dashboardRunStatus = "idle"
	dashboardRunRunning   dashboardRunStatus = "running"
	dashboardRunSucceeded dashboardRunStatus = "succeeded"
	dashboardRunFailed    dashboardRunStatus = "failed"
	dashboardRunCancelled dashboardRunStatus = "cancelled"
)

// dashboardRunState is the mutable state of one in-flight or last-finished
// task. It is also the io.Writer that captures everything the task logs so
// the browser can stream it.
type dashboardRunState struct {
	mu      sync.Mutex
	log     bytes.Buffer
	kind    dashboardRunKind
	label   string
	started time.Time
	ended   time.Time
	running bool
	status  dashboardRunStatus
	message string
}

func (s *dashboardRunState) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.log.Len() < dashboardMaxRunLogBytes {
		s.log.Write(p)
	}
	return len(p), nil
}

func (s *dashboardRunState) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *dashboardRunState) finish(err, cancelErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.ended = time.Now()
	switch {
	case errors.Is(cancelErr, context.Canceled):
		s.status = dashboardRunCancelled
		s.message = "Task cancelled."
		s.log.WriteString("\nTask cancelled.\n")
	case err != nil:
		s.status = dashboardRunFailed
		s.message = err.Error()
		fmt.Fprintf(&s.log, "\nError: %v\n", err)
	default:
		s.status = dashboardRunSucceeded
		s.message = "Task finished successfully."
		s.log.WriteString("\nTask finished successfully.\n")
	}
}

func (s *dashboardRunState) snapshot() dashboardRunSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return dashboardRunSnapshot{
		Kind: s.kind, Label: s.label, Status: s.status, Message: s.message,
		Log: s.log.String(), Running: s.running, Elapsed: dashboardRunElapsed(s.started, s.ended, s.running),
	}
}

type dashboardRunSnapshot struct {
	Kind    dashboardRunKind
	Label   string
	Status  dashboardRunStatus
	Message string
	Log     string
	Running bool
	Elapsed string
}

func dashboardRunElapsed(started, ended time.Time, running bool) string {
	if started.IsZero() {
		return ""
	}
	end := ended
	if running {
		end = time.Now()
	}
	elapsed := end.Sub(started)
	if elapsed < 0 {
		elapsed = 0
	}
	return elapsed.Round(time.Second).String()
}

// dashboardRuns owns at most one running task and the shared database the
// tasks write to. It serializes log capture through the process logger.
type dashboardRuns struct {
	mu      sync.Mutex
	db      *db.DB
	ctx     context.Context
	current *dashboardRunState
	cancel  context.CancelFunc
}

func newDashboardRuns(ctx context.Context, database *db.DB) *dashboardRuns {
	return &dashboardRuns{ctx: ctx, db: database}
}

func (r *dashboardRuns) snapshot() dashboardRunSnapshot {
	r.mu.Lock()
	current := r.current
	r.mu.Unlock()
	if current == nil {
		return dashboardRunSnapshot{Status: dashboardRunIdle}
	}
	return current.snapshot()
}

func (r *dashboardRuns) start(kind dashboardRunKind, fn func(ctx context.Context, out io.Writer) error) error {
	r.mu.Lock()
	if r.current != nil && r.current.isRunning() {
		r.mu.Unlock()
		return errors.New("another task is already running; cancel it first")
	}
	ctx, cancel := context.WithCancel(r.ctx)
	state := &dashboardRunState{
		kind: kind, label: dashboardRunLabel(kind),
		started: time.Now(), running: true, status: dashboardRunRunning,
	}
	r.current = state
	r.cancel = cancel
	r.mu.Unlock()

	go func() {
		previous := log.Writer()
		// Everything the task logs also lands in its buffer, so the page can
		// stream it. Only one task runs at a time, so this is not contended.
		log.SetOutput(io.MultiWriter(previous, state))
		err := fn(ctx, state)
		cancelErr := ctx.Err()
		log.SetOutput(previous)
		state.finish(err, cancelErr)

		r.mu.Lock()
		if r.current == state {
			r.cancel = nil
		}
		r.mu.Unlock()
	}()
	return nil
}

func (r *dashboardRuns) cancelActive() bool {
	r.mu.Lock()
	current, cancel := r.current, r.cancel
	r.mu.Unlock()
	if current == nil || cancel == nil || !current.isRunning() {
		return false
	}
	cancel()
	return true
}

// dashboardRunParams is the parsed, validated input of one task request.
type dashboardRunParams struct {
	kind        dashboardRunKind
	provider    string
	words       string
	brute       bool
	resume      bool
	minLength   int
	maxLength   int
	workers     int
	rps         float64
	timeout     time.Duration
	cooldown    time.Duration
	proxiesPath string
	proxySave   string
	limit       int
	source      string
	output      string
	input       string
	failures    string
	rounds      int
	concurrency int
	allRounds   bool
	uniqueHosts bool
}

func dashboardRunParamsFromForm(form url.Values, base *cliOptions) (dashboardRunParams, error) {
	params := dashboardRunParams{
		kind:        dashboardRunKind(strings.TrimSpace(form.Get("kind"))),
		provider:    strings.TrimSpace(form.Get("provider")),
		words:       strings.TrimSpace(form.Get("words")),
		brute:       form.Get("brute") == "true",
		resume:      form.Get("resume") == "true",
		workers:     base.workers,
		rps:         base.rps,
		timeout:     base.requestTimeout,
		cooldown:    base.cooldown,
		proxiesPath: strings.TrimSpace(form.Get("proxies")),
		proxySave:   strings.TrimSpace(form.Get("proxy_save")),
		minLength:   base.minSlugLength,
		maxLength:   base.maxSlugLength,
		limit:       500,
		source:      strings.TrimSpace(form.Get("source")),
		output:      strings.TrimSpace(form.Get("output")),
		input:       strings.TrimSpace(form.Get("input")),
		failures:    strings.TrimSpace(form.Get("failures")),
		rounds:      2,
		concurrency: 64,
		allRounds:   form.Get("all_rounds") == "true",
		uniqueHosts: form.Get("unique_hosts") == "true",
	}
	var err error
	if params.workers, err = dashboardFormInt(form, "workers", params.workers); err != nil {
		return params, err
	}
	if params.rps, err = dashboardFormFloat(form, "rps", params.rps); err != nil {
		return params, err
	}
	if params.timeout, err = dashboardFormDuration(form, "timeout", params.timeout); err != nil {
		return params, err
	}
	if params.cooldown, err = dashboardFormDuration(form, "cooldown", params.cooldown); err != nil {
		return params, err
	}
	if params.minLength, err = dashboardFormInt(form, "min", params.minLength); err != nil {
		return params, err
	}
	if params.maxLength, err = dashboardFormInt(form, "max", params.maxLength); err != nil {
		return params, err
	}
	if params.limit, err = dashboardFormInt(form, "limit", params.limit); err != nil {
		return params, err
	}
	if params.rounds, err = dashboardFormInt(form, "rounds", params.rounds); err != nil {
		return params, err
	}
	if params.concurrency, err = dashboardFormInt(form, "concurrency", params.concurrency); err != nil {
		return params, err
	}
	if params.proxiesPath == "" {
		params.proxiesPath = "off"
	}
	switch params.kind {
	case dashboardRunDiscover, dashboardRunUpdateJobs, dashboardRunBenchmark,
		dashboardRunProxyGather, dashboardRunProxyFilter:
	default:
		return params, fmt.Errorf("unknown task %q", params.kind)
	}
	return params, nil
}

func dashboardFormInt(form url.Values, name string, fallback int) (int, error) {
	raw := strings.TrimSpace(form.Get(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a whole number", name)
	}
	return value, nil
}

func dashboardFormFloat(form url.Values, name string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(form.Get(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a number", name)
	}
	return value, nil
}

func dashboardFormDuration(form url.Values, name string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(form.Get(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a duration like 10s or 2m", name)
	}
	return value, nil
}

// startParams validates a task request and launches it.
func (r *dashboardRuns) startParams(params dashboardRunParams, base *cliOptions) error {
	switch params.kind {
	case dashboardRunProxyGather:
		output := params.output
		if output == "" || output == "-" {
			return errors.New("choose an output file so the gathered list is saved")
		}
		return r.start(params.kind, func(ctx context.Context, out io.Writer) error {
			return executeProxyRefresh(ctx, out, params.source, nil, params.limit, params.timeout, output, nil)
		})
	case dashboardRunProxyFilter:
		if params.input == "" {
			return errors.New("provide a proxy list file or URL to check")
		}
		output := params.output
		if output == "" || output == "-" {
			return errors.New("choose an output file so the verified list is saved")
		}
		cfg := proxyFilterConfig{
			rounds: params.rounds, concurrency: params.concurrency, timeout: params.timeout,
			allRounds: params.allRounds, buildClient: defaultProbeClient, probeURL: probeConnectivityURL,
		}
		if err := cfg.validate(); err != nil {
			return err
		}
		return r.start(params.kind, func(ctx context.Context, out io.Writer) error {
			return executeProxyFilter(ctx, out, params.input, cfg, params.uniqueHosts, output, params.failures)
		})
	}

	opts, provider, err := dashboardRunCLIOptions(params, base)
	if err != nil {
		return err
	}
	if params.kind == dashboardRunBenchmark {
		return r.start(params.kind, func(ctx context.Context, _ io.Writer) error {
			database, cleanup, err := newBenchmarkDatabase(ctx)
			if err != nil {
				return err
			}
			defer cleanup()
			return runWork(ctx, database, opts, provider, newBenchmarkStats())
		})
	}
	return r.start(params.kind, func(ctx context.Context, _ io.Writer) error {
		return runWork(ctx, r.db, opts, provider, nil)
	})
}

// dashboardRunCLIOptions maps a request onto the same cliOptions the command
// line builds, then reuses validateCLIOptions so the two front ends enforce
// identical rules.
func dashboardRunCLIOptions(params dashboardRunParams, base *cliOptions) (*cliOptions, string, error) {
	minLength, maxLength := params.minLength, params.maxLength
	if minLength < 1 {
		minLength = base.minSlugLength
	}
	if maxLength < 1 {
		maxLength = base.maxSlugLength
	}
	opts := &cliOptions{
		words:             params.words,
		brute:             params.brute,
		resume:            params.resume,
		bench:             params.kind == dashboardRunBenchmark,
		update:            params.kind == dashboardRunUpdateJobs,
		updateJobs:        params.kind == dashboardRunUpdateJobs,
		workers:           params.workers,
		rps:               params.rps,
		requestTimeout:    params.timeout,
		cooldown:          params.cooldown,
		proxiesPath:       params.proxiesPath,
		proxyFailures:     base.proxyFailures,
		proxyProbeTimeout: base.proxyProbeTimeout,
		proxySavePath:     params.proxySave,
		minSlugLength:     minLength,
		maxSlugLength:     maxLength,
		providerFlags:     make(map[string]*bool),
	}
	switch params.kind {
	case dashboardRunDiscover, dashboardRunBenchmark:
		if params.words == "" && !params.brute {
			return nil, "", errors.New("provide a word list file, enable brute force, or both")
		}
		selected := params.provider
		if selected == "" {
			selected = providerGreenhouse
		}
		if !supportedProvider(selected) {
			return nil, "", fmt.Errorf("unknown provider %q", selected)
		}
		for _, name := range registeredProviders() {
			flag := name == selected
			opts.providerFlags[name] = &flag
		}
	case dashboardRunUpdateJobs:
	default:
		return nil, "", fmt.Errorf("unsupported task %q", params.kind)
	}
	if params.words != "" {
		if _, err := os.Stat(params.words); err != nil {
			return nil, "", fmt.Errorf("word list %s: %v", params.words, err)
		}
	}
	provider, err := validateCLIOptions(opts)
	if err != nil {
		return nil, "", err
	}
	return opts, provider, nil
}

// dashboardRunsView is what the template renders for the runs page.
type dashboardRunsView struct {
	Status      dashboardRunStatus
	Kind        dashboardRunKind
	Label       string
	Message     string
	Elapsed     string
	Log         string
	Running     bool
	Error       string
	Providers   []string
	Workers     int
	RPS         float64
	Timeout     string
	Cooldown    string
	Proxies     string
	MinLength   int
	MaxLength   int
	Limit       int
	Rounds      int
	Concurrency int
}

func dashboardRunsViewFor(runs *dashboardRuns, opts *cliOptions) dashboardRunsView {
	snapshot := runs.snapshot()
	return dashboardRunsView{
		Status: snapshot.Status, Kind: snapshot.Kind, Label: snapshot.Label,
		Message: snapshot.Message, Elapsed: snapshot.Elapsed, Log: snapshot.Log,
		Running: snapshot.Running, Providers: registeredProviders(),
		Workers: opts.workers, RPS: opts.rps,
		Timeout: opts.requestTimeout.String(), Cooldown: opts.cooldown.String(),
		Proxies: opts.proxiesPath, MinLength: opts.minSlugLength, MaxLength: opts.maxSlugLength,
		Limit: 500, Rounds: 2, Concurrency: 64,
	}
}

func renderDashboardRunsPage(w http.ResponseWriter, ctx context.Context, database *db.DB, view dashboardRunsView, status int) {
	count, err := database.BookmarkCount(ctx)
	if err != nil {
		log.Printf("count bookmarks: %v", err)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != 0 {
		w.WriteHeader(status)
	}
	if err := dashboardPageTemplate.Execute(w, dashboardHome{
		BookmarkCount:         count,
		DataManagementEnabled: true,
		RunsEnabled:           true,
		Tables:                database.ManagedTableNames(),
		RunsView:              true,
		Runs:                  view,
	}); err != nil {
		log.Printf("render dashboard runs page: %v", err)
	}
}

func dashboardRunsHandler(runs *dashboardRuns, opts *cliOptions) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/runs", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			renderDashboardRunsPage(w, r.Context(), runs.db, dashboardRunsViewFor(runs, opts), 0)
		case http.MethodPost:
			if !dashboardSameOrigin(r) {
				http.Error(w, "cross-origin task requests are not allowed", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "invalid form submission", http.StatusBadRequest)
				return
			}
			params, err := dashboardRunParamsFromForm(r.Form, opts)
			if err == nil {
				err = runs.startParams(params, opts)
			}
			if err != nil {
				view := dashboardRunsViewFor(runs, opts)
				view.Error = err.Error()
				renderDashboardRunsPage(w, r.Context(), runs.db, view, http.StatusBadRequest)
				return
			}
			http.Redirect(w, r, "/runs", http.StatusSeeOther)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/runs/cancel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !dashboardSameOrigin(r) {
			http.Error(w, "cross-origin task requests are not allowed", http.StatusForbidden)
			return
		}
		runs.cancelActive()
		http.Redirect(w, r, "/runs", http.StatusSeeOther)
	})
	mux.HandleFunc("/runs/log", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		snapshot := runs.snapshot()
		view := dashboardRunsView{
			Status: snapshot.Status, Kind: snapshot.Kind, Label: snapshot.Label,
			Message: snapshot.Message, Elapsed: snapshot.Elapsed, Log: snapshot.Log, Running: snapshot.Running,
		}
		if err := dashboardRunPanelTemplate.Execute(w, view); err != nil {
			log.Printf("render run panel: %v", err)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !dashboardRequestHostIsLoopback(r.Host) {
			http.Error(w, "tasks are available only through a loopback host", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// dashboardRunPanelHTML is parsed into both the dashboard page (so the runs
// view embeds it) and the standalone template the log endpoint streams.
const dashboardRunPanelHTML = `<section id="run-panel" class="run-panel{{if .Running}} running{{end}}"
	hx-get="/runs/log" hx-trigger="{{if .Running}}every 1s{{end}}" hx-swap="outerHTML">
	<div class="run-head">
		<span class="run-badge">{{if .Running}}Running{{else if .Message}}{{.Status}}{{else}}Idle{{end}}</span>
		<strong class="run-title">{{if .Label}}{{.Label}}{{else}}No task running{{end}}</strong>
		{{if .Elapsed}}<span class="run-elapsed">{{.Elapsed}}</span>{{end}}
		{{if .Running}}<form method="post" action="/runs/cancel" class="run-cancel"><button class="danger" type="submit">Cancel task</button></form>{{end}}
	</div>
	{{if .Message}}<p class="run-message">{{.Message}}</p>{{end}}
	<pre class="run-log">{{.Log}}</pre>
</section>`

var dashboardRunPanelTemplate = template.Must(template.New("run-panel").Parse(dashboardRunPanelHTML))

// The runs page embeds the same panel the log endpoint streams, so both stay
// in sync as the task's state and log change.
func init() {
	template.Must(dashboardPageTemplate.New("run-panel").Parse(dashboardRunPanelHTML))
}
