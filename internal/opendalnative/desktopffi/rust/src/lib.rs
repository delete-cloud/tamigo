use std::collections::HashMap;
use std::ffi::{CStr, CString};
use std::os::raw::c_char;
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::ptr;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Once, OnceLock, RwLock};
use std::time::Duration;

use opendal::layers::{RetryLayer, TimeoutLayer};
use opendal::{ErrorKind, HttpTransporter, OperationContext, Operator};
use opendal_http_transport_reqwest::ReqwestTransport;
use serde::Serialize;

pub const TAMIO_OD_OK: i32 = 0;
pub const TAMIO_OD_ERR_NOT_FOUND: i32 = 1;
pub const TAMIO_OD_ERR_CONFLICT: i32 = 2;
pub const TAMIO_OD_ERR_UNSUPPORTED_SCHEME: i32 = 3;
pub const TAMIO_OD_ERR_INVALID_CONFIG: i32 = 4;
pub const TAMIO_OD_ERR_INVALID_PATH: i32 = 5;
pub const TAMIO_OD_ERR_AUTH_FAILED: i32 = 6;
pub const TAMIO_OD_ERR_IO: i32 = 7;
pub const TAMIO_OD_ERR_INTERNAL: i32 = 8;
pub const TAMIO_OD_ERR_UNSUPPORTED_OP: i32 = 9;

const SUPPORTED_SCHEMES: &[&str] = &[
    "s3", "webdav", "fs", "sftp", "oss", "cos", "b2", "gdrive", "dropbox", "onedrive",
];

static INIT_ONCE: Once = Once::new();
static RUNTIME: OnceLock<Result<tokio::runtime::Runtime, String>> = OnceLock::new();
static HTTP_CLIENT: OnceLock<Result<reqwest::Client, String>> = OnceLock::new();
static NEXT_HANDLE: AtomicU64 = AtomicU64::new(1);
static OPERATORS: OnceLock<RwLock<HashMap<u64, Arc<Operator>>>> = OnceLock::new();

#[derive(Debug, Clone, Serialize)]
struct ObjectMetaJson {
    path: String,
    size: i64,
    #[serde(skip_serializing_if = "Option::is_none")]
    etag: Option<String>,
    #[serde(rename = "lastModified", skip_serializing_if = "Option::is_none")]
    last_modified: Option<String>,
    #[serde(rename = "isDir", skip_serializing_if = "is_false")]
    is_dir: bool,
}

fn is_false(v: &bool) -> bool {
    !*v
}

#[derive(Debug)]
struct FfiError {
    code: i32,
    message: String,
}

impl FfiError {
    fn new(code: i32, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
        }
    }
}

fn operators() -> &'static RwLock<HashMap<u64, Arc<Operator>>> {
    OPERATORS.get_or_init(|| RwLock::new(HashMap::new()))
}

fn ensure_initialized() {
    INIT_ONCE.call_once(|| {
        // Install rustls aws-lc-rs provider process-wide (reusing the same
        // aws-lc-rs crypto backend already pulled in by russh/sftp so we don't
        // ship a duplicate ring stack). Ignore Err if another component installed one first.
        let _ = rustls::crypto::aws_lc_rs::default_provider().install_default();
        // Explicitly register OpenDAL services & default transports: required when
        // default-features = false and prevents linker stripping of ctor hooks in staticlib.
        opendal::install_default();
    });
}

fn runtime() -> Result<&'static tokio::runtime::Runtime, FfiError> {
    let res = RUNTIME.get_or_init(|| {
        let workers = std::thread::available_parallelism()
            .map(|n| n.get().clamp(2, 4))
            .unwrap_or(2);
        tokio::runtime::Builder::new_multi_thread()
            .worker_threads(workers)
            .thread_name("tamio-opendal")
            .enable_all()
            .build()
            .map_err(|e| format!("failed to initialize tokio runtime: {e}"))
    });
    res.as_ref()
        .map_err(|msg| FfiError::new(TAMIO_OD_ERR_INTERNAL, msg.clone()))
}

fn shared_http_client() -> Result<reqwest::Client, FfiError> {
    ensure_initialized();
    let res = HTTP_CLIENT.get_or_init(|| {
        let provider = Arc::new(rustls::crypto::aws_lc_rs::default_provider());
        let root_store = rustls::RootCertStore {
            roots: webpki_roots::TLS_SERVER_ROOTS.to_vec(),
        };
        let tls_config = rustls::ClientConfig::builder_with_provider(provider)
            .with_safe_default_protocol_versions()
            .map_err(|e| format!("failed to configure rustls protocol versions: {e}"))?
            .with_root_certificates(root_store)
            .with_no_client_auth();

        reqwest::Client::builder()
            .tls_backend_preconfigured(tls_config)
            .connect_timeout(Duration::from_secs(15))
            .pool_idle_timeout(Duration::from_secs(60))
            .build()
            .map_err(|e| format!("failed to build shared reqwest client: {e}"))
    });
    res.clone()
        .map_err(|msg| FfiError::new(TAMIO_OD_ERR_INTERNAL, msg))
}

fn map_opendal_err(err: opendal::Error) -> FfiError {
    let code = match err.kind() {
        ErrorKind::NotFound => TAMIO_OD_ERR_NOT_FOUND,
        ErrorKind::AlreadyExists | ErrorKind::ConditionNotMatch => TAMIO_OD_ERR_CONFLICT,
        ErrorKind::Unsupported => TAMIO_OD_ERR_UNSUPPORTED_OP,
        ErrorKind::ConfigInvalid => TAMIO_OD_ERR_INVALID_CONFIG,
        ErrorKind::IsADirectory | ErrorKind::NotADirectory | ErrorKind::IsSameFile => {
            TAMIO_OD_ERR_INVALID_PATH
        }
        ErrorKind::PermissionDenied => TAMIO_OD_ERR_AUTH_FAILED,
        _ => TAMIO_OD_ERR_IO,
    };
    FfiError::new(code, err.to_string())
}

fn map_open_err(err: opendal::Error) -> FfiError {
    if err.kind() == ErrorKind::Unsupported {
        return FfiError::new(TAMIO_OD_ERR_UNSUPPORTED_SCHEME, err.to_string());
    }
    map_opendal_err(err)
}

fn normalize_relative_path(raw: &str, allow_empty: bool) -> Result<String, FfiError> {
    if raw.is_empty() {
        if allow_empty {
            return Ok(String::new());
        }
        return Err(FfiError::new(TAMIO_OD_ERR_INVALID_PATH, "path is empty"));
    }
    if raw.contains('\0') || raw.contains('\\') {
        return Err(FfiError::new(
            TAMIO_OD_ERR_INVALID_PATH,
            format!("path contains illegal character: {raw:?}"),
        ));
    }
    if raw.starts_with('/') {
        return Err(FfiError::new(
            TAMIO_OD_ERR_INVALID_PATH,
            format!("absolute path is not allowed: {raw:?}"),
        ));
    }
    let mut parts = Vec::new();
    for seg in raw.split('/') {
        if seg.is_empty() || seg == "." {
            continue;
        }
        if seg == ".." {
            return Err(FfiError::new(
                TAMIO_OD_ERR_INVALID_PATH,
                format!("path traversal is not allowed: {raw:?}"),
            ));
        }
        parts.push(seg);
    }
    if parts.is_empty() {
        if allow_empty {
            return Ok(String::new());
        }
        return Err(FfiError::new(
            TAMIO_OD_ERR_INVALID_PATH,
            format!("path normalizes to empty: {raw:?}"),
        ));
    }
    Ok(parts.join("/"))
}

fn open_operator_impl(scheme: &str, config_json: &str) -> Result<u64, FfiError> {
    ensure_initialized();
    let rt = runtime()?;
    let client = shared_http_client()?;

    let normalized_scheme = scheme.trim().to_ascii_lowercase();
    if !SUPPORTED_SCHEMES.contains(&normalized_scheme.as_str()) {
        return Err(FfiError::new(
            TAMIO_OD_ERR_UNSUPPORTED_SCHEME,
            format!("unsupported storage scheme: {scheme:?}"),
        ));
    }

    let opts: HashMap<String, String> = serde_json::from_str(config_json).map_err(|e| {
        FfiError::new(
            TAMIO_OD_ERR_INVALID_CONFIG,
            format!("invalid config JSON: {e}"),
        )
    })?;

    if normalized_scheme == "fs" {
        let root = opts.get("root").map(String::as_str).unwrap_or("").trim();
        if root.is_empty() {
            return Err(FfiError::new(
                TAMIO_OD_ERR_INVALID_CONFIG,
                "fs backend requires non-empty 'root' option",
            ));
        }
    }

    let transport = HttpTransporter::new(ReqwestTransport::new(client));
    let op_ctx = OperationContext::new().with_http_transport(transport);

    let _guard = rt.enter();
    let op = Operator::via_iter(&normalized_scheme, opts)
        .map_err(map_open_err)?
        .with_context(op_ctx)
        .layer(
            TimeoutLayer::new()
                .with_timeout(Duration::from_secs(30))
                .with_io_timeout(Duration::from_secs(120)),
        )
        .layer(RetryLayer::new());

    let handle = NEXT_HANDLE.fetch_add(1, Ordering::Relaxed);
    let mut table = operators()
        .write()
        .map_err(|_| FfiError::new(TAMIO_OD_ERR_INTERNAL, "operator table lock poisoned"))?;
    table.insert(handle, Arc::new(op));
    Ok(handle)
}

fn lookup_operator(handle: u64) -> Result<Arc<Operator>, FfiError> {
    if handle == 0 {
        return Err(FfiError::new(
            TAMIO_OD_ERR_INVALID_CONFIG,
            "invalid operator handle 0",
        ));
    }
    let table = operators()
        .read()
        .map_err(|_| FfiError::new(TAMIO_OD_ERR_INTERNAL, "operator table lock poisoned"))?;
    table.get(&handle).cloned().ok_or_else(|| {
        FfiError::new(
            TAMIO_OD_ERR_INVALID_CONFIG,
            format!("operator handle {handle} is closed or unknown"),
        )
    })
}

fn close_operator_impl(handle: u64) {
    if handle == 0 {
        return;
    }
    if let Ok(mut table) = operators().write() {
        if let Some(op) = table.remove(&handle) {
            if let Ok(rt) = runtime() {
                let _guard = rt.enter();
                drop(op);
            }
        }
    }
}

fn meta_to_json(path: String, meta: &opendal::Metadata) -> ObjectMetaJson {
    let last_modified = meta.last_modified().map(|ts| ts.to_string());
    let etag = meta.etag().map(str::to_owned);
    let size = i64::try_from(meta.content_length()).unwrap_or(i64::MAX);
    ObjectMetaJson {
        path,
        size,
        etag,
        last_modified,
        is_dir: meta.is_dir(),
    }
}

fn check_impl(handle: u64) -> Result<(), FfiError> {
    let op = lookup_operator(handle)?;
    let rt = runtime()?;
    rt.block_on(op.check()).map_err(map_opendal_err)
}

fn read_impl(handle: u64, raw_path: &str) -> Result<Vec<u8>, FfiError> {
    let op = lookup_operator(handle)?;
    let path = normalize_relative_path(raw_path, false)?;
    let rt = runtime()?;
    let buf = rt.block_on(op.read(&path)).map_err(map_opendal_err)?;
    Ok(buf.to_vec())
}

fn write_impl(handle: u64, raw_path: &str, data: &[u8]) -> Result<(), FfiError> {
    let op = lookup_operator(handle)?;
    let path = normalize_relative_path(raw_path, false)?;
    let rt = runtime()?;
    let bytes = data.to_vec();
    rt.block_on(async move { op.write(&path, bytes).await })
        .map(|_| ())
        .map_err(map_opendal_err)
}

fn write_if_not_exists_impl(handle: u64, raw_path: &str, data: &[u8]) -> Result<(), FfiError> {
    let op = lookup_operator(handle)?;
    let path = normalize_relative_path(raw_path, false)?;
    let rt = runtime()?;
    let bytes = data.to_vec();
    // Explicitly never fall back to unconditional op.write() when unsupported:
    // ErrorKind::Unsupported maps cleanly to TAMIO_OD_ERR_UNSUPPORTED_OP so callers
    // handle lack of atomic create-if-absent without silent corruption.
    rt.block_on(async move { op.write_with(&path, bytes).if_not_exists(true).await })
        .map(|_| ())
        .map_err(map_opendal_err)
}

fn delete_impl(handle: u64, raw_path: &str) -> Result<(), FfiError> {
    let op = lookup_operator(handle)?;
    let path = normalize_relative_path(raw_path, false)?;
    let rt = runtime()?;
    rt.block_on(op.delete(&path)).map_err(map_opendal_err)
}

fn stat_impl(handle: u64, raw_path: &str) -> Result<String, FfiError> {
    let op = lookup_operator(handle)?;
    let path = normalize_relative_path(raw_path, false)?;
    let rt = runtime()?;
    let meta = rt.block_on(op.stat(&path)).map_err(map_opendal_err)?;
    let json_meta = meta_to_json(path, &meta);
    serde_json::to_string(&json_meta)
        .map_err(|e| FfiError::new(TAMIO_OD_ERR_INTERNAL, format!("encode stat JSON: {e}")))
}

fn list_impl(handle: u64, raw_prefix: &str) -> Result<String, FfiError> {
    let op = lookup_operator(handle)?;
    let normalized = normalize_relative_path(raw_prefix, true)?;
    let rt = runtime()?;

    // OpenDAL requires either "" (root) or a directory prefix ending with "/".
    // When the caller passes a prefix like "tamio-sync/v3/heads" or "tamio-sync/v3/heads/",
    // try listing the directory directly; if the prefix does not end with "/" and matches
    // nothing as a directory (e.g. partial filename prefix), fall back to listing its parent
    // directory and filtering by prefix.
    let (list_dir, filter_prefix) = if normalized.is_empty() {
        (String::new(), String::new())
    } else if raw_prefix.ends_with('/') {
        let dir = format!("{normalized}/");
        (dir.clone(), dir)
    } else {
        match normalized.rsplit_once('/') {
            Some((parent, _)) => (format!("{parent}/"), normalized.clone()),
            None => (String::new(), normalized.clone()),
        }
    };

    let entries = rt
        .block_on(async {
            match op.list_with(&list_dir).recursive(true).await {
                Ok(v) => Ok(v),
                Err(e) if e.kind() == ErrorKind::NotFound => Ok(Vec::new()),
                Err(e) => Err(e),
            }
        })
        .map_err(map_opendal_err)?;

    let mut out = Vec::new();
    for entry in entries {
        let meta = entry.metadata();
        if meta.is_dir() {
            continue;
        }
        let p = entry.path().trim_start_matches('/').to_owned();
        if p.is_empty() {
            continue;
        }
        if !filter_prefix.is_empty() && !p.starts_with(&filter_prefix) {
            continue;
        }
        out.push(meta_to_json(p, meta));
    }
    out.sort_by(|a, b| a.path.cmp(&b.path));

    serde_json::to_string(&out)
        .map_err(|e| FfiError::new(TAMIO_OD_ERR_INTERNAL, format!("encode list JSON: {e}")))
}

unsafe fn write_err(out_err: *mut *mut c_char, message: &str) {
    if out_err.is_null() {
        return;
    }
    let sanitized = message.replace('\0', " ");
    if let Ok(cstr) = CString::new(sanitized) {
        *out_err = cstr.into_raw();
    } else {
        *out_err = ptr::null_mut();
    }
}

unsafe fn clear_err(out_err: *mut *mut c_char) {
    if !out_err.is_null() {
        *out_err = ptr::null_mut();
    }
}

unsafe fn cstr_to_str<'a>(ptr: *const c_char, field: &str) -> Result<&'a str, FfiError> {
    if ptr.is_null() {
        return Err(FfiError::new(
            TAMIO_OD_ERR_INVALID_CONFIG,
            format!("{field} pointer is null"),
        ));
    }
    CStr::from_ptr(ptr).to_str().map_err(|e| {
        FfiError::new(
            TAMIO_OD_ERR_INVALID_CONFIG,
            format!("{field} is not valid UTF-8: {e}"),
        )
    })
}

fn guard_ffi(out_err: *mut *mut c_char, f: impl FnOnce() -> Result<(), FfiError>) -> i32 {
    unsafe { clear_err(out_err) };
    match catch_unwind(AssertUnwindSafe(f)) {
        Ok(Ok(())) => TAMIO_OD_OK,
        Ok(Err(e)) => {
            unsafe { write_err(out_err, &e.message) };
            e.code
        }
        Err(panic_payload) => {
            let msg = if let Some(s) = panic_payload.downcast_ref::<&str>() {
                format!("internal panic: {s}")
            } else if let Some(s) = panic_payload.downcast_ref::<String>() {
                format!("internal panic: {s}")
            } else {
                "internal panic in tamio_opendal".to_owned()
            };
            unsafe { write_err(out_err, &msg) };
            TAMIO_OD_ERR_INTERNAL
        }
    }
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_open(
    scheme: *const c_char,
    config_json: *const c_char,
    out_handle: *mut u64,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        if out_handle.is_null() {
            return Err(FfiError::new(
                TAMIO_OD_ERR_INVALID_CONFIG,
                "out_handle pointer is null",
            ));
        }
        *out_handle = 0;
        let scheme_str = cstr_to_str(scheme, "scheme")?;
        let config_str = cstr_to_str(config_json, "config_json")?;
        let handle = open_operator_impl(scheme_str, config_str)?;
        *out_handle = handle;
        Ok(())
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_close(handle: u64) {
    let _ = catch_unwind(AssertUnwindSafe(|| close_operator_impl(handle)));
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_check(handle: u64, out_err: *mut *mut c_char) -> i32 {
    guard_ffi(out_err, || check_impl(handle))
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_read(
    handle: u64,
    path: *const c_char,
    out_data: *mut *mut u8,
    out_len: *mut usize,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        if out_data.is_null() || out_len.is_null() {
            return Err(FfiError::new(
                TAMIO_OD_ERR_INVALID_CONFIG,
                "out_data or out_len pointer is null",
            ));
        }
        *out_data = ptr::null_mut();
        *out_len = 0;
        let path_str = cstr_to_str(path, "path")?;
        let data = read_impl(handle, path_str)?;
        let len = data.len();
        if len > 0 {
            let mut boxed = data.into_boxed_slice();
            let raw = boxed.as_mut_ptr();
            std::mem::forget(boxed);
            *out_data = raw;
            *out_len = len;
        }
        Ok(())
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_write(
    handle: u64,
    path: *const c_char,
    data: *const u8,
    len: usize,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        let path_str = cstr_to_str(path, "path")?;
        let slice = if len == 0 {
            &[][..]
        } else {
            if data.is_null() {
                return Err(FfiError::new(
                    TAMIO_OD_ERR_INVALID_CONFIG,
                    "data pointer is null with non-zero len",
                ));
            }
            std::slice::from_raw_parts(data, len)
        };
        write_impl(handle, path_str, slice)
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_write_if_not_exists(
    handle: u64,
    path: *const c_char,
    data: *const u8,
    len: usize,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        let path_str = cstr_to_str(path, "path")?;
        let slice = if len == 0 {
            &[][..]
        } else {
            if data.is_null() {
                return Err(FfiError::new(
                    TAMIO_OD_ERR_INVALID_CONFIG,
                    "data pointer is null with non-zero len",
                ));
            }
            std::slice::from_raw_parts(data, len)
        };
        write_if_not_exists_impl(handle, path_str, slice)
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_delete(
    handle: u64,
    path: *const c_char,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        let path_str = cstr_to_str(path, "path")?;
        delete_impl(handle, path_str)
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_list(
    handle: u64,
    prefix: *const c_char,
    out_json: *mut *mut c_char,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        if out_json.is_null() {
            return Err(FfiError::new(
                TAMIO_OD_ERR_INVALID_CONFIG,
                "out_json pointer is null",
            ));
        }
        *out_json = ptr::null_mut();
        let prefix_str = cstr_to_str(prefix, "prefix")?;
        let json = list_impl(handle, prefix_str)?;
        let cstr = CString::new(json)
            .map_err(|e| FfiError::new(TAMIO_OD_ERR_INTERNAL, format!("invalid JSON string: {e}")))?;
        *out_json = cstr.into_raw();
        Ok(())
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_stat(
    handle: u64,
    path: *const c_char,
    out_json: *mut *mut c_char,
    out_err: *mut *mut c_char,
) -> i32 {
    guard_ffi(out_err, || {
        if out_json.is_null() {
            return Err(FfiError::new(
                TAMIO_OD_ERR_INVALID_CONFIG,
                "out_json pointer is null",
            ));
        }
        *out_json = ptr::null_mut();
        let path_str = cstr_to_str(path, "path")?;
        let json = stat_impl(handle, path_str)?;
        let cstr = CString::new(json)
            .map_err(|e| FfiError::new(TAMIO_OD_ERR_INTERNAL, format!("invalid JSON string: {e}")))?;
        *out_json = cstr.into_raw();
        Ok(())
    })
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_free_bytes(ptr: *mut u8, len: usize) {
    if ptr.is_null() || len == 0 {
        return;
    }
    let _ = catch_unwind(AssertUnwindSafe(|| {
        let slice = std::ptr::slice_from_raw_parts_mut(ptr, len);
        drop(Box::from_raw(slice));
    }));
}

#[no_mangle]
pub unsafe extern "C" fn tamio_opendal_free_str(ptr: *mut c_char) {
    if ptr.is_null() {
        return;
    }
    let _ = catch_unwind(AssertUnwindSafe(|| {
        drop(CString::from_raw(ptr));
    }));
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::Value;

    #[test]
    fn fs_full_crud_and_not_found() {
        let dir = tempfile::tempdir().expect("tempdir");
        let cfg = serde_json::json!({
            "root": dir.path().to_string_lossy(),
        })
        .to_string();

        let h = open_operator_impl("fs", &cfg).expect("open fs");
        check_impl(h).expect("check fs");

        // Write nested object
        let payload = b"encrypted-tamio-snapshot-v3-payload";
        write_impl(h, "tamio-sync/v3/snapshots/001.tbk", payload).expect("write");
        write_impl(h, "tamio-sync/v3/heads/dev-a.json", b"{\"seq\":1}").expect("write head");

        // Read back exact bytes
        let got = read_impl(h, "tamio-sync/v3/snapshots/001.tbk").expect("read");
        assert_eq!(got, payload);

        // Stat exact metadata
        let stat_raw = stat_impl(h, "tamio-sync/v3/snapshots/001.tbk").expect("stat");
        let stat_val: Value = serde_json::from_str(&stat_raw).expect("stat json");
        assert_eq!(stat_val["path"], "tamio-sync/v3/snapshots/001.tbk");
        assert_eq!(stat_val["size"], payload.len() as i64);

        // List with trailing slash prefix
        let list_heads_raw = list_impl(h, "tamio-sync/v3/heads/").expect("list heads");
        let list_heads: Vec<Value> = serde_json::from_str(&list_heads_raw).expect("list json");
        assert_eq!(list_heads.len(), 1);
        assert_eq!(list_heads[0]["path"], "tamio-sync/v3/heads/dev-a.json");

        // List all under root
        let list_all_raw = list_impl(h, "").expect("list root");
        let list_all: Vec<Value> = serde_json::from_str(&list_all_raw).expect("list all json");
        let paths: Vec<&str> = list_all
            .iter()
            .map(|v| v["path"].as_str().unwrap())
            .collect();
        assert_eq!(
            paths,
            vec![
                "tamio-sync/v3/heads/dev-a.json",
                "tamio-sync/v3/snapshots/001.tbk"
            ]
        );

        // List non-existent prefix returns empty array, not error
        let list_missing = list_impl(h, "tamio-sync/v3/nonexistent/").expect("list missing");
        assert_eq!(list_missing, "[]");

        // Delete & verify NotFound
        delete_impl(h, "tamio-sync/v3/snapshots/001.tbk").expect("delete");
        let err = read_impl(h, "tamio-sync/v3/snapshots/001.tbk").unwrap_err();
        assert_eq!(err.code, TAMIO_OD_ERR_NOT_FOUND);
        let stat_err = stat_impl(h, "tamio-sync/v3/snapshots/001.tbk").unwrap_err();
        assert_eq!(stat_err.code, TAMIO_OD_ERR_NOT_FOUND);

        close_operator_impl(h);
        // Double close is safe; using closed handle fails fast.
        close_operator_impl(h);
        let closed_err = check_impl(h).unwrap_err();
        assert_eq!(closed_err.code, TAMIO_OD_ERR_INVALID_CONFIG);
    }

    #[test]
    fn ffi_c_abi_roundtrip_and_memory_cleanup() {
        let dir = tempfile::tempdir().expect("tempdir");
        let scheme = CString::new("fs").unwrap();
        let cfg = CString::new(
            serde_json::json!({ "root": dir.path().to_string_lossy() }).to_string(),
        )
        .unwrap();
        let mut handle: u64 = 0;
        let mut err_ptr: *mut c_char = ptr::null_mut();

        unsafe {
            assert_eq!(
                tamio_opendal_open(scheme.as_ptr(), cfg.as_ptr(), &mut handle, &mut err_ptr),
                TAMIO_OD_OK
            );
            assert_ne!(handle, 0);
            assert!(err_ptr.is_null());

            let path = CString::new("repo.json").unwrap();
            let payload = b"{\"schemaVersion\":3}";
            assert_eq!(
                tamio_opendal_write(
                    handle,
                    path.as_ptr(),
                    payload.as_ptr(),
                    payload.len(),
                    &mut err_ptr
                ),
                TAMIO_OD_OK
            );

            let mut out_data: *mut u8 = ptr::null_mut();
            let mut out_len: usize = 0;
            assert_eq!(
                tamio_opendal_read(
                    handle,
                    path.as_ptr(),
                    &mut out_data,
                    &mut out_len,
                    &mut err_ptr
                ),
                TAMIO_OD_OK
            );
            let slice = std::slice::from_raw_parts(out_data, out_len);
            assert_eq!(slice, payload);
            tamio_opendal_free_bytes(out_data, out_len);

            // Empty payload write/read round-trip
            let empty_path = CString::new("empty.bin").unwrap();
            assert_eq!(
                tamio_opendal_write(handle, empty_path.as_ptr(), ptr::null(), 0, &mut err_ptr),
                TAMIO_OD_OK
            );
            assert_eq!(
                tamio_opendal_read(
                    handle,
                    empty_path.as_ptr(),
                    &mut out_data,
                    &mut out_len,
                    &mut err_ptr
                ),
                TAMIO_OD_OK
            );
            assert!(out_data.is_null());
            assert_eq!(out_len, 0);

            // Missing key returns TAMIO_OD_ERR_NOT_FOUND with non-null error string
            let missing = CString::new("does/not/exist").unwrap();
            let rc = tamio_opendal_read(
                handle,
                missing.as_ptr(),
                &mut out_data,
                &mut out_len,
                &mut err_ptr,
            );
            assert_eq!(rc, TAMIO_OD_ERR_NOT_FOUND);
            assert!(!err_ptr.is_null());
            let err_msg = CStr::from_ptr(err_ptr).to_str().unwrap().to_owned();
            assert!(!err_msg.is_empty());
            tamio_opendal_free_str(err_ptr);

            tamio_opendal_close(handle);
        }
    }

    #[test]
    fn rejects_invalid_paths_and_unknown_schemes() {
        let dir = tempfile::tempdir().expect("tempdir");
        let cfg = serde_json::json!({ "root": dir.path().to_string_lossy() }).to_string();

        let err = open_operator_impl("unknown_cloud", &cfg).unwrap_err();
        assert_eq!(err.code, TAMIO_OD_ERR_UNSUPPORTED_SCHEME);

        let err = open_operator_impl("fs", "{not-valid-json").unwrap_err();
        assert_eq!(err.code, TAMIO_OD_ERR_INVALID_CONFIG);

        let err = open_operator_impl("fs", "{}").unwrap_err();
        assert_eq!(err.code, TAMIO_OD_ERR_INVALID_CONFIG);

        let h = open_operator_impl("fs", &cfg).unwrap();
        for bad in ["", "/abs/path", "../escape", "a/../b", "a\\b"] {
            let e = read_impl(h, bad).unwrap_err();
            assert_eq!(e.code, TAMIO_OD_ERR_INVALID_PATH, "bad path: {bad}");
        }
        close_operator_impl(h);
    }

    #[test]
    fn constructs_all_tier1_remote_operators_from_config() {
        let cases: &[(&str, Value)] = &[
            (
                "s3",
                serde_json::json!({
                    "bucket": "tamio-backup-test",
                    "region": "us-east-1",
                    "endpoint": "http://127.0.0.1:9000",
                    "access_key_id": "test-key",
                    "secret_access_key": "test-secret",
                }),
            ),
            (
                "webdav",
                serde_json::json!({
                    "endpoint": "http://127.0.0.1:8080/dav",
                    "username": "alice",
                    "password": "secret",
                }),
            ),
            (
                "sftp",
                serde_json::json!({
                    "endpoint": "127.0.0.1:2222",
                    "user": "tamio",
                    "root": "/backups",
                }),
            ),
            (
                "oss",
                serde_json::json!({
                    "bucket": "tamio-oss",
                    "endpoint": "https://oss-cn-hangzhou.aliyuncs.com",
                    "access_key_id": "ak",
                    "access_key_secret": "sk",
                }),
            ),
            (
                "cos",
                serde_json::json!({
                    "bucket": "tamio-1250000000",
                    "endpoint": "https://tamio-1250000000.cos.ap-shanghai.myqcloud.com",
                    "secret_id": "sid",
                    "secret_key": "skey",
                }),
            ),
            (
                "b2",
                serde_json::json!({
                    "bucket": "tamio-b2",
                    "bucket_id": "bucket-id-123",
                    "application_key_id": "key-id",
                    "application_key": "app-key",
                }),
            ),
        ];

        for (scheme, cfg) in cases {
            let h = open_operator_impl(scheme, &cfg.to_string())
                .unwrap_or_else(|e| panic!("open {scheme} failed: {e:?}"));
            assert_ne!(h, 0);
            close_operator_impl(h);
        }
    }

    #[test]
    fn retry_layer_has_tokio_executor_and_retries_transient_http_503() {
        use std::io::{Read, Write};
        use std::net::TcpListener;
        use std::sync::atomic::AtomicUsize;

        let listener = TcpListener::bind("127.0.0.1:0").expect("bind local listener");
        listener
            .set_nonblocking(true)
            .expect("set listener nonblocking");
        let addr = listener.local_addr().expect("local_addr");
        let hits = Arc::new(AtomicUsize::new(0));
        let hits_bg = Arc::clone(&hits);
        let stop = Arc::new(std::sync::atomic::AtomicBool::new(false));
        let stop_bg = Arc::clone(&stop);

        let srv = std::thread::spawn(move || {
            let deadline = std::time::Instant::now() + Duration::from_secs(10);
            while !stop_bg.load(Ordering::SeqCst) && std::time::Instant::now() < deadline {
                match listener.accept() {
                    Ok((mut stream, _)) => {
                        let _ = stream.set_nonblocking(false);
                        let _ = stream.set_read_timeout(Some(Duration::from_secs(2)));
                        let mut buf = [0u8; 4096];
                        let _ = stream.read(&mut buf);
                        let n = hits_bg.fetch_add(1, Ordering::SeqCst) + 1;
                        if n == 1 {
                            let resp = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 9\r\nConnection: close\r\n\r\ntry-again";
                            let _ = stream.write_all(resp.as_bytes());
                        } else {
                            let body = b"retry-ok-payload";
                            let resp = format!(
                                "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                                body.len()
                            );
                            let _ = stream.write_all(resp.as_bytes());
                            let _ = stream.write_all(body);
                            break;
                        }
                    }
                    Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                        std::thread::sleep(Duration::from_millis(10));
                    }
                    Err(_) => break,
                }
            }
        });

        let cfg = serde_json::json!({
            "endpoint": format!("http://{addr}"),
            "root": "/dav",
        })
        .to_string();
        let h = open_operator_impl("webdav", &cfg).expect("open webdav");
        let res = read_impl(h, "tamio-sync/v3/repo.json");
        close_operator_impl(h);
        stop.store(true, Ordering::SeqCst);
        let _ = srv.join();

        let data = res.expect("transient 503 must be retried with tokio executor, not fail");
        assert_eq!(data, b"retry-ok-payload");
        assert!(
            hits.load(Ordering::SeqCst) >= 2,
            "expected RetryLayer to retry after initial 503"
        );
    }

    #[test]
    fn auto_simulate_enables_recursive_list_on_sftp_and_onedrive() {
        let sftp_cfg = serde_json::json!({
            "endpoint": "127.0.0.1:2222",
            "user": "tamio",
            "root": "/backups",
        })
        .to_string();
        let h_sftp = open_operator_impl("sftp", &sftp_cfg).expect("open sftp");
        let sftp_op = lookup_operator(h_sftp).expect("lookup sftp");
        assert!(
            sftp_op.info().capability().list_with_recursive(),
            "sftp operator must support recursive listing via auto-simulate"
        );
        close_operator_impl(h_sftp);

        let od_cfg = serde_json::json!({
            "root": "/tamio",
            "client_id": "test-client",
            "refresh_token": "test-refresh",
        })
        .to_string();
        let h_od = open_operator_impl("onedrive", &od_cfg).expect("open onedrive");
        let od_op = lookup_operator(h_od).expect("lookup onedrive");
        assert!(
            od_op.info().capability().list_with_recursive(),
            "onedrive operator must support recursive listing via auto-simulate"
        );
        close_operator_impl(h_od);
    }

    #[test]
    fn map_opendal_err_does_not_misclassify_unsupported_op_as_scheme() {
        let err = map_opendal_err(opendal::Error::new(
            ErrorKind::Unsupported,
            "operation not supported by backend",
        ));
        assert_ne!(
            err.code, TAMIO_OD_ERR_UNSUPPORTED_SCHEME,
            "operation-level Unsupported must not masquerade as unsupported scheme"
        );
        assert_eq!(err.code, TAMIO_OD_ERR_UNSUPPORTED_OP);
    }

    #[test]
    fn fs_write_if_not_exists_enforces_atomic_create_and_returns_conflict() {
        let dir = tempfile::tempdir().expect("tempdir");
        let cfg = serde_json::json!({ "root": dir.path().to_string_lossy() }).to_string();
        let h = open_operator_impl("fs", &cfg).expect("open fs");

        let first = b"{\"salt\":\"AAAA\"}";
        let second = b"{\"salt\":\"BBBB\"}";
        write_if_not_exists_impl(h, "tamio-sync/v3/repo.json", first)
            .expect("first write_if_not_exists must succeed");

        let err = write_if_not_exists_impl(h, "tamio-sync/v3/repo.json", second)
            .expect_err("second write_if_not_exists must fail with conflict");
        assert_eq!(err.code, TAMIO_OD_ERR_CONFLICT);

        // Existing contents must remain untouched.
        let got = read_impl(h, "tamio-sync/v3/repo.json").expect("read repo.json");
        assert_eq!(got, first);

        // Also exercise the C ABI entrypoint directly.
        let c_path = CString::new("tamio-sync/v3/repo.json").unwrap();
        let mut err_ptr: *mut c_char = ptr::null_mut();
        unsafe {
            let rc = tamio_opendal_write_if_not_exists(
                h,
                c_path.as_ptr(),
                second.as_ptr(),
                second.len(),
                &mut err_ptr,
            );
            assert_eq!(rc, TAMIO_OD_ERR_CONFLICT);
            assert!(!err_ptr.is_null());
            tamio_opendal_free_str(err_ptr);
        }

        // Unsupported backend (e.g. b2 without write_with_if_not_exists) must return
        // TAMIO_OD_ERR_UNSUPPORTED_OP rather than silently overwriting.
        let b2_cfg = serde_json::json!({
            "bucket": "tamio-b2",
            "bucket_id": "b2-id",
            "application_key_id": "kid",
            "application_key": "ksec",
        })
        .to_string();
        let h_b2 = open_operator_impl("b2", &b2_cfg).expect("open b2");
        let b2_err = write_if_not_exists_impl(h_b2, "tamio-sync/v3/repo.json", first)
            .expect_err("b2 write_if_not_exists should report unsupported");
        assert_eq!(b2_err.code, TAMIO_OD_ERR_UNSUPPORTED_OP);
        close_operator_impl(h_b2);

        close_operator_impl(h);
    }
}
