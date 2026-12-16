# GoRust Data Pipeline — Hybrid Architecture & Performance Arena

Laboratório de arquitetura de software e análise de performance projetado para medir, sob cargas controladas e paridade algorítmica bit-a-bit, os *trade-offs* entre **Go** e **Rust** em arquiteturas puras e híbridas.

O projeto responde a duas perguntas práticas de engenharia de sistemas:
1. **Qual é o ponto de inflexão real para delegar computação pesada de um Gateway Go para o Rust?** (CGO/FFI em memória vs. microsserviço gRPC em rede).
2. **Como se comportam Go (`net/http` + Goroutines) e Rust (`Axum` + `Tokio`) lado a lado** sob pressão de CPU, alocação de memória (*GC jitter*), concorrência massiva e limites de cgroups no Docker?

---

## Matriz de Experimentos (4 Topologias x 3 Workloads)

Todas as implementações em Rust compartilham exatamente o mesmo núcleo lógico (`rust-core`) via **Cargo Workspace**, enquanto o motor em Go puro (`api-go/internal/engine`) espelha os mesmos algoritmos com saídas validadas por testes unitários cruzados e smoke test automatizado nas 12 rotas. Cada resposta retorna `compute_ns` para isolar o **tempo puro de computação** do **overhead de transporte, serialização ou fronteira FFI**.

### Topologias Avaliadas

1. **Go Puro (`api-go`):** Servidor HTTP nativo (`net/http`) + processamento via Goroutines e stdlib (baseline).
2. **Go + Rust via FFI / CGO (`api-go` -> `rust-ffi`):** Gateway Go invocando biblioteca compartilhada C ABI (`librust_ffi.so`) em Rust, com structs `#[repr(C)]` na stack para `Crypto`/`Concurrency` e buffer binário contíguo *length-prefixed* com liberação explícita (`ffi_free_buffer`) para `DLP`.
3. **Go + Rust via gRPC (`api-go` -> `rust-grpc`):** Gateway Go roteando chamadas via HTTP/2 + Protocol Buffers (`google.golang.org/grpc`) para um worker isolado em Rust (`Tonic 0.14` + `Tokio`), priorizando isolamento de falhas e escalabilidade horizontal.
4. **Rust Puro (`api-rust`):** Servidor HTTP assíncrono (`Axum 0.8` + `Tokio`) consumindo `rust-core` diretamente.

### Cargas de Trabalho (Workloads)

| Workload | Algoritmo | O que estressa e evidencia |
| :--- | :--- | :--- |
| **`/crypto`** | PBKDF2-HMAC-SHA256 com `iterations` configurável | Operação **CPU-bound pura** com payload pequeno; mapeia a curva de inflexão onde o ganho de CPU do Rust supera o overhead de CGO e de rede do gRPC. |
| **`/dlp`** | Varredura de lote de 50 logs via Regex RE2 (CPF, e-mail, tokens `sk_live_`/`sk_test_`) + pseudonimização SHA-256 | Motor regex, pressão de alocação de strings, cópia na fronteira FFI/Protobuf e impacto de GC no Go frente ao modelo de *ownership* do Rust. |
| **`/concurrency`** | *Fan-out / Fan-in* de 500 tarefas simultâneas com 2 ms de simulação de I/O e agregação determinística | Escalonador M:N do Go (Goroutines + channels) vs. *work-stealing* do Tokio (tasks + `mpsc`) e bloqueio de threads de SO na ponte CGO. |

---

## Arquitetura do Repositório

```text
gorust-data-pipeline/
├── Cargo.toml                  # Cargo Workspace unificando as crates Rust
├── Dockerfile                  # Build multi-stage unificado (rust-grpc, api-rust, api-go)
├── docker-compose.yml          # Orquestração com cgroups fixos (2 vCPUs / 512 MiB por container)
├── Makefile                    # Automação de build, testes, smoke, Docker, benchmark e gráficos
├── proto/
│   └── pipeline.proto          # Contrato gRPC único (Crypto, DLP, Concurrency)
├── rust-core/                  # Núcleo algorítmico compartilhado em Rust + testes RFC 6070
├── rust-ffi/                   # Adaptador C ABI (cdylib + rust_ffi.h) consumido via CGO
├── rust-grpc/                  # Worker gRPC assíncrono (Tonic + Tokio)
├── api-rust/                   # Servidor HTTP em Rust puro (Axum + Tokio)
├── api-go/                     # Gateway HTTP Go (/go/*, /cgo/*, /grpc/*)
│   ├── internal/engine/        # Motor espelho em Go puro + testes de paridade
│   ├── internal/ffi/           # Wrapper CGO thread-safe + testes sob -race e cgocheck2
│   └── proto/pipelinev1/       # Stubs Protobuf/gRPC gerados via protoc
├── scripts/
│   └── smoke.sh                # Validação E2E de paridade bit-a-bit nas 12 rotas
├── benchmark/
│   ├── main.go                 # Load generator (RPS, P50/P90/P95/P99, compute_ns, docker stats)
│   ├── plot.py                 # Renderização dos gráficos a partir do JSON bruto
│   ├── Dockerfile.plot         # Container isolado Python (pandas/matplotlib) para gerar gráficos
│   └── requirements.txt        # Dependências do gerador de gráficos
└── results/
    ├── raw/                    # Dados brutos da bateria oficial (latest.json)
    └── charts/                 # Gráficos renderizados (.png)
```

---

## Stack Tecnológico

* **Linguagens:** Go 1.27, Rust 1.99 (Cargo Workspace)
* **HTTP & Async:** Go `net/http` / Goroutines, Rust `Axum 0.8` / `Tokio`
* **Integração & IPC:** CGO / FFI (`cdylib`, C ABI + `rust_ffi.h`), gRPC (`Tonic 0.14` / `google.golang.org/grpc`), Protocol Buffers (`proto3`)
* **Infraestrutura & Isolamento:** Docker multi-stage (`debian:bookworm-slim`, usuário não-root), Docker Compose (`cpus: 2.0`, `mem_limit: 512m`)
* **Benchmark & Visualização:** Load generator em Go stdlib + plotter containerizado em Python (`pandas`, `matplotlib`, `numpy`)

---

## Como Executar e Reproduzir

### 1. Validação Local (Testes Unitários, Race Detector, `cgocheck2` e Paridade 12/12)

```bash
make check
```

### 2. Arena Containerizada + Benchmark Oficial + Gráficos

```bash
# Compila as imagens multi-stage e sobe os 3 containers com limites fixos de cgroups
make up

# Valida paridade bit-a-bit das 12 rotas dentro do Docker
make smoke-docker

# Executa a bateria oficial (ou use `make bench-quick` para validação rápida)
make bench

# Gera os 4 gráficos em results/charts/ usando o plotter containerizado
make plot

# Encerra os containers ao finalizar
make down
```

---

## Resultados Oficiais e Análise de Engenharia

**Ambiente da coleta oficial (`results/raw/latest.json`):**
* **Isolamento por container:** `2.0 vCPUs` e `512 MiB` de RAM via Docker Compose (`gorust-api-go`, `gorust-rust-grpc`, `gorust-api-rust`). No cenário **gRPC**, CPU% e RAM representam a **soma dos dois containers envolvidos** (`api-go + rust-grpc`).
* **Janela de medição:** `3s` de warm-up descartado + `10s` sob `32 workers` concorrentes na suíte principal; `3s` de warm-up + `5s` sob `16 workers` em cada ponto da curva de inflexão do `/crypto`.

### Suíte Principal (4 Topologias x 3 Workloads)

| Workload | Topologia | RPS | P50 (ms) | P95 (ms) | P99 (ms) | Compute Médio (ms) | Pico CPU (%) | Pico RAM (MiB) | Erros |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **`/crypto`** *(10k iters)* | Go Puro | 1.131 | 27,37 | 41,56 | 46,19 | 1,69 | 204,8% | 48,1 | 0 |
| **`/crypto`** *(10k iters)* | **Go + Rust (CGO)** | **1.642** | 17,74 | **30,32** | 78,42 | **1,47** | 206,2% | 48,6 | 0 |
| **`/crypto`** *(10k iters)* | Go + Rust (gRPC) | 1.342 | 8,70 | 77,50 | 82,08 | 7,27 | 231,6% | 69,8 | 0 |
| **`/crypto`** *(10k iters)* | Rust Puro (Axum) | 1.327 | **6,77** | 82,28 | 88,27 | 10,05 | 200,7% | **21,1** | 0 |
| **`/dlp`** *(50 logs)* | Go Puro | 2.541 | 11,94 | 25,57 | 33,06 | 0,71 | 207,3% | 50,3 | 0 |
| **`/dlp`** *(50 logs)* | Go + Rust (CGO) | 9.346 | 2,82 | 8,35 | 11,43 | **0,06** | 214,7% | 50,3 | 1 |
| **`/dlp`** *(50 logs)* | Go + Rust (gRPC) | 7.427 | 4,00 | 7,50 | **9,27** | 0,10 | 360,7% | 72,5 | 0 |
| **`/dlp`** *(50 logs)* | **Rust Puro (Axum)** | **10.154** | **1,92** | **3,92** | 39,64 | 0,14 | 208,6% | **24,6** | 7 *(0,01%)* |
| **`/concurrency`** *(500 tasks)* | Go Puro | 1.525 | 20,47 | 35,84 | 43,59 | 10,42 | 199,6% | 77,6 | 0 |
| **`/concurrency`** *(500 tasks)* | Go + Rust (CGO) | 403 | 79,61 | 107,71 | 119,66 | 4,61 | 177,5% | 72,2 | 0 |
| **`/concurrency`** *(500 tasks)* | Go + Rust (gRPC) | 1.674 | 19,00 | 24,40 | 28,29 | 17,02 | 237,4% | 72,3 | 0 |
| **`/concurrency`** *(500 tasks)* | **Rust Puro (Axum)** | **1.752** | **17,98** | **20,04** | **25,02** | 17,81 | 186,6% | **27,0** | 0 |

### Curva de Inflexão `/crypto` (PBKDF2-HMAC-SHA256, `16 workers`, `5s`)

| Iterações PBKDF2 | Go Puro (RPS) | Go + Rust CGO (RPS) | Go + Rust gRPC (RPS) | Rust Puro (RPS) | Leitura do Ponto de Inflexão |
| :---: | :---: | :---: | :---: | :---: | :--- |
| **100** | 24.814 | 23.867 | 13.029 | **31.586** | Overhead de CGO/gRPC supera o ganho; em ecossistema Go, **Go Puro vence**. |
| **500** | 13.150 | **17.525** | 11.955 | 17.025 | **CGO cruza a curva** (+33% vs Go); gRPC ainda perde pelo custo de rede/Protobuf. |
| **1.000** | 8.535 | **12.112** | 9.347 | 10.667 | **gRPC também cruza o ponto de inflexão** (+9,5% vs Go); CGO abre +42%. |
| **5.000** | 2.221 | **3.317** | 2.595 | 2.616 | CGO lidera com folga antes do estrangulamento CFS no pool `spawn_blocking`. |
| **10.000** | 1.169 | **1.766** | 1.341 | 1.339 | CGO mantém +51% sobre Go Puro. |
| **25.000** | 468 | 536 | **547** | 541 | Custo de transporte vira ruído; CGO, gRPC e Rust convergem no teto das 2 vCPUs. |
| **50.000** | 243 | 268 | **270** | 268 | Saturação pura de CPU; ganho estrutural de ~10–11% do motor RustCrypto sobre Go. |

---

### Gráficos Gerados

![Throughput Comparativo](results/charts/throughput_rps.png)

![Latência Ponta a Ponta](results/charts/latency_percentiles.png)

![Curva de Inflexão Crypto](results/charts/cgo_inflection_curve.png)

![Consumo de Recursos nos Containers](results/charts/resource_usage.png)

---

### Principais Achados Arquiteturais

1. **DLP (Regex + SHA-256) é o caso de ouro para delegar ao Rust:** o motor `regex` do Rust (SIMD + autômatos otimizados sem pressão de GC) reduziu o tempo puro de computação de `0,71 ms` para `0,06–0,14 ms`. Com empacotamento em buffer binário único na ABI C, **CGO atingiu 9.346 RPS (3,7x Go Puro)** e **Rust Puro chegou a 10.154 RPS (4,0x)** consumindo menos da metade da RAM (`24,6 MiB` vs `50,3 MiB`).
2. **Anti-pattern comprovado — CGO em workloads concorrentes/I/O-bound:** em `/concurrency`, o CGO despencou para **403 RPS** (P99 de `119,7 ms`), quase 4x mais lento que Go Puro (`1.525 RPS`). Cada chamada FFI bloqueia uma OS thread real do runtime Go esperando o `block_on` do Tokio, anulando o escalonador M:N. Desacoplar a mesma operação via **gRPC assíncrono** reverteu completamente o cenário (`1.674 RPS`, P99 `28,3 ms`).
3. **Efeito de *Linux CFS Throttling* no `spawn_blocking` sob cgroups:** em `/crypto` (>= 5.000 iterações), `api-rust` e `rust-grpc` entregam P50 muito baixo (`6,8–8,7 ms`), mas a cauda P95/P99 salta para `77–88 ms` enquanto o Go Puro permanece em `41,6–46,2 ms`. O Go 1.27 respeita automaticamente a cota do cgroup (`GOMAXPROCS=2`), enquanto `tokio::task::spawn_blocking` sem limite explícito dispara dezenas de threads OS competindo pelas 2 vCPUs, esgotando a janela CFS e pausando o container até o próximo período. Em produção sob containers limitados, workloads CPU-bound no Tokio devem usar um pool dedicado limitado ao número de vCPUs (ex.: `rayon` ou semáforo de concorrência).
4. **Eficiência de memória do Rust Puro:** em todos os cenários, `api-rust` operou entre **21,1 e 27,0 MiB de RSS** — cerca de **2x a 3x menos memória** que Go Puro/CGO (`48,1–77,6 MiB`) e quase **3x menos** que o par Gateway Go + Worker gRPC (`69,8–72,5 MiB`).

### Guia Rápido de Decisão

* **Rust Puro (`Axum` + `Tokio`):** melhor escolha geral quando há liberdade de stack — maior throughput em DLP e Concurrency, menor P50 e menor consumo de memória.
* **Go + Rust via CGO/FFI:** ideal para acelerar um gargalo CPU/Regex específico (> `100 µs` por chamada) dentro de um Gateway Go existente sem adicionar saltos de rede, desde que use buffers contíguos e nunca encapsule I/O concorrente.
* **Go + Rust via gRPC:** indicado quando isolamento de falhas, deploy independente, escalabilidade horizontal ou fan-out assíncrono pesam mais que a latência de micro-chamadas abaixo de `1.000` iterações.
* **Go Puro:** superior a qualquer ponte híbrida para micro-operações abaixo de ~`100 µs`, onde o custo de cruzar FFI ou rede supera o ganho de CPU.
