use std::env;
use std::net::SocketAddr;
use tonic::{transport::Server, Request, Response, Status};

#[allow(clippy::all)]
pub mod pb {
    tonic::include_proto!("pipeline.v1");
}

use pb::pipeline_service_server::{PipelineService, PipelineServiceServer};
use pb::{
    ConcurrencyRequest, ConcurrencyResponse, CryptoRequest, CryptoResponse, DlpRequest,
    DlpResponse,
};

const MAX_MSG_SIZE: usize = 16 * 1024 * 1024;

#[derive(Debug, Default)]
struct PipelineWorker;

#[tonic::async_trait]
impl PipelineService for PipelineWorker {
    async fn process_crypto(
        &self,
        request: Request<CryptoRequest>,
    ) -> Result<Response<CryptoResponse>, Status> {
        let req = request.into_inner();
        let res = tokio::task::spawn_blocking(move || {
            rust_core::derive_key(&req.payload, &req.salt, req.iterations)
        })
        .await
        .map_err(|e| Status::internal(format!("crypto task join error: {e}")))?;

        Ok(Response::new(CryptoResponse {
            hash_hex: res.hash_hex,
            compute_ns: res.compute_ns,
        }))
    }

    async fn process_dlp(
        &self,
        request: Request<DlpRequest>,
    ) -> Result<Response<DlpResponse>, Status> {
        let req = request.into_inner();
        let res = tokio::task::spawn_blocking(move || rust_core::sanitize_logs(&req.logs))
            .await
            .map_err(|e| Status::internal(format!("dlp task join error: {e}")))?;

        Ok(Response::new(DlpResponse {
            sanitized_logs: res.sanitized_logs,
            redactions_count: res.redactions_count,
            compute_ns: res.compute_ns,
        }))
    }

    async fn process_concurrency(
        &self,
        request: Request<ConcurrencyRequest>,
    ) -> Result<Response<ConcurrencyResponse>, Status> {
        let req = request.into_inner();
        let res = rust_core::run_concurrency_async(req.tasks, req.io_delay_ms).await;

        Ok(Response::new(ConcurrencyResponse {
            completed_tasks: res.completed_tasks,
            checksum: res.checksum,
            compute_ns: res.compute_ns,
        }))
    }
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
    let addr_str = env::var("GRPC_ADDR").unwrap_or_else(|_| "0.0.0.0:50051".to_string());
    let addr: SocketAddr = addr_str.parse()?;

    let svc = PipelineServiceServer::new(PipelineWorker)
        .max_decoding_message_size(MAX_MSG_SIZE)
        .max_encoding_message_size(MAX_MSG_SIZE);

    println!("rust-grpc escutando em {addr}");
    Server::builder()
        .add_service(svc)
        .serve_with_shutdown(addr, shutdown_signal())
        .await?;

    Ok(())
}