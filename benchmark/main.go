package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type BenchmarkReport struct {
	Timestamp   string           `json:"timestamp"`
	Config      RunConfig        `json:"config"`
	MainSuite   []ScenarioResult `json:"main_suite"`
	CryptoCurve []ScenarioResult `json:"crypto_curve"`
}

type RunConfig struct {
	GoURL           string `json:"go_url"`
	RustURL         string `json:"rust_url"`
	WarmupSec       int    `json:"warmup_sec"`
	DurationSec     int    `json:"duration_sec"`
	CurveDurSec     int    `json:"curve_duration_sec"`
	Concurrency     int    `json:"concurrency"`
	CurveConc       int    `json:"curve_concurrency"`
	QuickMode       bool   `json:"quick_mode"`
	DockerCollector bool   `json:"docker_collector"`
}

type ScenarioResult struct {
	Suite          string            `json:"suite"`
	Workload       string            `json:"workload"`
	Topology       string            `json:"topology"`
	URL            string            `json:"url"`
	ParamLabel     string            `json:"param_label,omitempty"`
	ParamValue     int               `json:"param_value,omitempty"`
	TotalRequests  int               `json:"total_requests"`
	ErrorCount     int               `json:"error_count"`
	ErrorRatePct   float64           `json:"error_rate_pct"`
	ElapsedSec     float64           `json:"elapsed_sec"`
	RPS            float64           `json:"rps"`
	LatencyMs      LatencyStats      `json:"latency_ms"`
	ComputeMs      ComputeStats      `json:"compute_ms"`
	OverheadMeanMs float64           `json:"overhead_mean_ms"`
	Resources      ResourceSummary   `json:"resources"`
}

type LatencyStats struct {
	Min  float64 `json:"min"`
	Mean float64 `json:"mean"`
	P50  float64 `json:"p50"`
	P90  float64 `json:"p90"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Max  float64 `json:"max"`
}

type ComputeStats struct {
	Mean float64 `json:"mean"`
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
}

type ResourceSummary struct {
	Containers []string `json:"containers"`
	Samples    int      `json:"samples"`
	AvgCPUPct  float64  `json:"avg_cpu_pct"`
	PeakCPUPct float64  `json:"peak_cpu_pct"`
	AvgMemMiB  float64  `json:"avg_mem_mib"`
	PeakMemMiB float64  `json:"peak_mem_mib"`
}

type computeProbe struct {
	ComputeNs uint64 `json:"compute_ns"`
}

type targetSpec struct {
	topology   string
	pathPrefix string
	baseURL    string
	containers []string
}

func buildDlpPayload(lines int) []byte {
	templates := []string{
		"2026-12-16T12:00:01Z INFO auth user_id=4821 cpf=123.456.789-00 email=hellyel@example.com token=sk_live_9f8e7d6c5b4a32109876",
		"2026-12-16T12:00:02Z WARN billing retry_attempt=2 customer_email=financeiro.ops@empresa.com.br doc=987.654.321-11",
		"2026-12-16T12:00:03Z INFO gateway request_id=req-991283 status=200 latency_ms=4.2 upstream=worker-01",
		"2026-12-16T12:00:04Z ERROR webhook signature_mismatch key=sk_test_11223344556677889900 contact=secops@consuldata.com.br",
		"2026-12-16T12:00:05Z INFO healthcheck service=pipeline-edge ok=true region=sa-east-1",
	}
	logs := make([]string, lines)
	for i := 0; i < lines; i++ {
		logs[i] = fmt.Sprintf("[%03d] %s", i, templates[i%len(templates)])
	}
	b, _ := json.Marshal(map[string]any{"logs": logs})
	return b
}

func buildCryptoPayload(iterations int) []byte {
	b, _ := json.Marshal(map[string]any{
		"payload":    "gorust-pipeline-payload",
		"salt":       "static-salt-v1",
		"iterations": iterations,
	})
	return b
}

func buildConcurrencyPayload(tasks, delayMs int) []byte {
	b, _ := json.Marshal(map[string]any{
		"tasks":       tasks,
		"io_delay_ms": delayMs,
	})
	return b
}

func newHTTPClient(concurrency int) *http.Client {
	pool := concurrency * 4
	if pool < 64 {
		pool = 64
	}
	transport := &http.Transport{
		MaxIdleConns:        pool,
		MaxIdleConnsPerHost: pool,
		MaxConnsPerHost:     pool,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
}

func executeLoad(client *http.Client, url string, payload []byte, concurrency int, duration time.Duration) ([]float64, []float64, int, float64) {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		latencies  []float64
		computes   []float64
		errorCount int
	)

	start := time.Now()
	wg.Add(concurrency)

	for i := 0; i < concurrency; i++ {
		go func() {
			defer wg.Done()
			localLat := make([]float64, 0, 1024)
			localComp := make([]float64, 0, 1024)
			localErr := 0

			for {
				if ctx.Err() != nil {
					break
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
				if err != nil {
					if ctx.Err() != nil {
						break
					}
					localErr++
					continue
				}
				req.Header.Set("Content-Type", "application/json")

				t0 := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					if ctx.Err() != nil {
						break
					}
					localErr++
					continue
				}
				body, readErr := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				elapsedMs := float64(time.Since(t0).Nanoseconds()) / 1e6

				if readErr != nil || resp.StatusCode != http.StatusOK {
					localErr++
					continue
				}

				localLat = append(localLat, elapsedMs)
				var probe computeProbe
				if json.Unmarshal(body, &probe) == nil {
					localComp = append(localComp, float64(probe.ComputeNs)/1e6)
				}
			}

			mu.Lock()
			latencies = append(latencies, localLat...)
			computes = append(computes, localComp...)
			errorCount += localErr
			mu.Unlock()
		}()
	}

	wg.Wait()
	elapsed := time.Since(start).Seconds()
	return latencies, computes, errorCount, elapsed
}

func parseMemMiB(memUsage string) float64 {
	left := strings.TrimSpace(strings.Split(memUsage, "/")[0])
	units := []struct {
		suffix string
		mult   float64
	}{
		{"GiB", 1024.0},
		{"MiB", 1.0},
		{"KiB", 1.0 / 1024.0},
		{"GB", 953.674},
		{"MB", 0.953674},
		{"kB", 0.000953674},
		{"KB", 0.000953674},
		{"B", 1.0 / (1024.0 * 1024.0)},
	}
	for _, u := range units {
		if strings.HasSuffix(left, u.suffix) {
			numStr := strings.TrimSpace(strings.TrimSuffix(left, u.suffix))
			val, err := strconv.ParseFloat(numStr, 64)
			if err == nil {
				return val * u.mult
			}
			return 0
		}
	}
	return 0
}

func sampleDockerOnce(containers []string) (float64, float64, bool) {
	args := append([]string{"stats", "--no-stream", "--format", "{{.CPUPerc}}|{{.MemUsage}}"}, containers...)
	cmd := exec.Command("docker", args...)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, false
	}

	var totalCPU, totalMem float64
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	parsed := 0
	for _, line := range lines {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) != 2 {
			continue
		}
		cpuStr := strings.TrimSuffix(strings.TrimSpace(parts[0]), "%")
		cpuVal, err := strconv.ParseFloat(cpuStr, 64)
		if err != nil {
			continue
		}
		totalCPU += cpuVal
		totalMem += parseMemMiB(parts[1])
		parsed++
	}
	return totalCPU, totalMem, parsed > 0
}

func startResourceSampler(ctx context.Context, containers []string, enabled bool) <-chan ResourceSummary {
	ch := make(chan ResourceSummary, 1)
	go func() {
		res := ResourceSummary{Containers: containers}
		if !enabled || len(containers) == 0 {
			ch <- res
			return
		}

		var cpuSum, memSum float64
		ticker := time.NewTicker(900 * time.Millisecond)
		defer ticker.Stop()

		collect := func() {
			cpu, mem, ok := sampleDockerOnce(containers)
			if !ok {
				return
			}
			res.Samples++
			cpuSum += cpu
			memSum += mem
			if cpu > res.PeakCPUPct {
				res.PeakCPUPct = cpu
			}
			if mem > res.PeakMemMiB {
				res.PeakMemMiB = mem
			}
		}

		collect()
		for {
			select {
			case <-ctx.Done():
				if res.Samples > 0 {
					res.AvgCPUPct = round2(cpuSum / float64(res.Samples))
					res.AvgMemMiB = round2(memSum / float64(res.Samples))
					res.PeakCPUPct = round2(res.PeakCPUPct)
					res.PeakMemMiB = round2(res.PeakMemMiB)
				}
				ch <- res
				return
			case <-ticker.C:
				collect()
			}
		}
	}()
	return ch
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func mean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func runScenario(
	client *http.Client,
	suite, workload string,
	target targetSpec,
	payload []byte,
	paramLabel string,
	paramValue int,
	concurrency int,
	warmup, duration time.Duration,
	collectDocker bool,
) ScenarioResult {
	url := fmt.Sprintf("%s/%s/%s", target.baseURL, target.pathPrefix, workload)

	if warmup > 0 {
		executeLoad(client, url, payload, concurrency, warmup)
	}

	sampleCtx, cancelSample := context.WithCancel(context.Background())
	resCh := startResourceSampler(sampleCtx, target.containers, collectDocker)

	latencies, computes, errs, elapsed := executeLoad(client, url, payload, concurrency, duration)

	cancelSample()
	resources := <-resCh

	sort.Float64s(latencies)
	sort.Float64s(computes)

	okCount := len(latencies)
	total := okCount + errs
	var errRate float64
	if total > 0 {
		errRate = float64(errs) / float64(total) * 100.0
	}

	var latStats LatencyStats
	if okCount > 0 {
		latStats = LatencyStats{
			Min:  round3(latencies[0]),
			Mean: round3(mean(latencies)),
			P50:  round3(percentile(latencies, 50)),
			P90:  round3(percentile(latencies, 90)),
			P95:  round3(percentile(latencies, 95)),
			P99:  round3(percentile(latencies, 99)),
			Max:  round3(latencies[okCount-1]),
		}
	}

	var compStats ComputeStats
	if len(computes) > 0 {
		compStats = ComputeStats{
			Mean: round3(mean(computes)),
			P50:  round3(percentile(computes, 50)),
			P95:  round3(percentile(computes, 95)),
		}
	}

	overhead := latStats.Mean - compStats.Mean
	if overhead < 0 {
		overhead = 0
	}

	var rps float64
	if elapsed > 0 {
		rps = float64(okCount) / elapsed
	}

	result := ScenarioResult{
		Suite:          suite,
		Workload:       workload,
		Topology:       target.topology,
		URL:            url,
		ParamLabel:     paramLabel,
		ParamValue:     paramValue,
		TotalRequests:  total,
		ErrorCount:     errs,
		ErrorRatePct:   round2(errRate),
		ElapsedSec:     round2(elapsed),
		RPS:            round2(rps),
		LatencyMs:      latStats,
		ComputeMs:      compStats,
		OverheadMeanMs: round3(overhead),
		Resources:      resources,
	}

	tag := workload
	if paramLabel != "" {
		tag = fmt.Sprintf("%s(%s=%d)", workload, paramLabel, paramValue)
	}
	fmt.Printf("%-24s | %-4s | RPS: %8.1f | P50: %7.3fms | P95: %7.3fms | P99: %7.3fms | Comp: %7.3fms | CPU: %5.1f%% | RAM: %6.1fMiB | Err: %d\n",
		tag, target.topology, result.RPS, result.LatencyMs.P50, result.LatencyMs.P95, result.LatencyMs.P99,
		result.ComputeMs.Mean, result.Resources.PeakCPUPct, result.Resources.PeakMemMiB, result.ErrorCount)

	time.Sleep(800 * time.Millisecond)
	return result
}

func checkHealth(client *http.Client, urls ...string) error {
	for _, u := range urls {
		resp, err := client.Get(u + "/health")
		if err != nil {
			return fmt.Errorf("healthcheck falhou em %s: %w", u, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("healthcheck retornou status %d em %s", resp.StatusCode, u)
		}
	}
	return nil
}

func main() {
	goURL := flag.String("go-url", "http://127.0.0.1:8088", "URL base do Gateway Go")
	rustURL := flag.String("rust-url", "http://127.0.0.1:8081", "URL base do servidor Rust Axum")
	warmupSec := flag.Int("warmup", 3, "Segundos de warm-up por cenário")
	durationSec := flag.Int("duration", 10, "Segundos de medição na suíte principal")
	curveDurSec := flag.Int("curve-duration", 5, "Segundos de medição por ponto da curva de inflexão")
	concurrency := flag.Int("concurrency", 32, "Workers concorrentes na suíte principal")
	curveConc := flag.Int("curve-concurrency", 16, "Workers concorrentes na curva de inflexão")
	quick := flag.Bool("quick", false, "Modo rápido de validação (warmup=1s, duration=3s, curva reduzida)")
	dockerStats := flag.Bool("docker-stats", true, "Coletar CPU%/RAM via docker stats")
	outDir := flag.String("out-dir", "results/raw", "Diretório de saída dos arquivos JSON")
	flag.Parse()

	if *quick {
		*warmupSec = 1
		*durationSec = 3
		*curveDurSec = 2
	}

	targets := []targetSpec{
		{topology: "go", pathPrefix: "go", baseURL: strings.TrimRight(*goURL, "/"), containers: []string{"gorust-api-go"}},
		{topology: "cgo", pathPrefix: "cgo", baseURL: strings.TrimRight(*goURL, "/"), containers: []string{"gorust-api-go"}},
		{topology: "grpc", pathPrefix: "grpc", baseURL: strings.TrimRight(*goURL, "/"), containers: []string{"gorust-api-go", "gorust-rust-grpc"}},
		{topology: "rust", pathPrefix: "rust", baseURL: strings.TrimRight(*rustURL, "/"), containers: []string{"gorust-api-rust"}},
	}

	client := newHTTPClient(*concurrency)
	if err := checkHealth(client, strings.TrimRight(*goURL, "/"), strings.TrimRight(*rustURL, "/")); err != nil {
		fmt.Fprintf(os.Stderr, "[ERRO] %v\n", err)
		os.Exit(1)
	}

	warmup := time.Duration(*warmupSec) * time.Second
	dur := time.Duration(*durationSec) * time.Second
	curveDur := time.Duration(*curveDurSec) * time.Second

	report := BenchmarkReport{
		Timestamp: time.Now().Format(time.RFC3339),
		Config: RunConfig{
			GoURL:           *goURL,
			RustURL:         *rustURL,
			WarmupSec:       *warmupSec,
			DurationSec:     *durationSec,
			CurveDurSec:     *curveDurSec,
			Concurrency:     *concurrency,
			CurveConc:       *curveConc,
			QuickMode:       *quick,
			DockerCollector: *dockerStats,
		},
	}

	fmt.Println("=== [1/2] SUÍTE PRINCIPAL (4 Topologias x 3 Workloads) ===")
	mainWorkloads := []struct {
		name    string
		payload []byte
	}{
		{name: "crypto", payload: buildCryptoPayload(10000)},
		{name: "dlp", payload: buildDlpPayload(50)},
		{name: "concurrency", payload: buildConcurrencyPayload(500, 2)},
	}

	for _, wl := range mainWorkloads {
		for _, t := range targets {
			res := runScenario(client, "main", wl.name, t, wl.payload, "", 0, *concurrency, warmup, dur, *dockerStats)
			report.MainSuite = append(report.MainSuite, res)
		}
		fmt.Println(strings.Repeat("-", 126))
	}

	fmt.Println("=== [2/2] CURVA DE INFLEXÃO /crypto (PBKDF2 iterations sweep) ===")
	iterPoints := []int{100, 500, 1000, 5000, 10000, 25000, 50000}
	if *quick {
		iterPoints = []int{100, 1000, 10000, 50000}
	}

	for _, iters := range iterPoints {
		payload := buildCryptoPayload(iters)
		for _, t := range targets {
			res := runScenario(client, "crypto_curve", "crypto", t, payload, "iterations", iters, *curveConc, warmup, curveDur, *dockerStats)
			report.CryptoCurve = append(report.CryptoCurve, res)
		}
		fmt.Println(strings.Repeat("-", 126))
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "[ERRO] falha ao criar %s: %v\n", *outDir, err)
		os.Exit(1)
	}

	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERRO] falha ao serializar relatório: %v\n", err)
		os.Exit(1)
	}

	stamp := time.Now().Format("20060102_150405")
	archivePath := filepath.Join(*outDir, fmt.Sprintf("benchmark_%s.json", stamp))
	latestPath := filepath.Join(*outDir, "latest.json")

	if err := os.WriteFile(archivePath, encoded, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[ERRO] falha ao gravar %s: %v\n", archivePath, err)
		os.Exit(1)
	}
	if err := os.WriteFile(latestPath, encoded, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[ERRO] falha ao gravar %s: %v\n", latestPath, err)
		os.Exit(1)
	}

	fmt.Printf("\nRelatório salvo em:\n  - %s\n  - %s\n", archivePath, latestPath)
}
