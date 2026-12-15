import CTamioOpenDAL
import Foundation

func makeEngine() throws -> any Engine { NativeEngine() }

private func takeCString(_ ptr: UnsafeMutablePointer<CChar>?) -> String {
    guard let ptr else { return "" }
    defer { tamio_opendal_free_str(ptr) }
    return String(cString: ptr)
}

private func failure(_ rc: Int32, _ errPtr: UnsafeMutablePointer<CChar>?) -> NSError {
    let msg = takeCString(errPtr)
    return NSError(
        domain: "TamioOpenDAL",
        code: Int(rc),
        userInfo: [NSLocalizedDescriptionKey: msg.isEmpty ? "status code \(rc)" : msg]
    )
}

final class NativeEngine: Engine {
    func `open`(scheme: String, configJSON: String) throws -> Int64 {
        var handle: UInt64 = 0
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc = scheme.withCString { cScheme in
            configJSON.withCString { cCfg in
                tamio_opendal_open(cScheme, cCfg, &handle, &errPtr)
            }
        }
        if rc != TAMIO_OD_OK {
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
        return Int64(bitPattern: handle)
    }

    func closeHandle(handle: Int64) {
        tamio_opendal_close(UInt64(bitPattern: handle))
    }

    func check(handle: Int64) throws {
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc = tamio_opendal_check(UInt64(bitPattern: handle), &errPtr)
        if rc != TAMIO_OD_OK {
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
    }

    func read(handle: Int64, path: String) throws -> Data {
        var outData: UnsafeMutablePointer<UInt8>?
        var outLen: Int = 0
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc = path.withCString { cPath in
            tamio_opendal_read(UInt64(bitPattern: handle), cPath, &outData, &outLen, &errPtr)
        }
        if rc != TAMIO_OD_OK {
            if let outData { tamio_opendal_free_bytes(outData, outLen) }
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
        guard let outData, outLen > 0 else {
            return Data()
        }
        defer { tamio_opendal_free_bytes(outData, outLen) }
        return Data(bytes: outData, count: outLen)
    }

    func write(handle: Int64, path: String, data: Data) throws {
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc: Int32 = path.withCString { cPath in
            data.withUnsafeBytes { rawBuf in
                let ptr = rawBuf.bindMemory(to: UInt8.self).baseAddress
                return tamio_opendal_write(UInt64(bitPattern: handle), cPath, ptr, rawBuf.count, &errPtr)
            }
        }
        if rc != TAMIO_OD_OK {
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
    }

    func writeIfNotExists(handle: Int64, path: String, data: Data) throws {
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc: Int32 = path.withCString { cPath in
            data.withUnsafeBytes { rawBuf in
                let ptr = rawBuf.bindMemory(to: UInt8.self).baseAddress
                return tamio_opendal_write_if_not_exists(UInt64(bitPattern: handle), cPath, ptr, rawBuf.count, &errPtr)
            }
        }
        if rc != TAMIO_OD_OK {
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
    }

    func delete(handle: Int64, path: String) throws {
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc = path.withCString { cPath in
            tamio_opendal_delete(UInt64(bitPattern: handle), cPath, &errPtr)
        }
        if rc != TAMIO_OD_OK {
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
    }

    func list(handle: Int64, prefix: String) throws -> String {
        var outJSON: UnsafeMutablePointer<CChar>?
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc = prefix.withCString { cPrefix in
            tamio_opendal_list(UInt64(bitPattern: handle), cPrefix, &outJSON, &errPtr)
        }
        if rc != TAMIO_OD_OK {
            if let outJSON { tamio_opendal_free_str(outJSON) }
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
        return takeCString(outJSON)
    }

    func stat(handle: Int64, path: String) throws -> String {
        var outJSON: UnsafeMutablePointer<CChar>?
        var errPtr: UnsafeMutablePointer<CChar>?
        let rc = path.withCString { cPath in
            tamio_opendal_stat(UInt64(bitPattern: handle), cPath, &outJSON, &errPtr)
        }
        if rc != TAMIO_OD_OK {
            if let outJSON { tamio_opendal_free_str(outJSON) }
            throw failure(rc, errPtr)
        }
        if let errPtr { tamio_opendal_free_str(errPtr) }
        return takeCString(outJSON)
    }
}
