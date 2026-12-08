#ifndef RUST_FFI_H
#define RUST_FFI_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    uint8_t hash_hex[64];
    uint64_t compute_ns;
    int32_t status;
} FfiCryptoResult;

typedef struct {
    uint8_t *data_ptr;
    size_t data_len;
    size_t data_cap;
    uint32_t redactions_count;
    uint64_t compute_ns;
    int32_t status;
} FfiDlpResult;

typedef struct {
    uint32_t completed_tasks;
    uint64_t checksum;
    uint64_t compute_ns;
    int32_t status;
} FfiConcurrencyResult;

FfiCryptoResult ffi_derive_key(
    const uint8_t *payload_ptr,
    size_t payload_len,
    const uint8_t *salt_ptr,
    size_t salt_len,
    uint32_t iterations
);

FfiDlpResult ffi_sanitize_logs(
    const uint8_t *input_ptr,
    size_t input_len
);

void ffi_free_buffer(
    uint8_t *ptr,
    size_t len,
    size_t cap
);

FfiConcurrencyResult ffi_run_concurrency(
    uint32_t tasks,
    uint32_t io_delay_ms
);

#ifdef __cplusplus
}
#endif

#endif // RUST_FFI_H