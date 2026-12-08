use std::mem::ManuallyDrop;
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::ptr;
use std::slice;

#[repr(C)]
pub struct FfiCryptoResult {
    pub hash_hex: [u8; 64],
    pub compute_ns: u64,
    pub status: i32,
}

#[repr(C)]
pub struct FfiDlpResult {
    pub data_ptr: *mut u8,
    pub data_len: usize,
    pub data_cap: usize,
    pub redactions_count: u32,
    pub compute_ns: u64,
    pub status: i32,
}

#[repr(C)]
pub struct FfiConcurrencyResult {
    pub completed_tasks: u32,
    pub checksum: u64,
    pub compute_ns: u64,
    pub status: i32,
}

unsafe fn slice_from_raw<'a>(ptr: *const u8, len: usize) -> &'a [u8] {
    if ptr.is_null() || len == 0 {
        &[]
    } else {
        unsafe { slice::from_raw_parts(ptr, len) }
    }
}

fn decode_logs(bytes: &[u8]) -> Result<Vec<String>, i32> {
    if bytes.len() < 4 {
        return Err(-1);
    }
    let count = u32::from_le_bytes(bytes[0..4].try_into().map_err(|_| -1)?) as usize;
    let mut offset: usize = 4;
    let mut logs = Vec::with_capacity(count.min(bytes.len() / 4));

    for _ in 0..count {
        let len_end = offset.checked_add(4).ok_or(-2)?;
        if len_end > bytes.len() {
            return Err(-2);
        }
        let len = u32::from_le_bytes(bytes[offset..len_end].try_into().map_err(|_| -2)?) as usize;
        offset = len_end;

        let str_end = offset.checked_add(len).ok_or(-3)?;
        if str_end > bytes.len() {
            return Err(-3);
        }
        let s = std::str::from_utf8(&bytes[offset..str_end]).map_err(|_| -4)?;
        logs.push(s.to_owned());
        offset = str_end;
    }

    Ok(logs)
}

fn encode_logs(logs: &[String]) -> Result<Vec<u8>, i32> {
    let count = u32::try_from(logs.len()).map_err(|_| -5)?;
    let total_size: usize = 4 + logs.iter().map(|s| 4 + s.len()).sum::<usize>();
    let mut out = Vec::with_capacity(total_size);
    out.extend_from_slice(&count.to_le_bytes());

    for log in logs {
        let len = u32::try_from(log.len()).map_err(|_| -5)?;
        out.extend_from_slice(&len.to_le_bytes());
        out.extend_from_slice(log.as_bytes());
    }

    Ok(out)
}

/// # Safety
/// `payload_ptr` deve ser nulo (se `payload_len == 0`) ou apontar para `payload_len` bytes válidos.
/// O mesmo contrato vale para `salt_ptr` e `salt_len`.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn ffi_derive_key(
    payload_ptr: *const u8,
    payload_len: usize,
    salt_ptr: *const u8,
    salt_len: usize,
    iterations: u32,
) -> FfiCryptoResult {
    let result = catch_unwind(AssertUnwindSafe(|| {
        let payload = unsafe { slice_from_raw(payload_ptr, payload_len) };
        let salt = unsafe { slice_from_raw(salt_ptr, salt_len) };
        let res = rust_core::derive_key(payload, salt, iterations);

        let mut hash_hex = [0u8; 64];
        let bytes = res.hash_hex.as_bytes();
        if bytes.len() != 64 {
            return FfiCryptoResult {
                hash_hex,
                compute_ns: res.compute_ns,
                status: -1,
            };
        }
        hash_hex.copy_from_slice(bytes);

        FfiCryptoResult {
            hash_hex,
            compute_ns: res.compute_ns,
            status: 0,
        }
    }));

    result.unwrap_or(FfiCryptoResult {
        hash_hex: [0u8; 64],
        compute_ns: 0,
        status: -99,
    })
}

/// # Safety
/// `input_ptr` deve apontar para um buffer válido de `input_len` bytes no formato length-prefixed.
/// Quando `status == 0` e `data_ptr != NULL`, o chamador deve liberar o buffer via `ffi_free_buffer`.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn ffi_sanitize_logs(
    input_ptr: *const u8,
    input_len: usize,
) -> FfiDlpResult {
    let empty_err = |status: i32| FfiDlpResult {
        data_ptr: ptr::null_mut(),
        data_len: 0,
        data_cap: 0,
        redactions_count: 0,
        compute_ns: 0,
        status,
    };

    let result = catch_unwind(AssertUnwindSafe(|| {
        let raw = unsafe { slice_from_raw(input_ptr, input_len) };
        let logs = match decode_logs(raw) {
            Ok(v) => v,
            Err(code) => return empty_err(code),
        };

        let res = rust_core::sanitize_logs(&logs);
        let encoded = match encode_logs(&res.sanitized_logs) {
            Ok(v) => v,
            Err(code) => return empty_err(code),
        };

        let (data_ptr, data_len, data_cap) = if encoded.capacity() == 0 {
            (ptr::null_mut(), 0, 0)
        } else {
            let mut buf = ManuallyDrop::new(encoded);
            (buf.as_mut_ptr(), buf.len(), buf.capacity())
        };

        FfiDlpResult {
            data_ptr,
            data_len,
            data_cap,
            redactions_count: res.redactions_count,
            compute_ns: res.compute_ns,
            status: 0,
        }
    }));

    result.unwrap_or_else(|_| empty_err(-99))
}

/// # Safety
/// `ptr`, `len` e `cap` devem ser exatamente os valores retornados por `ffi_sanitize_logs`.
/// Nunca deve ser chamada mais de uma vez para o mesmo ponteiro.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn ffi_free_buffer(ptr: *mut u8, len: usize, cap: usize) {
    if ptr.is_null() || cap == 0 {
        return;
    }
    unsafe {
        drop(Vec::from_raw_parts(ptr, len, cap));
    }
}

#[unsafe(no_mangle)]
pub extern "C" fn ffi_run_concurrency(tasks: u32, io_delay_ms: u32) -> FfiConcurrencyResult {
    let result = catch_unwind(AssertUnwindSafe(|| {
        let res = rust_core::run_concurrency_blocking(tasks, io_delay_ms);
        FfiConcurrencyResult {
            completed_tasks: res.completed_tasks,
            checksum: res.checksum,
            compute_ns: res.compute_ns,
            status: 0,
        }
    }));

    result.unwrap_or(FfiConcurrencyResult {
        completed_tasks: 0,
        checksum: 0,
        compute_ns: 0,
        status: -99,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_wire_roundtrip() {
        let input = vec!["linha 1".to_string(), "".to_string(), "linha 3".to_string()];
        let encoded = encode_logs(&input).expect("encode ok");
        let decoded = decode_logs(&encoded).expect("decode ok");
        assert_eq!(decoded, input);
    }
}