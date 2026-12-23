//! One window at a time: opening TopFrag Stats while its window is open brings that window to the
//! front instead of opening a second one.
//!
//! The window holds a lock file in the data folder for as long as it runs; the OS releases it when
//! the window closes or crashes. A second window that can't take it asks the daemon to show the
//! open one (`ShowWindow`), then exits before opening anything.

use std::fs::File;
use std::path::PathBuf;
use std::sync::OnceLock;
use std::time::{Duration, Instant};

use crate::client;
use crate::rpc::pb;

const LOCK_NAME: &str = "TopFragStats-window.lock";

/// The lock, held until the process ends.
static HELD: OnceLock<File> = OnceLock::new();

/// Takes the window lock for `data_dir`; false if another window has it. Anything else that goes
/// wrong (a read-only folder) opens the window anyway: a second window beats none.
pub fn claim(data_dir: Option<PathBuf>) -> bool {
    let Some(dir) = data_dir else { return true };
    if create_dir(&dir).is_err() {
        return true;
    }
    let Ok(file) = File::options().create(true).truncate(false).write(true).open(dir.join(LOCK_NAME)) else { return true };
    match file.try_lock() {
        Ok(()) => {
            let _ = HELD.set(file);
            true
        }
        Err(std::fs::TryLockError::WouldBlock) => false,
        Err(std::fs::TryLockError::Error(_)) => true,
    }
}

fn create_dir(dir: &std::path::Path) -> std::io::Result<()> {
    let mut b = std::fs::DirBuilder::new();
    b.recursive(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::DirBuilderExt;
        b.mode(0o700); // as the daemon creates it
    }
    b.create(dir)
}

/// Asks the daemon to bring the open window to the front. The open window may still be starting
/// the daemon, so this tries for a few seconds. A window that's still opening misses the request,
/// but it opens in front anyway.
pub fn show_open_window(open: Option<pb::OpenTarget>) {
    allow_foreground();
    let Ok(rt) = tokio::runtime::Builder::new_current_thread().enable_all().build() else { return };
    rt.block_on(async {
        let until = Instant::now() + Duration::from_secs(10);
        while client::system().show_window(pb::ShowWindowRequest { open: open.clone() }).await.is_err() && Instant::now() < until {
            tokio::time::sleep(Duration::from_millis(250)).await;
        }
    });
}

/// Windows only lets the foreground app bring a window forward. That's this process (the user just
/// opened it), so it passes the right on before the other window asks for it.
fn allow_foreground() {
    #[cfg(windows)]
    {
        #[link(name = "user32")]
        unsafe extern "system" {
            fn AllowSetForegroundWindow(process_id: u32) -> i32;
        }
        const ASFW_ANY: u32 = u32::MAX;
        // SAFETY: a plain Win32 call with no pointers.
        unsafe {
            AllowSetForegroundWindow(ASFW_ANY);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn second_claim_fails() {
        let dir = std::env::temp_dir().join(format!("tfparser-single-{}", std::process::id()));
        assert!(claim(Some(dir.clone())));
        // Another handle on the same file, as a second window would open it.
        let other = File::options().write(true).open(dir.join(LOCK_NAME)).unwrap();
        assert!(matches!(other.try_lock(), Err(std::fs::TryLockError::WouldBlock)));
        let _ = std::fs::remove_dir_all(dir);
    }
}
