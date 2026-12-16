# syntax=docker/dockerfile:1.7

# ==============================================================================
# Stage 1: Build único do Cargo Workspace (rust-core, rust-ffi, rust-grpc, api-rust)
# ==============================================================================
FROM rust:1-bookworm AS rust-builder

RUN apt-get update && \
    apt-get install -y --no-install-recommends protobuf-compiler && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /src

COPY Cargo.toml Cargo.lock ./
COPY proto ./proto
COPY rust-core ./rust-core
COPY rust-ffi ./rust-ffi
COPY rust-grpc ./rust-grpc
COPY api-rust ./api-rust

RUN cargo build --workspace --release && \
    strip /src/target/release/rust-grpc \
          /src/target/release/api-rust \
          /src/target/release/librust_ffi.so

# ==============================================================================
# Stage 2: Build do Gateway Go com CGO linkado ao librust_ffi.so
# ==============================================================================
FROM golang:1.27-bookworm AS go-builder

WORKDIR /src

COPY --from=rust-builder /src/target/release/librust_ffi.so /src/target/release/librust_ffi.so
COPY rust-ffi/rust_ffi.h /src/rust-ffi/rust_ffi.h

COPY api-go/go.mod api-go/go.sum ./api-go/
RUN cd /src/api-go && go mod download

COPY api-go ./api-go
RUN cd /src/api-go && CGO_ENABLED=1 go build -ldflags="-s -w" -o /out/api-go .

# ==============================================================================
# Runtime 1: rust-grpc (Worker Tonic + Tokio)
# ==============================================================================
FROM debian:bookworm-slim AS rust-grpc

RUN useradd -r -u 10001 -s /usr/sbin/nologin appuser
COPY --from=rust-builder /src/target/release/rust-grpc /usr/local/bin/rust-grpc

USER appuser
ENV GRPC_ADDR=0.0.0.0:50051
EXPOSE 50051

ENTRYPOINT ["/usr/local/bin/rust-grpc"]

# ==============================================================================
# Runtime 2: api-rust (Servidor HTTP Axum + Tokio)
# ==============================================================================
FROM debian:bookworm-slim AS api-rust

RUN useradd -r -u 10001 -s /usr/sbin/nologin appuser
COPY --from=rust-builder /src/target/release/api-rust /usr/local/bin/api-rust

USER appuser
ENV HTTP_ADDR=0.0.0.0:8081
EXPOSE 8081

ENTRYPOINT ["/usr/local/bin/api-rust"]

# ==============================================================================
# Runtime 3: api-go (Gateway Go + CGO librust_ffi.so + cliente gRPC)
# ==============================================================================
FROM debian:bookworm-slim AS api-go

RUN useradd -r -u 10001 -s /usr/sbin/nologin appuser
COPY --from=rust-builder /src/target/release/librust_ffi.so /usr/local/lib/librust_ffi.so
COPY --from=go-builder /out/api-go /usr/local/bin/api-go
RUN ldconfig

USER appuser
ENV HTTP_ADDR=:8080 \
    RUST_GRPC_URL=rust-grpc:50051
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/api-go"]
