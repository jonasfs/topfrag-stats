//! Starting the background service: opening the app starts the daemon when none answers, so
//! users never start it themselves. It runs hidden and keeps running after the window closes.

use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::{Mutex, OnceLock};

/// How the daemon is started: from the command line (`--data-dir`) and the daemon's URL.
#[derive(Debug, Default)]
pub struct Launch {
    /// Passed on as `-data-dir`; the daemon's own default otherwise.
    pub data_dir: Option<PathBuf>,
    /// Passed on as `-port`; None when the URL isn't this computer, so there's nothing to start.
    pub port: Option<u16>,
    /// `--open`: a screen to open first, e.g. a clicked notification's.
    pub open: Option<crate::rpc::pb::OpenTarget>,
    /// `--background`: start the service and exit without a window. The startup entry runs this:
    /// the app has no console, so nothing flashes at sign-in, unlike starting tfparserd.
    pub background: bool,
}

pub static LAUNCH: OnceLock<Launch> = OnceLock::new();

/// The daemon this window started, until it's known to have exited.
static CHILD: Mutex<Option<Child>> = Mutex::new(None);
/// Why the daemon we started stopped; no automatic restart until the user asks (`retry`).
static STOPPED: Mutex<Option<String>> = Mutex::new(None);

/// Must match tfparserd's exitAlreadyRunning: another daemon has the data folder, so it answers soon.
const EXIT_ALREADY_RUNNING: i32 = 3;
/// Must match tfparserd's serviceLogName.
const SERVICE_LOG: &str = "TopFragStats-service.log";

/// Parses `[--data-dir DIR] [--open TARGET] [--background] [DAEMON_URL]`, returning the URL.
pub fn parse_args(args: impl Iterator<Item = String>, default_url: &str) -> (Launch, String) {
    let mut launch = Launch::default();
    let mut url = None;
    let mut args = args.peekable();
    while let Some(a) = args.next() {
        if a == "--data-dir" {
            launch.data_dir = args.next().map(PathBuf::from);
        } else if let Some(dir) = a.strip_prefix("--data-dir=") {
            launch.data_dir = Some(PathBuf::from(dir));
        } else if a == "--background" {
            launch.background = true;
        } else if a == "--open" {
            launch.open = args.next().as_deref().and_then(crate::target::parse);
        } else if let Some(t) = a.strip_prefix("--open=") {
            launch.open = crate::target::parse(t);
        } else {
            url = Some(a);
        }
    }
    let url = url.unwrap_or_else(|| default_url.to_string());
    launch.port = local_port(&url);
    (launch, url)
}

/// The port of an `http://127.0.0.1:PORT` or `http://localhost:PORT` URL.
fn local_port(url: &str) -> Option<u16> {
    let rest = url.strip_prefix("http://")?;
    let host_port = rest.split('/').next()?;
    let (host, port) = host_port.rsplit_once(':')?;
    matches!(host, "127.0.0.1" | "localhost").then_some(())?;
    port.parse().ok()
}

/// What the window should do about a daemon that doesn't answer.
#[derive(Debug, PartialEq)]
pub enum State {
    /// Ours is starting (or another one is): try again soon.
    Starting,
    /// Ours stopped: why, from its last words in the service log.
    Stopped(String),
    /// Nothing to start (a remote URL): wait for it.
    NotLocal,
}

/// Starts the daemon unless ours is still running, or it stopped and the user hasn't asked to retry.
pub fn ensure_running() -> State {
    let Some(launch) = LAUNCH.get().filter(|l| l.port.is_some()) else { return State::NotLocal };
    if let Some(why) = STOPPED.lock().expect("service").clone() {
        return State::Stopped(why);
    }
    let mut child = CHILD.lock().expect("service");
    if let Some(c) = child.as_mut() {
        match c.try_wait() {
            Ok(None) => return State::Starting,
            Ok(Some(status)) if status.code() == Some(EXIT_ALREADY_RUNNING) => {
                // The other daemon answers once it's up; keep waiting for it, don't start another.
                *child = None;
                return State::Starting;
            }
            Ok(Some(status)) => {
                *child = None;
                let why = last_words(launch).unwrap_or_else(|| format!("it exited ({status})"));
                crate::debugfile::report("starting the background service", why.clone());
                *STOPPED.lock().expect("service") = Some(why.clone());
                return State::Stopped(why);
            }
            Err(_) => *child = None,
        }
    }
    match spawn(launch) {
        Ok(c) => {
            *child = Some(c);
            State::Starting
        }
        Err(why) => {
            crate::debugfile::report("starting the background service", why.clone());
            *STOPPED.lock().expect("service") = Some(why.clone());
            State::Stopped(why)
        }
    }
}

/// `--background`: starts the service, which exits by itself if one already has the data folder.
pub fn start_only() -> Result<(), String> {
    let launch = LAUNCH.get().ok_or("not set up")?;
    if launch.port.is_none() {
        return Err("the service isn't on this computer".into());
    }
    spawn(launch).map(drop)
}

/// Allows starting the daemon again after it stopped ("Try again").
pub fn retry() {
    *STOPPED.lock().expect("service") = None;
}

fn spawn(launch: &Launch) -> Result<Child, String> {
    let exe = daemon_path().ok_or("TopFrag Stats' background service (tfparserd) wasn't found next to the app")?;
    let mut cmd = Command::new(&exe);
    cmd.arg("-background").stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::null());
    if let Some(port) = launch.port {
        cmd.arg("-port").arg(port.to_string());
    }
    if let Some(dir) = &launch.data_dir {
        cmd.arg("-data-dir").arg(absolute(dir));
    }
    detach(&mut cmd);
    crate::log_once("started the background service");
    cmd.spawn().map_err(|e| format!("couldn't start {}: {e}", exe.display()))
}

/// tfparserd in the app's own folder, where the installer puts both; `TFPARSER_DAEMON` overrides it
/// in development.
fn daemon_path() -> Option<PathBuf> {
    if cfg!(debug_assertions) {
        if let Some(p) = std::env::var_os("TFPARSER_DAEMON") {
            return Some(PathBuf::from(p));
        }
    }
    let name = if cfg!(windows) { "tfparserd.exe" } else { "tfparserd" };
    let path = std::env::current_exe().ok()?.parent()?.join(name);
    path.exists().then_some(path)
}

fn absolute(dir: &std::path::Path) -> PathBuf {
    std::path::absolute(dir).unwrap_or_else(|_| dir.to_path_buf())
}

/// Not tied to this window: no console window on Windows, and Ctrl+C in the window's terminal
/// doesn't reach it.
fn detach(cmd: &mut Command) {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NEW_PROCESS_GROUP: u32 = 0x0000_0200;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        cmd.creation_flags(CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW);
    }
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        cmd.process_group(0);
    }
}

/// The data folder the daemon uses: `--data-dir`, or its default.
pub fn data_dir() -> Option<PathBuf> {
    let launch = LAUNCH.get()?;
    launch.data_dir.as_ref().map(|d| absolute(d)).or_else(default_data_dir)
}

/// The last line the daemon wrote to its service log, without the timestamp.
fn last_words(launch: &Launch) -> Option<String> {
    let dir = launch.data_dir.as_ref().map(|d| absolute(d)).or_else(default_data_dir)?;
    let log = std::fs::read_to_string(dir.join(SERVICE_LOG)).ok()?;
    let line = log.lines().rev().find(|l| !l.trim().is_empty())?;
    Some(strip_timestamp(line).to_string())
}

/// "2026/11/17 03:02:56 message" → "message".
fn strip_timestamp(line: &str) -> &str {
    let b = line.as_bytes();
    if b.len() > 20 && b[4] == b'/' && b[7] == b'/' && b[10] == b' ' && b[13] == b':' && b[19] == b' ' {
        &line[20..]
    } else {
        line
    }
}

/// Must match the daemon's config.DataDir.
fn default_data_dir() -> Option<PathBuf> {
    if cfg!(windows) {
        if let Some(d) = std::env::var_os("LOCALAPPDATA").filter(|d| !d.is_empty()) {
            return Some(current_or_old(PathBuf::from(d), "TopFrag Stats", "TFParser"));
        }
    }
    if let Some(d) = std::env::var_os("XDG_DATA_HOME").filter(|d| !d.is_empty()) {
        return Some(current_or_old(PathBuf::from(d), "topfrag-stats", "tfparser"));
    }
    Some(current_or_old(PathBuf::from(std::env::var_os("HOME")?).join(".local").join("share"), "topfrag-stats", "tfparser"))
}

/// parent/name, or parent/old when that folder exists and the new one has no library.
fn current_or_old(parent: PathBuf, name: &str, old: &str) -> PathBuf {
    let (dir, old) = (parent.join(name), parent.join(old));
    if !dir.join("tfparser.db").exists() && old.is_dir() { old } else { dir }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn args() {
        let (l, url) = parse_args(["--data-dir".into(), "x".into()].into_iter(), "http://127.0.0.1:47610");
        assert_eq!((l.data_dir, l.port, url.as_str()), (Some("x".into()), Some(47610), "http://127.0.0.1:47610"));
        let (l, _) = parse_args(["http://localhost:47699/".into()].into_iter(), "");
        assert_eq!((l.data_dir, l.port), (None, Some(47699)));
        let (l, _) = parse_args(["http://192.168.1.5:47610".into()].into_iter(), "");
        assert_eq!(l.port, None);
        let (l, _) = parse_args(["--background".into(), "--data-dir".into(), "d".into()].into_iter(), "http://127.0.0.1:47610");
        assert!(l.background && l.data_dir.is_some());
    }

    #[test]
    fn timestamp() {
        assert_eq!(strip_timestamp("2026/11/17 03:02:56 port in use: x"), "port in use: x");
        assert_eq!(strip_timestamp("panic: boom"), "panic: boom");
    }
}
