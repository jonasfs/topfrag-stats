//! The window's side of the debug file (TopFragStats-debug.log, kept by the daemon in its data
//! folder): unexpected errors are reported to the daemon as they happen, and a crash is written to
//! the crash file next to it, which the daemon adds to the debug file within a minute.

use std::path::PathBuf;
use std::sync::Mutex;

use crate::client;
use crate::rpc::pb;

/// The debug file's path, from the daemon's status once connected.
static DEBUG_FILE: Mutex<Option<PathBuf>> = Mutex::new(None);

pub fn set_path(path: &str) {
    if !path.is_empty() {
        *DEBUG_FILE.lock().expect("debug file") = Some(PathBuf::from(path));
    }
}

pub fn path() -> Option<PathBuf> {
    DEBUG_FILE.lock().expect("debug file").clone()
}

/// Sends an error to the daemon's debug file, in the background; failures to send are ignored
/// (the daemon is down: the error that matters is in its own log).
pub fn report(doing: &str, message: String) {
    let doing = doing.to_string();
    let Ok(handle) = tokio::runtime::Handle::try_current() else { return };
    handle.spawn(async move {
        let _ = client::system()
            .report_error(pb::ReportErrorRequest {
                component: "window".into(),
                doing,
                message,
                details: String::new(),
                version: env!("CARGO_PKG_VERSION").into(),
            })
            .await;
    });
}

/// Writes a crash (a panic) next to the debug file before the window goes, since it can't call
/// the daemon anymore.
pub fn install_panic_hook() {
    let previous = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |info| {
        let backtrace = std::backtrace::Backtrace::force_capture();
        write_crash_file(&format!("tfparser-ui {} panicked: {info}\n{backtrace}\n", env!("CARGO_PKG_VERSION")));
        previous(info);
    }));
}

/// Appends to the crash file, which the daemon folds into the debug file: for errors when the
/// daemon can't be told. Next to the debug file once connected, else in the data folder.
pub fn write_crash_file(text: &str) {
    let Some(dir) = path().and_then(|p| p.parent().map(PathBuf::from)).or_else(crate::service::data_dir) else { return };
    use std::io::Write;
    if let Ok(mut f) = std::fs::OpenOptions::new().create(true).append(true).open(dir.join("TopFragStats-crash.txt")) {
        let _ = f.write_all(text.as_bytes());
    }
}

/// Shows the debug file in the system's file manager, selected where the OS allows it.
pub fn show() {
    let Some(p) = path() else { return };
    if cfg!(windows) {
        let _ = std::process::Command::new("explorer").arg(format!("/select,{}", p.display())).spawn();
    } else if let Some(dir) = p.parent() {
        let _ = open::that_detached(dir);
    }
}
