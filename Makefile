.PHONY: proto build test smoke check clean

GO_PORT ?= 8088
RUST_PORT ?= 8081
GRPC_PORT ?= 50051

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

clean:
	cargo clean
	cd api-go && go clean -testcache
	rm -f api-go/api-go benchmark/benchmark
