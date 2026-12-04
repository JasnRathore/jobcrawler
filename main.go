package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/time/rate"

	"db"
)

const baseURL = "https://boards-api.greenhouse.io/v1/boards/%s"

var (
	alphabet = "abcdefghijklmnopqrstuvwxyz"
	nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)
)

type cliOptions struct {
	words            string
	brute            bool
	bench            bool
	update           bool
	updateJobs       bool
	dashboard        bool
	resume           bool
	provider         string
	dashboardAddress string
	workers          int
	rps              float64
	requestTimeout   time.Duration
	cooldown         time.Duration
	proxiesPath      string
	proxyReuseGap    time.Duration
	proxyFailures    int
	proxySavePath    string
	minSlugLength    int
	maxSlugLength    int
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	log.SetOutput(colorLogWriter{out: os.Stderr, enabled: colorsEnabled(os.Stderr)})
	return newRootCommand().Execute()
}

const rootLong = `Crawler checks company slugs against applicant-tracking (ATS) providers,
saves discovered boards to the local database, refreshes their job
listings, and serves a dashboard for searching and bookmarking those jobs.

Run one command per task:

  discover words FILE  check a company-name list
  discover brute       check a brute-force slug range
  update               refresh stored listings for every known company
  dashboard            serve the local job dashboard
  bench                benchmark without writing to the database
  proxy refresh        gather public proxy lists for review
  proxy filter         live-check a proxy list

Word-list candidates are checked before brute-force candidates. Every
target request shares one --rps limiter. A rate limit cools its route and
rotates; an access-control or challenge response stops the provider for
the run. Brute-force progress resumes with --resume.

Proxy routing is opt-in with --proxies. Only send traffic you are
authorized to send. See README.md for workflows and safety notes.`

func newRootCommand() *cobra.Command {
	return newRootCommandWithRunner(executeCLI)
}

type cliRunner func(*cliOptions, string) error

// newCLIOptions returns the shared defaults for one command invocation.
func newCLIOptions() *cliOptions {
	return &cliOptions{
		dashboardAddress: "127.0.0.1:8080",
		workers:          64,
		rps:              50,
		requestTimeout:   10 * time.Second,
		cooldown:         2 * time.Minute,
		proxiesPath:      "",
		proxyFailures:    5,
		minSlugLength:    4,
		maxSlugLength:    5,
	}
}

func newRootCommandWithRunner(runner cliRunner) *cobra.Command {
	root := &cobra.Command{
		Use:           "crawler",
		Short:         "Discover and update job-board data",
		Long:          rootLong,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetHelpFunc(coloredHelp)
	root.AddCommand(
		newDiscoverCommand(runner),
		newUpdateCommand(runner),
		newDashboardCommand(runner),
		newBenchCommand(runner),
		newProxyCommand(),
	)
	return root
}

func runCLICommand(opts *cliOptions, runner cliRunner) error {
	provider, err := validateCLIOptions(opts)
	if err != nil {
		return err
	}
	return runner(opts, provider)
}

func addProviderFlag(cmd *cobra.Command, opts *cliOptions) {
	cmd.Flags().StringVarP(&opts.provider, "provider", "p", "", "job-board provider: "+strings.Join(registeredProviders(), ", "))
	_ = cmd.MarkFlagRequired("provider")
}

func addRequestFlags(cmd *cobra.Command, opts *cliOptions) {
	flags := cmd.Flags()
	flags.IntVarP(&opts.workers, "workers", "w", opts.workers, "concurrent workers shared by all request modes")
	flags.Float64VarP(&opts.rps, "rps", "r", opts.rps, "maximum aggregate requests per second across all workers")
	flags.DurationVarP(&opts.requestTimeout, "timeout", "t", opts.requestTimeout, "per-request HTTP timeout, for example 10s or 1m")
	flags.DurationVarP(&opts.cooldown, "cooldown", "d", opts.cooldown, "cap rate-limit cooling and the provider pause; access controls still stop")
}

func addProxyFlags(cmd *cobra.Command, opts *cliOptions) {
	flags := cmd.Flags()
	flags.StringVarP(&opts.proxiesPath, "proxies", "x", opts.proxiesPath, "JSON proxy list file or HTTPS URL; omit for direct egress")
	flags.DurationVarP(&opts.proxyReuseGap, "proxy-reuse-min", "g", 0, "minimum gap before one proxy may handle another request, per route")
	flags.IntVarP(&opts.proxyFailures, "proxy-failures", "f", opts.proxyFailures, "evict a proxy after this many consecutive failed requests")
	flags.StringVarP(&opts.proxySavePath, "proxy-save", "s", "", "write surviving proxies and their run stats to this JSON file")
}

func addBruteFlags(cmd *cobra.Command, opts *cliOptions) {
	flags := cmd.Flags()
	flags.IntVarP(&opts.minSlugLength, "min", "m", opts.minSlugLength, "minimum brute-force slug length")
	flags.IntVarP(&opts.maxSlugLength, "max", "M", opts.maxSlugLength, "maximum brute-force slug length, 13 at most")
	flags.BoolVarP(&opts.resume, "resume", "R", false, "resume or checkpoint brute-force progress")
}

func newDiscoverCommand(runner cliRunner) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Find company boards",
		Long: `Find company boards and add them to the local database.

  discover words FILE  check slugs generated from a company-name list
  discover brute        check every lowercase slug in a length range`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.SetHelpFunc(coloredHelp)
	cmd.AddCommand(newDiscoverWordsCommand(runner), newDiscoverBruteCommand(runner))
	return cmd
}

func newDiscoverWordsCommand(runner cliRunner) *cobra.Command {
	opts := newCLIOptions()
	cmd := &cobra.Command{
		Use:   "words FILE",
		Short: "Check slugs generated from a company-name list",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			opts.words = args[0]
			return runCLICommand(opts, runner)
		},
	}
	addProviderFlag(cmd, opts)
	addRequestFlags(cmd, opts)
	addProxyFlags(cmd, opts)
	return cmd
}

func newDiscoverBruteCommand(runner cliRunner) *cobra.Command {
	opts := newCLIOptions()
	cmd := &cobra.Command{
		Use:   "brute",
		Short: "Check every lowercase slug in a length range",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			opts.brute = true
			return runCLICommand(opts, runner)
		},
	}
	addProviderFlag(cmd, opts)
	addBruteFlags(cmd, opts)
	addRequestFlags(cmd, opts)
	addProxyFlags(cmd, opts)
	return cmd
}

func newUpdateCommand(runner cliRunner) *cobra.Command {
	opts := newCLIOptions()
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Refresh stored job listings for every known company",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			opts.update = true
			opts.updateJobs = true
			return runCLICommand(opts, runner)
		},
	}
	addRequestFlags(cmd, opts)
	addProxyFlags(cmd, opts)
	return cmd
}

func newDashboardCommand(runner cliRunner) *cobra.Command {
	opts := newCLIOptions()
	cmd := &cobra.Command{
		Use:   "dashboard",
		Short: "Serve the local job dashboard",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			opts.dashboard = true
			return runCLICommand(opts, runner)
		},
	}
	cmd.Flags().StringVarP(&opts.dashboardAddress, "addr", "a", opts.dashboardAddress, "dashboard listen address, for example 127.0.0.1:9090")
	return cmd
}

func newBenchCommand(runner cliRunner) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bench",
		Short: "Benchmark requests without changing the database",
		Long: `Benchmark requests against a temporary database.

  bench words FILE  benchmark slugs generated from a company-name list
  bench brute        benchmark every lowercase slug in a length range`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.SetHelpFunc(coloredHelp)
	cmd.AddCommand(newBenchWordsCommand(runner), newBenchBruteCommand(runner))
	return cmd
}

func newBenchWordsCommand(runner cliRunner) *cobra.Command {
	opts := newCLIOptions()
	cmd := &cobra.Command{
		Use:   "words FILE",
		Short: "Benchmark a word list",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			opts.bench = true
			opts.words = args[0]
			return runCLICommand(opts, runner)
		},
	}
	addProviderFlag(cmd, opts)
	addRequestFlags(cmd, opts)
	addProxyFlags(cmd, opts)
	return cmd
}

func newBenchBruteCommand(runner cliRunner) *cobra.Command {
	opts := newCLIOptions()
	cmd := &cobra.Command{
		Use:   "brute",
		Short: "Benchmark a brute-force range",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			opts.bench = true
			opts.brute = true
			return runCLICommand(opts, runner)
		},
	}
	addProviderFlag(cmd, opts)
	addBruteFlags(cmd, opts)
	addRequestFlags(cmd, opts)
	addProxyFlags(cmd, opts)
	return cmd
}

func validateCLIOptions(opts *cliOptions) (string, error) {
	minSlugLength, maxSlugLength := opts.minSlugLength, opts.maxSlugLength
	if minSlugLength < 1 || maxSlugLength < minSlugLength || (opts.brute && maxSlugLength > 13) {
		return "", fmt.Errorf("invalid length range: min=%d max=%d", minSlugLength, maxSlugLength)
	}
	if opts.workers < 1 {
		return "", errors.New("workers must be at least 1")
	}
	if opts.rps <= 0 {
		return "", errors.New("rps must be greater than 0")
	}
	if opts.requestTimeout <= 0 {
		return "", errors.New("timeout must be greater than 0")
	}
	if opts.cooldown < 0 {
		return "", errors.New("cooldown must not be negative")
	}
	if opts.proxyFailures < 1 {
		return "", errors.New("proxy failures must be at least 1")
	}
	if opts.resume && (!opts.brute || opts.bench || opts.words != "" || opts.dashboard || opts.update) {
		return "", errors.New("--resume requires a brute-force run and cannot be combined with words, bench, dashboard, or update")
	}
	if opts.update != opts.updateJobs {
		return "", errors.New("update mode is inconsistent")
	}
	if opts.bench && opts.update {
		return "", errors.New("bench cannot be combined with update")
	}
	if opts.dashboard && (opts.bench || opts.update) {
		return "", errors.New("dashboard cannot be combined with bench or update")
	}
	if opts.brute && maxSlugLength >= 6 {
		log.Printf("warning: brute force up to length %d means %d candidates",
			maxSlugLength, bruteCount(minSlugLength, maxSlugLength))
	}
	provider := strings.TrimSpace(opts.provider)
	if provider == "" {
		provider = providerGreenhouse
	}
	if !supportedProvider(provider) {
		return "", fmt.Errorf("unknown provider %q; choose one of: %s", provider, strings.Join(registeredProviders(), ", "))
	}
	return provider, nil
}

func executeCLI(opts *cliOptions, provider string) (returnErr error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The first interrupt unwinds gracefully through checkpoints and
	// result saving; a second one force-quits in case shutdown stalls.
	// signal.Notify fans every press out to all registrations, so count
	// them to keep the first press graceful.
	var interrupts int32
	quit := make(chan os.Signal, 4)
	signal.Notify(quit, os.Interrupt)
	go func() {
		for range quit {
			if atomic.AddInt32(&interrupts, 1) == 2 {
				log.Printf("second interrupt; exiting immediately")
				os.Exit(130)
			}
		}
	}()

	var (
		database       *db.DB
		err            error
		benchmarkClean func()
	)
	if opts.bench {
		database, benchmarkClean, err = newBenchmarkDatabase(ctx)
		if err != nil {
			return err
		}
		defer func() {
			if benchmarkClean != nil {
				benchmarkClean()
			}
		}()
	} else {
		config, configErr := loadDatabaseConfig(".env")
		if configErr != nil {
			return fmt.Errorf("load database configuration: %w", configErr)
		}
		if config.mode == "remote" {
			database, err = db.NewRemote(ctx, config.tursoURL, config.tursoToken)
			if err == nil {
				log.Print("connected directly to remote Turso database")
			}
		} else {
			database, err = db.New(ctx, config.localPath)
		}
		if err != nil {
			return err
		}
		defer func() {
			if err := database.Close(); err != nil {
				returnErr = errors.Join(returnErr, err)
			}
		}()
	}

	if opts.dashboard {
		// The dashboard serves local data; no remote requests, no pool needed.
		if opts.proxiesPath != "" && opts.proxiesPath != "off" {
			log.Printf("--proxies has no effect with --dashboard")
		}
		if opts.proxySavePath != "" {
			log.Printf("--proxy-save has no effect with --dashboard")
		}
		return serveDashboard(ctx, database, opts)
	}

	var stats *benchmarkStats
	if opts.bench {
		stats = newBenchmarkStats()
	}
	return runWork(ctx, database, opts, provider, stats)
}

// runWork executes the selected work mode against an already-open database.
// The CLI calls it once with the process context; the dashboard calls it for
// each "Run tasks" request with a cancellable per-run context, so both share
// the exact request, limiter, and proxy-pool setup.
func runWork(ctx context.Context, database *db.DB, opts *cliOptions, provider string, stats *benchmarkStats) error {
	client := newClient(opts.workers, opts.requestTimeout)
	burst := int(opts.rps)
	if burst < 1 {
		burst = 1
	}
	limiter := newRequestLimiter(rate.NewLimiter(rate.Limit(opts.rps), burst), opts.cooldown)
	var proxies *proxyPool
	var err error
	if opts.proxiesPath != "" && opts.proxiesPath != "off" {
		// Select one manual route without probing job-board endpoints. Its
		// transport health is learned only from the run's ordinary requests.
		proxies, err = loadProxyPool(ctx, opts.proxiesPath, proxyPoolConfig{
			minReuseGap:     opts.proxyReuseGap,
			maxFailures:     opts.proxyFailures,
			retryAfterFloor: time.Second,
			maxCooldown:     opts.cooldown,
		}, 0, opts.requestTimeout, "")
		if err != nil {
			return err
		}
		if opts.proxySavePath != "" {
			// Periodic flush catches a hard crash; the deferred save
			// covers both normal completion and cancellation (ctx
			// cancellation unwinds this function before the defer runs).
			defer saveProxyList(proxies, opts.proxySavePath)
			go flushProxyList(ctx, proxies, opts.proxySavePath)
		}
	} else {
		if opts.proxySavePath != "" {
			log.Printf("--proxy-save has no effect without --proxies")
		}
		if opts.proxyReuseGap != 0 {
			log.Printf("--proxy-reuse-min has no effect without --proxies")
		}
	}
	if opts.update && opts.updateJobs {
		return updateAllJobs(ctx, database, client, proxies, limiter, opts.workers)
	}

	pool := newCheckPool(ctx, client, proxies, limiter, database, stats, provider, opts.workers)

	seen := make(map[string]struct{})
	emit := func(slug string) bool {
		if len(slug) < opts.minSlugLength || len(slug) > opts.maxSlugLength {
			return true // out of range, skip but keep going
		}
		if _, ok := seen[slug]; ok {
			return true
		}
		_, submitted := pool.submit(slug)
		if submitted {
			seen[slug] = struct{}{}
			return true
		}
		return false
	}

	started := time.Now()
	if opts.words != "" {
		if err := feedWordlist(opts.words, emit); err != nil {
			log.Printf("wordlist: %v", err)
		}
	}
	pool.flush()
	providerStopErr := pool.providerStop()
	var runErr error
	if opts.words != "" {
		runErr = saveCheckFailures(pool, "failed.txt")
	}
	runErr = runBruteUnlessStopped(opts.brute, runErr, providerStopErr, func() error {
		return runBruteForce(ctx, pool, seen, database, opts.minSlugLength, opts.maxSlugLength, opts.resume, "failed.txt")
	})

	pool.close()
	// Interrupted runs leave checks whose results were only collected by
	// close(); persist them so failed.txt stays complete.
	if err := saveCheckFailures(pool, "failed.txt"); err != nil {
		log.Printf("save check failures: %v", err)
	}
	if stopErr := pool.providerStop(); errors.Is(stopErr, errProviderStopped) {
		runErr = stopErr
	}
	if stats != nil {
		stats.print(time.Since(started))
	}
	return runErr
}

func runBruteUnlessStopped(brute bool, runErr, providerStopErr error, runBrute func() error) error {
	if errors.Is(providerStopErr, errProviderStopped) {
		return providerStopErr
	}
	if brute && runErr == nil {
		return runBrute()
	}
	return runErr
}

// bruteCount returns how many candidates brute force would generate.
func bruteCount(min, max int) int64 {
	total := int64(0)
	for l := min; l <= max; l++ {
		n := int64(1)
		for i := 0; i < l; i++ {
			n *= int64(len(alphabet))
		}
		total += n
	}
	return total
}

func newBenchmarkDatabase(ctx context.Context) (*db.DB, func(), error) {
	dir, err := os.MkdirTemp("", "crawler-benchmark-")
	if err != nil {
		return nil, nil, fmt.Errorf("create temporary benchmark database directory: %w", err)
	}
	database, err := db.New(ctx, filepath.Join(dir, "benchmark.db"))
	if err != nil {
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			return nil, nil, fmt.Errorf("open temporary benchmark database: %w (cleanup failed: %v)", err, removeErr)
		}
		return nil, nil, fmt.Errorf("open temporary benchmark database: %w", err)
	}
	cleanup := func() {
		if err := database.Close(); err != nil {
			log.Printf("close temporary benchmark database: %v", err)
		}
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("remove temporary benchmark database: %v", err)
		}
	}
	return database, cleanup, nil
}

func newClient(workers int, timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   3 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        workers * 2,
		MaxIdleConnsPerHost: workers * 2,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 3 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if len(via) > 0 && req.URL.Host != via[0].URL.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func feedWordlist(path string, emit func(string) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		for _, v := range variants(sc.Text()) {
			if !emit(v) {
				return nil
			}
		}
	}
	return sc.Err()
}

// variants turns "Acme Corp, Inc." into likely slugs.
func variants(name string) []string {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, suf := range []string{", inc.", ", inc", " inc.", " inc", " llc", " ltd", " corp", " corporation", " co"} {
		n = strings.TrimSuffix(n, suf)
	}
	joined := nonAlnum.ReplaceAllString(n, "")
	hyphen := strings.Trim(nonAlnum.ReplaceAllString(n, "-"), "-")
	if joined == "" {
		return nil
	}
	return []string{joined, hyphen, joined + "hq", joined + "inc", joined + "careers"}
}

func checkCompany(
	ctx context.Context,
	client *http.Client,
	pool *proxyPool,
	limiter *requestLimiter,
	database *db.DB,
	slug string,
	stats *benchmarkStats,
) error {
	return checkProviderCompany(ctx, client, pool, limiter, database, providerGreenhouse, slug, stats)
}

func checkGreenhouseCompany(
	ctx context.Context,
	client *http.Client,
	pool *proxyPool,
	limiter *requestLimiter,
	database *db.DB,
	slug string,
	stats *benchmarkStats,
) error {
	return checkProviderCompany(ctx, client, pool, limiter, database, providerGreenhouse, slug, stats)
}

func logFoundCompany(provider, slug string) {
	log.Printf("Found %s company: %s", provider, slug)
}

var benchmarkLatencyBuckets = []time.Duration{
	time.Millisecond,
	2 * time.Millisecond,
	5 * time.Millisecond,
	10 * time.Millisecond,
	20 * time.Millisecond,
	50 * time.Millisecond,
	100 * time.Millisecond,
	250 * time.Millisecond,
	500 * time.Millisecond,
	time.Second,
	2 * time.Second,
	5 * time.Second,
	8 * time.Second,
}

type benchmarkStats struct {
	mu             sync.Mutex
	requests       uint64
	retries        uint64
	transportError uint64
	ok             uint64
	notFound       uint64
	rateLimited    uint64
	serverError    uint64
	otherStatus    uint64
	checks         uint64
	checkFailures  uint64
	totalLatency   time.Duration
	minLatency     time.Duration
	maxLatency     time.Duration
	latencyBuckets []uint64
}

func newBenchmarkStats() *benchmarkStats {
	return &benchmarkStats{latencyBuckets: make([]uint64, len(benchmarkLatencyBuckets)+1)}
}

func (s *benchmarkStats) recordRequest(latency time.Duration, status int, transportError, retry bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.requests++
	if retry {
		s.retries++
	}
	if transportError {
		s.transportError++
	} else {
		switch {
		case status >= 200 && status < 300:
			s.ok++
		case status == http.StatusNotFound:
			s.notFound++
		case status == http.StatusTooManyRequests:
			s.rateLimited++
		case status >= 500:
			s.serverError++
		default:
			s.otherStatus++
		}
	}

	s.totalLatency += latency
	if s.requests == 1 || latency < s.minLatency {
		s.minLatency = latency
	}
	if latency > s.maxLatency {
		s.maxLatency = latency
	}
	bucket := len(benchmarkLatencyBuckets)
	for i, upperBound := range benchmarkLatencyBuckets {
		if latency <= upperBound {
			bucket = i
			break
		}
	}
	s.latencyBuckets[bucket]++
}

func (s *benchmarkStats) recordCheck(failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.checks++
	if failed {
		s.checkFailures++
	}
}

func (s *benchmarkStats) print(elapsed time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	requestsPerSecond := float64(0)
	if elapsed > 0 {
		requestsPerSecond = float64(s.requests) / elapsed.Seconds()
	}
	average := time.Duration(0)
	if s.requests > 0 {
		average = s.totalLatency / time.Duration(s.requests)
	}

	log.Printf("Benchmark results:")
	log.Printf("  Duration: %s", elapsed.Round(time.Millisecond))
	log.Printf("  Candidate checks: %d (%d failed)", s.checks, s.checkFailures)
	log.Printf("  Requests: %d (%d retries), %.2f requests/sec", s.requests, s.retries, requestsPerSecond)
	log.Printf("  HTTP responses: 2xx=%d 404=%d 429=%d 5xx=%d other=%d transport-errors=%d",
		s.ok, s.notFound, s.rateLimited, s.serverError, s.otherStatus, s.transportError)
	log.Printf("  Latency: min=%s avg=%s p50=%s p95=%s p99=%s max=%s",
		s.minLatency, average, s.percentile(0.50), s.percentile(0.95), s.percentile(0.99), s.maxLatency)
}

func (s *benchmarkStats) percentile(percent float64) string {
	if s.requests == 0 {
		return "n/a"
	}

	target := uint64(float64(s.requests)*percent + 0.999999)
	var cumulative uint64
	for i, count := range s.latencyBuckets {
		cumulative += count
		if cumulative >= target {
			if i == len(benchmarkLatencyBuckets) {
				return ">" + benchmarkLatencyBuckets[i-1].String()
			}
			return "<=" + benchmarkLatencyBuckets[i].String()
		}
	}
	return "n/a"
}
