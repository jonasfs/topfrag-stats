//! TopFrag Stats' tray icon: a small RPC client of the daemon, started by the daemon when it runs
//! in the background. Its menu shows the status and offers Open, Pause background work and Quit.
//! It also shows the daemon's notifications: a new ban, stats ready. Clicking one opens the
//! window on its screen.
//! It leaves as soon as the daemon quits (its own Quit, the window's, or the daemon's Quitting
//! event), and by itself when the daemon stops answering, so its icon never outlives the daemon.
//!
//! Usage: tfparser-tray [--data-dir DIR] DAEMON_URL. Windows only for now.

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

#[cfg(windows)]
#[path = "../rpc.rs"]
mod rpc;

#[cfg(windows)]
#[path = "../activity.rs"]
mod activity;

#[cfg(windows)]
#[path = "../target.rs"]
mod target;

#[cfg(not(windows))]
fn main() {
    eprintln!("The tray icon is only available on Windows for now.");
}

#[cfg(windows)]
fn main() {
    windows::run();
}

/// The tray's state from the daemon's status, as the window's status indicator words it.
#[derive(Clone, Debug, PartialEq)]
#[cfg_attr(not(windows), allow(dead_code))]
struct State {
    /// "Up to date", "Downloading demo… 45%", "Parsing 3 demos…", "Paused until 15:00".
    label: String,
    paused: bool,
    /// "Last checked 23:10", added to the tooltip.
    checked: Option<String>,
}

#[cfg(windows)]
mod windows {
    use std::path::PathBuf;
    use std::process::Command;
    use std::sync::atomic::{AtomicBool, Ordering};
    use std::sync::{Arc, Mutex};
    use std::time::Duration;

    use tonic::transport::{Channel, Endpoint};
    use tray_icon::menu::{Menu, MenuEvent, MenuId, MenuItem, PredefinedMenuItem, Submenu};
    use tray_icon::{Icon, MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
    use windows_sys::Win32::System::Threading::GetCurrentThreadId;
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        AllowSetForegroundWindow, DispatchMessageW, GetMessageW, GetSystemMetrics, MSG, PostThreadMessageW, SM_CXSMICON, TranslateMessage, WM_APP,
    };

    use super::State;
    use crate::rpc::pb;
    use pb::library_service_client::LibraryServiceClient;
    use pb::system_service_client::SystemServiceClient;

    /// One tray per data folder, as one window (ui/src/single.rs).
    const LOCK_NAME: &str = "TopFragStats-tray.lock";
    /// How often the status is asked for, and how many failed asks in a row mean the daemon is gone.
    const POLL: Duration = Duration::from_secs(2);
    const GONE_AFTER: u32 = 3;
    /// Posted to the main thread when the state changed.
    const WM_STATE: u32 = WM_APP + 1;

    struct Args {
        data_dir: Option<PathBuf>,
        url: String,
    }

    fn args() -> Args {
        let mut out = Args { data_dir: None, url: "http://127.0.0.1:47610".into() };
        let mut it = std::env::args().skip(1);
        while let Some(a) = it.next() {
            if a == "--data-dir" {
                out.data_dir = it.next().map(PathBuf::from);
            } else {
                out.url = a;
            }
        }
        out
    }

    pub fn run() {
        let args = args();
        // One tray per data folder: a second one (the daemon restarted quickly) just leaves.
        let Some(_lock) = claim(args.data_dir.as_ref()) else { return };
        register_sender();
        let Ok(rt) = tokio::runtime::Builder::new_multi_thread().worker_threads(1).enable_all().build() else { return };
        let handle = rt.handle().clone();
        let Ok(endpoint) = Endpoint::from_shared(args.url.clone()) else { return };
        let channel = {
            let _in_runtime = rt.enter(); // a lazy channel needs the runtime it'll run on
            endpoint.connect_lazy()
        };

        let status = MenuItem::new("Starting…", false, None);
        let open = MenuItem::new("Open TopFrag Stats", true, None);
        let pause = Submenu::new("Pause background work", true);
        let pause_1h = MenuItem::new("For 1 hour", true, None);
        let pause_4h = MenuItem::new("For 4 hours", true, None);
        let pause_forever = MenuItem::new("Until I resume", true, None);
        let _ = pause.append_items(&[&pause_1h, &pause_4h, &pause_forever]);
        let resume = MenuItem::new("Resume background work", false, None);
        let quit = MenuItem::new("Quit TopFrag Stats", true, None);
        let menu = Menu::new();
        let _ = menu.append_items(&[
            &status,
            &PredefinedMenuItem::separator(),
            &open,
            &pause,
            &resume,
            &PredefinedMenuItem::separator(),
            &quit,
        ]);
        let Ok(tray) = TrayIconBuilder::new()
            .with_menu(Box::new(menu))
            .with_menu_on_left_click(false) // a left click opens the window
            .with_tooltip("TopFrag Stats")
            .with_icon(icon())
            .build()
        else {
            return;
        };

        // Menu clicks and icon clicks come on this thread; the calls run on the runtime.
        let ids = Ids {
            open: open.id().clone(),
            pause_1h: pause_1h.id().clone(),
            pause_4h: pause_4h.id().clone(),
            pause_forever: pause_forever.id().clone(),
            resume: resume.id().clone(),
            quit: quit.id().clone(),
        };
        // The status, polled; the main thread applies it when told. None: the daemon is gone.
        let shared: Arc<Mutex<Option<State>>> = Arc::default();
        // SAFETY: a plain Win32 call.
        let main_thread = unsafe { GetCurrentThreadId() };
        let tell = Tell { shared: shared.clone(), leaving: Arc::default(), main_thread };

        let (h, ch, t) = (handle.clone(), channel.clone(), tell.clone());
        MenuEvent::set_event_handler(Some(move |e: MenuEvent| on_menu(&e.id, &ids, &h, &ch, &t)));
        TrayIconEvent::set_event_handler(Some(move |e: TrayIconEvent| {
            if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, .. } = e {
                open_window(None);
            }
        }));

        handle.spawn(watch(channel.clone(), tell.clone()));
        handle.spawn(poll(channel, tell));

        let mut shown: Option<State> = None;
        let mut msg: MSG = unsafe { std::mem::zeroed() };
        // SAFETY: the standard Win32 message loop on this thread, which owns the tray icon.
        while unsafe { GetMessageW(&mut msg, std::ptr::null_mut(), 0, 0) } > 0 {
            if msg.message == WM_STATE {
                let state = shared.lock().expect("tray state").clone();
                match state {
                    None => break, // the daemon is gone
                    Some(s) if shown.as_ref() != Some(&s) => {
                        status.set_text(&s.label);
                        let checked = s.checked.as_ref().map(|c| format!("\n{c}")).unwrap_or_default();
                        let _ = tray.set_tooltip(Some(format!("TopFrag Stats: {}{checked}", s.label)));
                        pause.set_enabled(!s.paused);
                        resume.set_enabled(s.paused);
                        shown = Some(s);
                    }
                    Some(_) => {}
                }
                continue;
            }
            unsafe {
                TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
        drop(tray); // removes the icon
        rt.shutdown_background();
    }

    struct Ids {
        open: MenuId,
        pause_1h: MenuId,
        pause_4h: MenuId,
        pause_forever: MenuId,
        resume: MenuId,
        quit: MenuId,
    }

    /// Hands the main thread a new state; None makes the tray leave, and stays: a status answer
    /// arriving after it doesn't bring the tray back.
    #[derive(Clone)]
    struct Tell {
        shared: Arc<Mutex<Option<State>>>,
        leaving: Arc<AtomicBool>,
        main_thread: u32,
    }

    impl Tell {
        fn send(&self, state: Option<State>) {
            let mut shared = self.shared.lock().expect("tray state");
            if state.is_none() {
                self.leaving.store(true, Ordering::Relaxed);
            }
            *shared = if self.leaving.load(Ordering::Relaxed) { None } else { state };
            drop(shared);
            // SAFETY: a plain Win32 call; the main thread's queue exists (it created the icon).
            unsafe {
                PostThreadMessageW(self.main_thread, WM_STATE, 0, 0);
            }
        }
    }

    fn on_menu(id: &MenuId, ids: &Ids, rt: &tokio::runtime::Handle, channel: &Channel, tell: &Tell) {
        let system = SystemServiceClient::new(channel.clone());
        let pause = |hours: Option<i64>| {
            let mut system = system.clone();
            rt.spawn(async move {
                let resume_at = hours.map(|h| prost_types::Timestamp { seconds: chrono::Utc::now().timestamp() + h * 3600, nanos: 0 });
                let _ = system.pause_background_work(pb::PauseBackgroundWorkRequest { resume_at }).await;
            });
        };
        if *id == ids.open {
            open_window(None);
        } else if *id == ids.pause_1h {
            pause(Some(1));
        } else if *id == ids.pause_4h {
            pause(Some(4));
        } else if *id == ids.pause_forever {
            pause(None);
        } else if *id == ids.resume {
            let mut system = system.clone();
            rt.spawn(async move {
                let _ = system.resume_background_work(pb::ResumeBackgroundWorkRequest {}).await;
            });
        } else if *id == ids.quit {
            // The tray leaves as soon as the daemon has agreed to stop; if it didn't answer, the
            // poll finds out whether it's gone.
            let (mut system, tell) = (system.clone(), tell.clone());
            rt.spawn(async move {
                if system.shutdown(pb::ShutdownRequest {}).await.is_ok() {
                    tell.send(None);
                }
            });
        }
    }

    /// Opens the window (tfparser-ui next to the tray), or brings the open one to the front: the
    /// window itself makes sure there's only one. `open` is a screen to show (`--open`).
    fn open_window(open: Option<String>) {
        let a = args();
        let Some(exe) = std::env::current_exe().ok().and_then(|p| p.parent().map(|d| d.join("tfparser-ui.exe"))) else { return };
        // The user just clicked the tray, so this process may bring a window forward: pass that on.
        // SAFETY: a plain Win32 call.
        unsafe {
            AllowSetForegroundWindow(u32::MAX);
        }
        let mut cmd = Command::new(exe);
        if let Some(dir) = &a.data_dir {
            cmd.arg("--data-dir").arg(dir);
        }
        if let Some(open) = open {
            cmd.arg("--open").arg(open);
        }
        let _ = cmd.arg(&a.url).spawn();
    }

    /// The name notifications come from: Windows shows them as from "TopFrag Stats" once it's
    /// registered for this user (`register_sender`).
    const APP_ID: &str = "TopFragStats";

    /// Registers APP_ID under the user's AppUserModelId key, which lets an app that isn't installed
    /// from the Store show notifications under its own name. Done at every start: it's one key.
    fn register_sender() {
        use windows_sys::Win32::System::Registry::{HKEY_CURRENT_USER, REG_SZ, RegSetKeyValueW};
        let wide = |s: &str| s.encode_utf16().chain([0]).collect::<Vec<u16>>();
        let key = wide(&format!("Software\\Classes\\AppUserModelId\\{APP_ID}"));
        let (name, value) = (wide("DisplayName"), wide("TopFrag Stats"));
        // SAFETY: NUL-terminated UTF-16 strings that outlive the call; the size is in bytes.
        unsafe {
            RegSetKeyValueW(HKEY_CURRENT_USER, key.as_ptr(), name.as_ptr(), REG_SZ, value.as_ptr().cast(), (value.len() * 2) as u32);
        }
    }

    /// Shows a notification; clicking it opens the window on its screen.
    fn show(n: &pb::Notification) {
        use tauri_winrt_notification::Toast;
        let open = n.target.as_ref().and_then(|t| {
            use pb::notification::Target as N;
            use pb::open_target::Target as O;
            let target = match t {
                N::MatchId(id) => O::MatchId(id.clone()),
                N::SteamId(id) => O::SteamId(*id),
                N::SettingsSection(s) => O::SettingsSection(*s),
            };
            super::target::to_arg(&pb::OpenTarget { target: Some(target) })
        });
        let _ = Toast::new(APP_ID)
            .title(&n.title)
            .text1(&n.body)
            .on_activated(move |_| {
                open_window(open.clone());
                Ok(())
            })
            .show();
    }

    /// Listens for the daemon's notifications to show, and its Quitting event (Quit in the window)
    /// to leave right away.
    async fn watch(channel: Channel, tell: Tell) {
        use pb::watch_events_response::Event;
        let mut system = SystemServiceClient::new(channel);
        loop {
            if let Ok(r) = system.watch_events(pb::WatchEventsRequest {}).await {
                let mut stream = r.into_inner();
                while let Ok(Some(ev)) = stream.message().await {
                    match ev.event {
                        Some(Event::Quitting(_)) => {
                            tell.send(None);
                            return;
                        }
                        Some(Event::Notification(n)) => {
                            let _ = tokio::task::spawn_blocking(move || show(&n));
                        }
                        _ => {}
                    }
                }
            }
            tokio::time::sleep(POLL).await;
        }
    }

    /// Asks for the status every few seconds and tells the main thread when it changed; None
    /// once the daemon stopped answering (it stopped without saying so).
    async fn poll(channel: Channel, tell: Tell) {
        let mut system = SystemServiceClient::new(channel.clone());
        let mut library = LibraryServiceClient::new(channel);
        let mut misses = 0;
        loop {
            let status = system.get_status(pb::GetStatusRequest {}).await;
            let lib = library.get_library_status(pb::GetLibraryStatusRequest::default()).await;
            let state = match (status, lib) {
                (Ok(s), Ok(l)) => {
                    misses = 0;
                    Some(super::state(&s.into_inner(), l.into_inner().queued))
                }
                _ => {
                    misses += 1;
                    if misses < GONE_AFTER {
                        tokio::time::sleep(POLL).await;
                        continue;
                    }
                    None
                }
            };
            let gone = state.is_none();
            tell.send(state);
            if gone {
                return;
            }
            tokio::time::sleep(POLL).await;
        }
    }

    /// Takes the tray lock in the data folder; None if another tray has it. Without a data folder,
    /// or when the lock file can't be made, the tray runs anyway: a tray beats none.
    fn claim(dir: Option<&PathBuf>) -> Option<Option<std::fs::File>> {
        let Some(dir) = dir else { return Some(None) };
        let Ok(file) = std::fs::File::options().create(true).truncate(false).write(true).open(dir.join(LOCK_NAME)) else { return Some(None) };
        match file.try_lock() {
            Ok(()) => Some(Some(file)),
            Err(std::fs::TryLockError::WouldBlock) => None,
            Err(std::fs::TryLockError::Error(_)) => Some(None),
        }
    }

    /// TopFrag Stats' icon, from the program's own resources (build.rs) at the tray's size.
    fn icon() -> Icon {
        // SAFETY: GetSystemMetrics only reads system settings.
        let side = unsafe { GetSystemMetrics(SM_CXSMICON) }.max(16) as u32;
        Icon::from_resource(1, Some((side, side))).expect("build.rs embeds the icon as resource 1")
    }
}

/// The tray's wording of the daemon's status, as the window's indicator, most important first.
#[cfg(windows)]
fn state(s: &rpc::pb::GetStatusResponse, queued: i32) -> State {
    use rpc::pb;
    if s.background_paused {
        let until = s
            .paused_until
            .as_ref()
            .and_then(|t| chrono::DateTime::<chrono::Utc>::from_timestamp(t.seconds, 0))
            .map(|t| format!(" until {}", t.with_timezone(&chrono::Local).format("%H:%M")))
            .unwrap_or_default();
        return State { label: format!("Paused{until}"), paused: true, checked: None };
    }
    let label = if s.game.as_ref().is_some_and(|g| g.parse_pause() == pb::ParsePause::LiveMatch) {
        "Paused during your match".to_string()
    } else if let Some(activity) = activity::downloads(s.downloads.as_ref()) {
        activity
    } else if queued > 0 {
        format!("Parsing {queued} demos…")
    } else if let Some(reading) = activity::history(s.steam_history.as_ref()) {
        reading
    } else if let Some(update) = activity::update(s.update.as_ref()) {
        update
    } else {
        "Up to date".to_string()
    };
    State { label, paused: false, checked: activity::last_checked(s.downloads.as_ref()) }
}
