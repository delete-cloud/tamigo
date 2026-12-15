fn main() {
    println!("cargo:rerun-if-changed=build.rs");

    let target_os = std::env::var("CARGO_CFG_TARGET_OS").unwrap_or_default();
    match target_os.as_str() {
        "android" => {
            // Ensure CMake's IMPORTED target records DT_NEEDED: libtamio_opendal.so
            // instead of an absolute build-machine path, and enforce Android 15+ 16 KB
            // ELF LOAD segment alignment for Play Store compliance.
            println!("cargo:rustc-cdylib-link-arg=-Wl,-soname,libtamio_opendal.so");
            println!("cargo:rustc-cdylib-link-arg=-Wl,-z,max-page-size=16384");
        }
        "macos" => {
            // Keep a relocatable @rpath install_name even when invoked directly by
            // `mygo build` (which bypasses scripts/build-opendal.sh).
            println!("cargo:rustc-cdylib-link-arg=-Wl,-install_name,@rpath/libtamio_opendal.dylib");
        }
        _ => {}
    }
}
