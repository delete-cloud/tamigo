//go:build (darwin && !ios) || (linux && !android) || windows

package opendalnative

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/delete-cloud/tamio-mygo/internal/opendalnative/desktopffi"
	"github.com/egoist/mygo/ffi"
)

const envOverrideVar = "TAMIO_OPENDAL_LIB"

type desktopFFIFns struct {
	Open      func(scheme, configJSON string, outHandle *uint64, outErr *unsafe.Pointer) int32              `ffi:"tamio_opendal_open"`
	Close     func(handle uint64)                                                                           `ffi:"tamio_opendal_close"`
	Check     func(handle uint64, outErr *unsafe.Pointer) int32                                             `ffi:"tamio_opendal_check"`
	Read             func(handle uint64, path string, outData *unsafe.Pointer, outLen *uintptr, outErr *unsafe.Pointer) int32 `ffi:"tamio_opendal_read"`
	Write            func(handle uint64, path string, data unsafe.Pointer, length uintptr, outErr *unsafe.Pointer) int32      `ffi:"tamio_opendal_write"`
	WriteIfNotExists func(handle uint64, path string, data unsafe.Pointer, length uintptr, outErr *unsafe.Pointer) int32      `ffi:"tamio_opendal_write_if_not_exists"`
	Delete           func(handle uint64, path string, outErr *unsafe.Pointer) int32                                           `ffi:"tamio_opendal_delete"`
	List      func(handle uint64, prefix string, outJSON *unsafe.Pointer, outErr *unsafe.Pointer) int32     `ffi:"tamio_opendal_list"`
	Stat      func(handle uint64, path string, outJSON *unsafe.Pointer, outErr *unsafe.Pointer) int32       `ffi:"tamio_opendal_stat"`
	FreeBytes func(ptr unsafe.Pointer, length uintptr)                                                      `ffi:"tamio_opendal_free_bytes"`
	FreeStr   func(ptr unsafe.Pointer)                                                                      `ffi:"tamio_opendal_free_str"`
}

type desktopBackend struct {
	fns desktopFFIFns
}

var (
	desktopMu  sync.Mutex
	desktopBe  *desktopBackend
	desktopSrc string
)

func loadBackend() (nativeBackend, error) {
	override := os.Getenv(envOverrideVar)

	desktopMu.Lock()
	defer desktopMu.Unlock()

	// If already loaded from the same source, reuse the bound symbols.
	if desktopBe != nil && (override == "" || override == desktopSrc) {
		return desktopBe, nil
	}

	if override != "" {
		abs, err := filepath.Abs(override)
		if err != nil {
			return nil, fmt.Errorf("%s: resolve %q: %w", envOverrideVar, override, err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", envOverrideVar, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: %q is not a regular file", envOverrideVar, abs)
		}
		if err := os.Setenv(ffi.EnvVar("tamio_opendal"), abs); err != nil {
			return nil, fmt.Errorf("set %s: %w", ffi.EnvVar("tamio_opendal"), err)
		}
	}

	lib := ffi.New("tamio_opendal", desktopffi.Manifest).From(desktopffi.Dir())
	be := &desktopBackend{}
	if err := lib.Bind(&be.fns); err != nil {
		return nil, err
	}

	desktopBe = be
	desktopSrc = override
	return be, nil
}

func (b *desktopBackend) takeCString(ptr unsafe.Pointer) string {
	if ptr == nil {
		return ""
	}
	defer b.fns.FreeStr(ptr)
	return ffi.GoString(ptr)
}

func (b *desktopBackend) open(scheme, configJSON string) (uint64, error) {
	var handle uint64
	var errPtr unsafe.Pointer
	rc := b.fns.Open(scheme, configJSON, &handle, &errPtr)
	errMsg := b.takeCString(errPtr)
	if rc != codeOK {
		return 0, mapStatusError("open", rc, errMsg)
	}
	return handle, nil
}

func (b *desktopBackend) closeHandle(handle uint64) {
	b.fns.Close(handle)
}

func (b *desktopBackend) check(handle uint64) error {
	var errPtr unsafe.Pointer
	rc := b.fns.Check(handle, &errPtr)
	errMsg := b.takeCString(errPtr)
	return mapStatusError("check", rc, errMsg)
}

func (b *desktopBackend) read(handle uint64, path string) ([]byte, error) {
	var dataPtr unsafe.Pointer
	var dataLen uintptr
	var errPtr unsafe.Pointer
	rc := b.fns.Read(handle, path, &dataPtr, &dataLen, &errPtr)
	errMsg := b.takeCString(errPtr)
	if rc != codeOK {
		if dataPtr != nil {
			b.fns.FreeBytes(dataPtr, dataLen)
		}
		return nil, mapStatusError("read", rc, errMsg)
	}
	if dataPtr == nil || dataLen == 0 {
		return []byte{}, nil
	}
	defer b.fns.FreeBytes(dataPtr, dataLen)
	out := make([]byte, int(dataLen))
	copy(out, unsafe.Slice((*byte)(dataPtr), int(dataLen)))
	return out, nil
}

func (b *desktopBackend) write(handle uint64, path string, data []byte) error {
	var dataPtr unsafe.Pointer
	if len(data) > 0 {
		dataPtr = unsafe.Pointer(&data[0])
	}
	var errPtr unsafe.Pointer
	rc := b.fns.Write(handle, path, dataPtr, uintptr(len(data)), &errPtr)
	runtime.KeepAlive(data)
	errMsg := b.takeCString(errPtr)
	return mapStatusError("write", rc, errMsg)
}

func (b *desktopBackend) writeIfNotExists(handle uint64, path string, data []byte) error {
	var dataPtr unsafe.Pointer
	if len(data) > 0 {
		dataPtr = unsafe.Pointer(&data[0])
	}
	var errPtr unsafe.Pointer
	rc := b.fns.WriteIfNotExists(handle, path, dataPtr, uintptr(len(data)), &errPtr)
	runtime.KeepAlive(data)
	errMsg := b.takeCString(errPtr)
	return mapStatusError("write_if_not_exists", rc, errMsg)
}

func (b *desktopBackend) deleteObj(handle uint64, path string) error {
	var errPtr unsafe.Pointer
	rc := b.fns.Delete(handle, path, &errPtr)
	errMsg := b.takeCString(errPtr)
	return mapStatusError("delete", rc, errMsg)
}

func (b *desktopBackend) list(handle uint64, prefix string) (string, error) {
	var jsonPtr unsafe.Pointer
	var errPtr unsafe.Pointer
	rc := b.fns.List(handle, prefix, &jsonPtr, &errPtr)
	errMsg := b.takeCString(errPtr)
	if rc != codeOK {
		if jsonPtr != nil {
			b.fns.FreeStr(jsonPtr)
		}
		return "", mapStatusError("list", rc, errMsg)
	}
	return b.takeCString(jsonPtr), nil
}

func (b *desktopBackend) stat(handle uint64, path string) (string, error) {
	var jsonPtr unsafe.Pointer
	var errPtr unsafe.Pointer
	rc := b.fns.Stat(handle, path, &jsonPtr, &errPtr)
	errMsg := b.takeCString(errPtr)
	if rc != codeOK {
		if jsonPtr != nil {
			b.fns.FreeStr(jsonPtr)
		}
		return "", mapStatusError("stat", rc, errMsg)
	}
	return b.takeCString(jsonPtr), nil
}
