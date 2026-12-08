package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Hellyel-Roges/gorust-data-pipeline/api-go/internal/engine"
	"github.com/Hellyel-Roges/gorust-data-pipeline/api-go/internal/ffi"
	pb "github.com/Hellyel-Roges/gorust-data-pipeline/api-go/proto/pipelinev1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const maxBodyBytes = 16 << 20 // 16 MiB

type cryptoRequest struct {
	Payload    string `json:"payload"`
	Salt       string `json:"salt"`
	Iterations uint32 `json:"iterations"`
}

type dlpRequest struct {
	Logs []string `json:"logs"`
}

type concurrencyRequest struct {
	Tasks     uint32 `json:"tasks"`
	IODelayMs uint32 `json:"io_delay_ms"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type gateway struct {
	grpcClient pb.PipelineServiceClient
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var req T
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	defer r.Body.Close()

	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid json payload"})
		return req, false
	}
	return req, true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (g *gateway) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "api-go",
	})
}

// --- Topologia 1: Go Puro ---

func (g *gateway) handleGoCrypto(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[cryptoRequest](w, r)
	if !ok {
		return
	}
	res, err := engine.DeriveKey([]byte(req.Payload), []byte(req.Salt), req.Iterations)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (g *gateway) handleGoDlp(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[dlpRequest](w, r)
	if !ok {
		return
	}
	res := engine.SanitizeLogs(req.Logs)
	writeJSON(w, http.StatusOK, res)
}

func (g *gateway) handleGoConcurrency(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[concurrencyRequest](w, r)
	if !ok {
		return
	}
	res := engine.RunConcurrency(req.Tasks, req.IODelayMs)
	writeJSON(w, http.StatusOK, res)
}

// --- Topologia 2: Go + Rust via CGO/FFI ---

func (g *gateway) handleCgoCrypto(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[cryptoRequest](w, r)
	if !ok {
		return
	}
	res, err := ffi.DeriveKey([]byte(req.Payload), []byte(req.Salt), req.Iterations)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (g *gateway) handleCgoDlp(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[dlpRequest](w, r)
	if !ok {
		return
	}
	res, err := ffi.SanitizeLogs(req.Logs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (g *gateway) handleCgoConcurrency(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[concurrencyRequest](w, r)
	if !ok {
		return
	}
	res, err := ffi.RunConcurrency(req.Tasks, req.IODelayMs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Topologia 3: Go + Rust via gRPC ---

func (g *gateway) handleGrpcCrypto(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[cryptoRequest](w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	resp, err := g.grpcClient.ProcessCrypto(ctx, &pb.CryptoRequest{
		Payload:    []byte(req.Payload),
		Salt:       []byte(req.Salt),
		Iterations: req.Iterations,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, engine.CryptoResult{
		HashHex:   resp.GetHashHex(),
		ComputeNs: resp.GetComputeNs(),
	})
}

func (g *gateway) handleGrpcDlp(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[dlpRequest](w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	resp, err := g.grpcClient.ProcessDlp(ctx, &pb.DlpRequest{
		Logs: req.Logs,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: err.Error()})
		return
	}

	sanitized := resp.GetSanitizedLogs()
	if sanitized == nil {
		sanitized = []string{}
	}

	writeJSON(w, http.StatusOK, engine.DlpResult{
		SanitizedLogs:   sanitized,
		RedactionsCount: resp.GetRedactionsCount(),
		ComputeNs:       resp.GetComputeNs(),
	})
}

func (g *gateway) handleGrpcConcurrency(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[concurrencyRequest](w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	resp, err := g.grpcClient.ProcessConcurrency(ctx, &pb.ConcurrencyRequest{
		Tasks:     req.Tasks,
		IoDelayMs: req.IODelayMs,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, engine.ConcurrencyResult{
		CompletedTasks: resp.GetCompletedTasks(),
		Checksum:       resp.GetChecksum(),
		ComputeNs:      resp.GetComputeNs(),
	})
}

func main() {
	httpAddr := envOrDefault("HTTP_ADDR", ":8080")
	grpcAddr := envOrDefault("RUST_GRPC_URL", "127.0.0.1:50051")

	conn, err := grpc.NewClient(
		grpcAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(maxBodyBytes),
			grpc.MaxCallSendMsgSize(maxBodyBytes),
		),
	)
	if err != nil {
		log.Fatalf("falha ao inicializar cliente gRPC (%s): %v", grpcAddr, err)
	}
	defer conn.Close()

	gw := &gateway{grpcClient: pb.NewPipelineServiceClient(conn)}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", gw.handleHealth)

	mux.HandleFunc("POST /go/crypto", gw.handleGoCrypto)
	mux.HandleFunc("POST /go/dlp", gw.handleGoDlp)
	mux.HandleFunc("POST /go/concurrency", gw.handleGoConcurrency)

	mux.HandleFunc("POST /cgo/crypto", gw.handleCgoCrypto)
	mux.HandleFunc("POST /cgo/dlp", gw.handleCgoDlp)
	mux.HandleFunc("POST /cgo/concurrency", gw.handleCgoConcurrency)

	mux.HandleFunc("POST /grpc/crypto", gw.handleGrpcCrypto)
	mux.HandleFunc("POST /grpc/dlp", gw.handleGrpcDlp)
	mux.HandleFunc("POST /grpc/concurrency", gw.handleGrpcConcurrency)

	srv := &http.Server{
		Addr:              httpAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("api-go escutando em %s (rust-grpc=%s)", httpAddr, grpcAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("erro no servidor HTTP: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("erro no graceful shutdown: %v", err)
	}
}
