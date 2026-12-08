package ffi

/*
#cgo CFLAGS: -I${SRCDIR}/../../../rust-ffi
#cgo LDFLAGS: -L${SRCDIR}/../../../target/release -lrust_ffi -Wl,-rpath,${SRCDIR}/../../../target/release
#include <stdint.h>
#include <stddef.h>
#include "rust_ffi.h"
*/
import "C"

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/Hellyel-Roges/gorust-data-pipeline/api-go/internal/engine"
)

func DeriveKey(payload, salt []byte, iterations uint32) (engine.CryptoResult, error) {
	var payloadPtr *C.uint8_t
	if len(payload) > 0 {
		payloadPtr = (*C.uint8_t)(unsafe.Pointer(&payload[0]))
	}
	var saltPtr *C.uint8_t
	if len(salt) > 0 {
		saltPtr = (*C.uint8_t)(unsafe.Pointer(&salt[0]))
	}

	res := C.ffi_derive_key(
		payloadPtr,
		C.size_t(len(payload)),
		saltPtr,
		C.size_t(len(salt)),
		C.uint32_t(iterations),
	)
	runtime.KeepAlive(payload)
	runtime.KeepAlive(salt)

	if res.status != 0 {
		return engine.CryptoResult{}, fmt.Errorf("rust-ffi derive_key falhou com status %d", int32(res.status))
	}

	hashHex := string(unsafe.Slice((*byte)(unsafe.Pointer(&res.hash_hex[0])), 64))
	return engine.CryptoResult{
		HashHex:   hashHex,
		ComputeNs: uint64(res.compute_ns),
	}, nil
}

func SanitizeLogs(logs []string) (engine.DlpResult, error) {
	encoded := encodeLogs(logs)
	inputPtr := (*C.uint8_t)(unsafe.Pointer(&encoded[0]))

	res := C.ffi_sanitize_logs(inputPtr, C.size_t(len(encoded)))
	runtime.KeepAlive(encoded)

	if res.data_ptr != nil {
		defer C.ffi_free_buffer(res.data_ptr, res.data_len, res.data_cap)
	}

	if res.status != 0 {
		return engine.DlpResult{}, fmt.Errorf("rust-ffi sanitize_logs falhou com status %d", int32(res.status))
	}

	raw := unsafe.Slice((*byte)(unsafe.Pointer(res.data_ptr)), int(res.data_len))
	sanitized, err := decodeLogs(raw)
	if err != nil {
		return engine.DlpResult{}, err
	}

	return engine.DlpResult{
		SanitizedLogs:   sanitized,
		RedactionsCount: uint32(res.redactions_count),
		ComputeNs:       uint64(res.compute_ns),
	}, nil
}

func RunConcurrency(tasks, ioDelayMs uint32) (engine.ConcurrencyResult, error) {
	res := C.ffi_run_concurrency(C.uint32_t(tasks), C.uint32_t(ioDelayMs))
	if res.status != 0 {
		return engine.ConcurrencyResult{}, fmt.Errorf("rust-ffi run_concurrency falhou com status %d", int32(res.status))
	}

	return engine.ConcurrencyResult{
		CompletedTasks: uint32(res.completed_tasks),
		Checksum:       uint64(res.checksum),
		ComputeNs:      uint64(res.compute_ns),
	}, nil
}

func encodeLogs(logs []string) []byte {
	total := 4
	for _, s := range logs {
		total += 4 + len(s)
	}

	buf := make([]byte, total)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(logs)))
	offset := 4
	for _, s := range logs {
		binary.LittleEndian.PutUint32(buf[offset:offset+4], uint32(len(s)))
		offset += 4
		copy(buf[offset:offset+len(s)], s)
		offset += len(s)
	}
	return buf
}

func decodeLogs(buf []byte) ([]string, error) {
	if len(buf) < 4 {
		return nil, fmt.Errorf("ffi dlp: buffer de saída truncado (%d bytes)", len(buf))
	}

	count := int(binary.LittleEndian.Uint32(buf[0:4]))
	offset := 4
	logs := make([]string, count)

	for i := 0; i < count; i++ {
		if offset+4 > len(buf) {
			return nil, fmt.Errorf("ffi dlp: cabeçalho truncado no item %d", i)
		}
		n := int(binary.LittleEndian.Uint32(buf[offset : offset+4]))
		offset += 4
		if n < 0 || offset+n > len(buf) {
			return nil, fmt.Errorf("ffi dlp: payload truncado no item %d", i)
		}
		logs[i] = string(buf[offset : offset+n])
		offset += n
	}

	return logs, nil
}
