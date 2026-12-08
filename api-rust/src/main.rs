use axum::extract::DefaultBodyLimit;
use axum::http::StatusCode;
use axum::routing::{get, post};
use axum::{Json, Router};
use serde::{Deserialize, Serialize};
use std::env;
use std::net::SocketAddr;
use tokio::net::TcpListener;

const MAX_BODY_BYTES: usize = 16 * 1024 * 1024;

#[derive(Serialize)]
struct HealthResponse {
    status: &'static str,
    service: &'static str,
}

#[derive(Deserialize)]
struct CryptoRequest {
    payload: String,
    salt: String,
    iterations: u32,
}

#[derive(Serialize)]
struct CryptoResponse {
    hash_hex: String,
    compute_ns: u64,
}

#[derive(Deserialize)]
struct DlpRequest {
    logs: Vec<String>,
}

#[derive(Serialize)]
struct DlpResponse {
    sanitized_logs: Vec<String>,
    redactions_count: u32,
    compute_ns: u64,
}

#[derive(Deserialize)]
struct ConcurrencyRequest {
    tasks: u32,
    io_delay_ms: u32,
}

#[derive(Serialize)]
struct ConcurrencyResponse {
    completed_tasks: u32,
    checksum: u64,
    compute_ns: u64,
}

async fn health() -> Json<HealthResponse> {
    Json(HealthResponse {
        status: "ok",
        service: "api-rust",
    })
}

async fn handle_crypto(
    Json(req): Json<CryptoRequest>,
) -> Result<Json<CryptoResponse>, StatusCode> {
    let res = tokio::task::spawn_blocking(move || {
        rust_core::derive_key(req.payload.as_bytes(), req.salt.as_bytes(), req.iterations)
    })
    .await
    .map_err(|_| StatusCode::INTERNAL_SERVER_ERROR)?;

    Ok(Json(CryptoResponse {
        hash_hex: res.hash_hex,
        compute_ns: res.compute_ns,
    }))
}

async fn handle_dlp(Json(req): Json<DlpRequest>) -> Result<Json<DlpResponse>, StatusCode> {
    let res = tokio::task::spawn_blocking(move || rust_core::sanitize_logs(&req.logs))
        .await
        .map_err(|_| StatusCode::INTERNAL_SERVER_ERROR)?;

    Ok(Json(DlpResponse {
        sanitized_logs: res.sanitized_logs,
        redactions_count: res.redactions_count,
        compute_ns: res.compute_ns,
    }))
}

async fn handle_concurrency(Json(req): Json<ConcurrencyRequest>) -> Json<ConcurrencyResponse> {
    let res = rust_core::run_concurrency_async(req.tasks, req.io_delay_ms).await;
    Json(ConcurrencyResponse {
        completed_tasks: res.completed_tasks,
        checksum: res.checksum,
        compute_ns: res.compute_ns,
    })
}

async fn shutdown_signal() {
    let ctrl_c = async {
        let _ = tokio::signal::ctrl_c().await;
    };

    #[cfg(unix)]
    let terminate = async {
        if let Ok(mut sig) =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        {
            sig.recv().await;
        }
    };

    #[cfg(not(unix))]
    let terminate = std::future::pending::<()>();

    tokio::select! {
        _ = ctrl_c => {},
        _ = terminate => {},
    }
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let addr_str = env::var("HTTP_ADDR").unwrap_or_else(|_| "0.0.0.0:8081".to_string());
    let addr: SocketAddr = addr_str.parse()?;

    let app = Router::new()
        .route("/health", get(health))
        .route("/rust/crypto", post(handle_crypto))
        .route("/rust/dlp", post(handle_dlp))
        .route("/rust/concurrency", post(handle_concurrency))
        .layer(DefaultBodyLimit::max(MAX_BODY_BYTES));

    let listener = TcpListener::bind(addr).await?;
    println!("api-rust escutando em {addr}");

    axum::serve(listener, app)
        .with_graceful_shutdown(shutdown_signal())
        .await?;

    Ok(())
}