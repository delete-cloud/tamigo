// Package mobilebridge is Tamio's //mygo:native bridge for iOS and Android.
// On iOS, swift/Package.swift links TamioOpenDAL.xcframework (Rust staticlib)
// into a signed App-Store-compliant dynamic framework embedded in the app.
// On Android, kotlin/ links 16 KB page-aligned libtamio_opendal.so via JNI.
package mobilebridge

// Engine bridges Go's opendalnative package to the native libtamio_opendal
// C ABI on iOS and Android.
//
//mygo:native
type Engine interface {
	Open(scheme, configJSON string) (int64, error)
	CloseHandle(handle int64)
	Check(handle int64) error
	Read(handle int64, path string) ([]byte, error)
	Write(handle int64, path string, data []byte) error
	WriteIfNotExists(handle int64, path string, data []byte) error
	Delete(handle int64, path string) error
	List(handle int64, prefix string) (string, error)
	Stat(handle int64, path string) (string, error)
}
