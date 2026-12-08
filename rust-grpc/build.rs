fn main() -> Result<(), Box<dyn std::error::Error>> {
    println!("cargo:rerun-if-changed=../proto/pipeline.proto");
    tonic_prost_build::configure()
        .build_client(false)
        .compile_protos(&["../proto/pipeline.proto"], &["../proto"])?;
    Ok(())
}