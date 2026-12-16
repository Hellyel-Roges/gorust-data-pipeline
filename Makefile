.PHONY: proto build test smoke check up down smoke-docker bench-quick bench plot plot-local all all-quick clean clean-docker

GO_PORT ?= 8088
RUST_PORT ?= 8081
GRPC_PORT ?= 50051
PYTHON ?= python3
PLOT_IMAGE ?= gorust-data-pipeline-plotter

proto:
	mkdir -p api-go/proto/pipelinev1
	protoc -I proto \
	    --go_out=api-go/proto/pipelinev1 --go_opt=paths=source_relative \
	    --go-grpc_out=api-go/proto/pipelinev1 --go-grpc_opt=paths=source_relative \
	    proto/pipeline.proto

build:
	cargo build --workspace --release
	cd api-go && go build -o api-go .

test:
	cargo build -p rust-ffi --release
	cargo test --workspace
	cargo clippy --workspace --all-targets -- -D warnings
	cd api-go && go test -v -race -count=1 ./...
	cd api-go && GOEXPERIMENT=cgocheck2 go test -v -count=1 ./internal/ffi/...

smoke: build
	GO_PORT=$(GO_PORT) RUST_PORT=$(RUST_PORT) GRPC_PORT=$(GRPC_PORT) ./scripts/smoke.sh

check: test smoke

up:
	GO_PORT=$(GO_PORT) RUST_PORT=$(RUST_PORT) docker compose up -d --build

down:
	docker compose down --remove-orphans

smoke-docker:
	SKIP_SPAWN=1 GO_PORT=$(GO_PORT) RUST_PORT=$(RUST_PORT) ./scripts/smoke.sh

bench-quick:
	cd benchmark && go build -o benchmark .
	./benchmark/benchmark -go-url http://127.0.0.1:$(GO_PORT) -rust-url http://127.0.0.1:$(RUST_PORT) -quick

bench:
	cd benchmark && go build -o benchmark .
	./benchmark/benchmark -go-url http://127.0.0.1:$(GO_PORT) -rust-url http://127.0.0.1:$(RUST_PORT)

plot:
	docker build -q -f benchmark/Dockerfile.plot -t $(PLOT_IMAGE) . >/dev/null
	docker run --rm --user "$$(id -u):$$(id -g)" \
	    -v "$$(pwd)/results:/app/results" \
	    $(PLOT_IMAGE) /app/results/raw/latest.json

plot-local:
	$(PYTHON) benchmark/plot.py results/raw/latest.json

all:
	@set -e; \
	trap '$(MAKE) down' EXIT; \
	$(MAKE) up; \
	$(MAKE) smoke-docker; \
	$(MAKE) bench; \
	$(MAKE) plot

all-quick:
	@set -e; \
	trap '$(MAKE) down' EXIT; \
	$(MAKE) up; \
	$(MAKE) smoke-docker; \
	$(MAKE) bench-quick; \
	$(MAKE) plot

clean:
	cargo clean
	cd api-go && go clean -testcache
	rm -rf .venv api-go/api-go benchmark/benchmark
	find . -type d -name '__pycache__' -prune -exec rm -rf {} +

clean-docker:
	docker compose down --rmi local --remove-orphans
	docker rmi -f $(PLOT_IMAGE) 2>/dev/null || true
