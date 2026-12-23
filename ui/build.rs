//! Generates the RPC client from the daemon's .proto files at build time: protox compiles
//! them in Rust, so no protoc install is needed. For Windows it also embeds TopFrag Stats' icon in the
//! programs, as resource 1 (Explorer, the shortcuts and the tray use it).

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let dir = "../proto/tfparser/v1";
    let files: Vec<String> = ["common", "library", "match", "player", "steam", "system"]
        .iter()
        .map(|f| format!("{dir}/{f}.proto"))
        .collect();
    let fds = protox::compile(&files, ["../proto"])?;
    tonic_prost_build::configure()
        .build_server(false)
        .compile_fds(fds)?;
    println!("cargo:rerun-if-changed={dir}");
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows") {
        icon()?;
    }
    Ok(())
}

/// Compiles assets/icon/tfparser.rc with windres (llvm-mingw's, on PATH in
/// installer/windows/build.sh; WINDRES overrides) and links it into every program.
fn icon() -> Result<(), Box<dyn std::error::Error>> {
    let windres = std::env::var("WINDRES").unwrap_or_else(|_| "x86_64-w64-mingw32-windres".into());
    let out = std::path::Path::new(&std::env::var("OUT_DIR")?).join("icon.o");
    let version = format!("APP_VERSION={},0", std::env::var("CARGO_PKG_VERSION")?.replace('.', ","));
    let status = std::process::Command::new(&windres)
        .args(["-D", &version])
        .args(["-O", "coff", "-I", "assets/icon", "-i", "assets/icon/tfparser.rc", "-o"])
        .arg(&out)
        .status()
        .map_err(|e| format!("{windres} (for the icon): {e}"))?;
    if !status.success() {
        return Err(format!("{windres} failed on assets/icon/tfparser.rc").into());
    }
    println!("cargo:rustc-link-arg-bins={}", out.display());
    println!("cargo:rerun-if-changed=assets/icon/tfparser.rc");
    println!("cargo:rerun-if-changed=assets/icon/tfparser.ico");
    println!("cargo:rerun-if-env-changed=WINDRES");
    Ok(())
}
