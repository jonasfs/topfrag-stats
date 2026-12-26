//! TopFrag Stats' native UI, an RPC client of the daemon.
//!
//!     tfparser-ui [--data-dir DIR] [--open SCREEN] [DAEMON_URL]    (default http://127.0.0.1:47610)
//!
//! `--open` opens a screen first (see target.rs), or in the window already open.
//!
//! It starts the background service when none answers, passing `--data-dir` on, and opens
//! on the setup wizard until "Viewing as" is set.

// No console window next to the app on Windows (release builds; debug builds keep it for logs).
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod activity;
mod avatars;
mod icons;
mod mapicons;
mod calendar;
mod client;
mod compare;
mod debugfile;
mod dropdown;
mod format;
mod fundamentals;
mod matchview;
mod movement;
mod modebadge;
mod nav;
mod picker;
mod profile;
mod rankicons;
mod ratingline;
mod summary;
mod round;
mod settings;
mod rpc;
mod service;
mod single;
mod status;
mod style;
mod target;
mod weaponicons;
mod weapons;
mod wizard;

use std::time::Duration;

use iced::futures::{SinkExt, StreamExt};
use iced::widget::{column, container, text};
use iced::{Element, Length, Subscription, Task, Theme};

use rpc::pb;

/// When the UI started, for the startup times it logs.
pub static STARTED: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();

/// Logs how long after start something happened, once per label.
pub fn log_once(label: &'static str) {
    static SEEN: std::sync::Mutex<Vec<&str>> = std::sync::Mutex::new(Vec::new());
    let mut seen = SEEN.lock().expect("log");
    if !seen.contains(&label) {
        seen.push(label);
        let ms = STARTED.get().map(|t| t.elapsed().as_millis()).unwrap_or(0);
        eprintln!("tfparser-ui: {label} {ms} ms after start");
    }
}

pub fn main() -> iced::Result {
    STARTED.get_or_init(std::time::Instant::now);
    debugfile::install_panic_hook();
    let (launch, url) = service::parse_args(std::env::args().skip(1), "http://127.0.0.1:47610");
    let (background, open) = (launch.background, launch.open.clone());
    service::LAUNCH.set(launch).expect("set once");
    if background {
        if let Err(why) = service::start_only() {
            debugfile::write_crash_file(&format!("tfparser-ui {}: starting the background service at sign-in: {why}\n", env!("CARGO_PKG_VERSION")));
        }
        return Ok(());
    }
    client::URL.set(url).expect("set once");
    if !single::claim(service::data_dir()) {
        single::show_open_window(open);
        return Ok(());
    }

    iced::application(App::new, App::update, App::view)
        .title("TopFrag Stats")
        .theme(App::theme)
        .subscription(App::subscription)
        .font(include_bytes!("../assets/fonts/Inter.ttf").as_slice())
        .font(include_bytes!("../assets/fonts/BarlowCondensed-SemiBold.ttf").as_slice())
        .font(include_bytes!("../assets/fonts/BarlowCondensed-ExtraBoldItalic.ttf").as_slice())
        .default_font(style::INTER)
        // First: window() replaces the window settings the calls after it change.
        .window(iced::window::Settings {
            icon: iced::window::icon::from_file_data(include_bytes!("../assets/icon/tfparser-256.png"), None).ok(),
            // Maximized: the layouts are made for a 1080p screen first; the
            // size below is the window's when restored. Not with a size for screenshots.
            maximized: dev::width().is_none() && dev::height().is_none(),
            ..Default::default()
        })
        .exit_on_close_request(false)
        .window_size((dev::width().unwrap_or(1000.0), dev::height().unwrap_or(760.0)))
        .run()
}

struct App {
    screen: Screen,
    /// The first close was explained: later closes just close the window.
    close_explained: bool,
    /// The first-close message is showing.
    closing: bool,
}

enum Screen {
    /// Waiting for the daemon; the error once a try failed, and whether "Try again" is offered (the
    /// service we started stopped).
    Connecting(Option<String>, bool),
    Wizard(wizard::Wizard),
    /// Set up: the main window and the screens it leads to.
    Main(nav::Nav),
}

#[derive(Debug, Clone)]
enum Message {
    Settings(client::Result<pb::Settings>),
    /// Where the debug file is, from the daemon's status.
    DebugFile(Option<String>),
    Retry,
    /// "Try again" after the background service stopped.
    StartAgain,
    Wizard(wizard::Msg),
    Nav(nav::Msg),
    Event(pb::WatchEventsResponse),
    /// The window's close button: closes, after explaining once that TopFrag Stats keeps running.
    CloseRequested,
    /// The first-close message's buttons.
    CloseWindow,
    QuitAll,
    CancelClose,
    /// Development only: save a screenshot (TFPARSER_UI_SCREENSHOT) and quit.
    Screenshot(iced::window::Screenshot),
}

impl App {
    fn new() -> (Self, Task<Message>) {
        (App { screen: Screen::Connecting(None, false), close_explained: false, closing: false }, Task::batch([load_settings(), dev::screenshot_later()]))
    }

    fn update(&mut self, message: Message) -> Task<Message> {
        match message {
            Message::DebugFile(p) => {
                debugfile::set_path(&p.unwrap_or_default());
                Task::none()
            }
            Message::Settings(Ok(s)) => {
                log_once("connected to the daemon");
                let debug_file = Task::perform(
                    async { client::system().get_status(pb::GetStatusRequest {}).await.ok().map(|r| r.into_inner().debug_file) },
                    Message::DebugFile,
                );
                self.close_explained = s.close_explained;
                summary::set_folded(s.profile_summary_collapsed);
                if !matches!(self.screen, Screen::Connecting(..)) {
                    return debug_file;
                }
                let debug_file = Task::batch([debug_file, dev::close()]);
                if let Some(step) = dev::step() {
                    let (w, task) = wizard::Wizard::at(step, s.viewing_as_steam_id);
                    self.screen = Screen::Wizard(w);
                    return Task::batch([debug_file, task.map(Message::Wizard)]);
                }
                if s.viewing_as_steam_id != 0 {
                    return Task::batch([debug_file, self.go_home(s.viewing_as_steam_id)]);
                }
                self.screen = Screen::Wizard(wizard::Wizard::new());
                debug_file
            }
            Message::Settings(Err(e)) => {
                // Started by us and coming up: ask again soon, so the window opens quickly.
                let mut soon = false;
                self.screen = if !e.unreachable() {
                    Screen::Connecting(Some(format!("TopFrag Stats' background service answered with an error ({e}).")), false)
                } else {
                    match service::ensure_running() {
                        service::State::Starting => {
                            soon = true;
                            Screen::Connecting(Some("Starting TopFrag Stats' background service…".into()), false)
                        }
                        service::State::Stopped(why) => {
                            Screen::Connecting(Some(format!("Its background service stopped: {why}.")), true)
                        }
                        service::State::NotLocal => Screen::Connecting(Some("TopFrag Stats' background service isn't answering.".into()), false),
                    }
                };
                let wait = if soon { Duration::from_millis(200) } else { Duration::from_secs(2) };
                Task::perform(tokio::time::sleep(wait), |_| Message::Retry)
            }
            Message::Retry => load_settings(),
            Message::StartAgain => {
                service::retry();
                self.screen = Screen::Connecting(Some("Starting TopFrag Stats' background service…".into()), false);
                load_settings()
            }
            Message::Wizard(m) => {
                let Screen::Wizard(w) = &mut self.screen else { return Task::none() };
                let (task, outcome) = w.update(m);
                if let Some(wizard::Outcome::Finished(id)) = outcome {
                    return Task::batch([task.map(Message::Wizard), self.go_home(id)]);
                }
                task.map(Message::Wizard)
            }
            Message::Screenshot(shot) => dev::save(shot),
            Message::CloseRequested => {
                // Nothing runs in the background to explain until the service answers.
                if self.close_explained || matches!(self.screen, Screen::Connecting(..)) {
                    return iced::exit();
                }
                self.closing = true;
                Task::none()
            }
            Message::CancelClose => {
                self.closing = false;
                Task::none()
            }
            Message::CloseWindow => explained_then(async {}),
            Message::QuitAll => explained_then(async {
                // The daemon answers before shutting down.
                let _ = client::system().shutdown(pb::ShutdownRequest {}).await;
            }),
            Message::Nav(m) => {
                let Screen::Main(n) = &mut self.screen else { return Task::none() };
                let (task, outcome) = n.update(m);
                match outcome {
                    None => task.map(Message::Nav),
                    Some(nav::Outcome::ViewingAs(0)) => {
                        self.screen = Screen::Wizard(wizard::Wizard::new());
                        Task::none()
                    }
                    Some(nav::Outcome::ViewingAs(id)) => self.go_home(id),
                    Some(nav::Outcome::Quit) => Task::batch([task.map(Message::Nav).discard(), iced::exit()]),
                }
            }
            Message::Event(pb::WatchEventsResponse { event: Some(pb::watch_events_response::Event::ShowWindow(show)), .. }) => {
                log_once("brought to the front by a second launch");
                let front = iced::window::latest().and_then(|id| Task::batch([iced::window::minimize(id, false), iced::window::gain_focus(id)]));
                // A screen to open (a clicked notification), once set up; the wizard stays as is.
                let open = match (&mut self.screen, &show.open) {
                    (Screen::Main(n), Some(t)) => n.open(t).map(Message::Nav),
                    _ => Task::none(),
                };
                Task::batch([front, open])
            }
            // Quit elsewhere (the tray, another window): close too, rather than start the service again.
            Message::Event(pb::WatchEventsResponse { event: Some(pb::watch_events_response::Event::Quitting(_)), .. }) => {
                log_once("TopFrag Stats is quitting");
                iced::exit()
            }
            Message::Event(ev) => match &mut self.screen {
                Screen::Wizard(w) => w.event(&ev).map(Message::Wizard),
                Screen::Main(n) => {
                    if matches!(ev.event, Some(pb::watch_events_response::Event::PlayerChanged(_))) {
                        avatars::forget_missing();
                    }
                    n.event(&ev).map(Message::Nav)
                }
                _ => Task::none(),
            },
        }
    }

    fn go_home(&mut self, me: u64) -> Task<Message> {
        let (mut n, mut task) = nav::Nav::new(me);
        // `--open`, once: the first Home after start opens that screen on top.
        static OPENED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);
        if let Some(t) = service::LAUNCH.get().and_then(|l| l.open.as_ref())
            && !OPENED.swap(true, std::sync::atomic::Ordering::Relaxed)
        {
            task = Task::batch([task, n.open(t)]);
        }
        self.screen = Screen::Main(n);
        task.map(Message::Nav)
    }

    fn view(&self) -> Element<'_, Message> {
        let screen = match &self.screen {
            Screen::Connecting(err, offer_retry) => centered({
                let title = if *offer_retry { "TopFrag Stats couldn't start" } else { "Connecting to TopFrag Stats…" };
                let mut c = column![
                    text(title).font(style::BARLOW).size(28),
                    text(err.as_deref().unwrap_or("")).color(style::MUTED).center().width(Length::Fixed(560.0)),
                ]
                .spacing(8)
                .align_x(iced::Alignment::Center);
                if *offer_retry {
                    c = c.push(
                        iced::widget::button(text("Try again")).on_press(Message::StartAgain).padding([8, 14]).style(style::primary),
                    );
                }
                c.into()
            }),
            Screen::Wizard(w) => w.view().map(Message::Wizard),
            Screen::Main(n) => n.view().map(Message::Nav),
        };
        if self.closing {
            return iced::widget::stack![screen, close_message()].into();
        }
        screen
    }

    fn subscription(&self) -> Subscription<Message> {
        let close = iced::window::close_requests().map(|_| Message::CloseRequested);
        match &self.screen {
            Screen::Wizard(_) => Subscription::batch([close, Subscription::run(watch_events)]),
            Screen::Main(_) => Subscription::batch([
                close,
                Subscription::run(watch_events),
                back_forward(),
                iced::window::resize_events().map(|_| Message::Nav(nav::Msg::Resized)),
            ]),
            Screen::Connecting(..) => close,
        }
    }

    fn theme(&self) -> Theme {
        style::theme()
    }
}

/// Remembers that the first close was explained, does `then`, and closes the window.
fn explained_then(then: impl std::future::Future<Output = ()> + Send + 'static) -> Task<Message> {
    Task::future(async move {
        let s = pb::Settings { close_explained: true, ..Default::default() };
        let _ = wizard::folders::update_settings(s, "close_explained").await;
        then.await;
    })
    .discard()
    .chain(iced::exit())
}

/// The first close's message, over the dimmed window.
fn close_message<'a>() -> Element<'a, Message> {
    use iced::widget::{button, opaque, row};
    let card = container(
        column![
            text("TopFrag Stats keeps running").font(style::BARLOW).size(28),
            text("Closing the window doesn't stop TopFrag Stats. It keeps parsing new demos and downloading your matches in the background, so they're ready when you open it again.")
                .color(style::MUTED),
            text(if cfg!(windows) {
                // The tray icon is Windows only for now.
                "To stop it completely, right-click TopFrag Stats' icon next to the clock and choose Quit TopFrag Stats, or use Quit TopFrag Stats below."
            } else {
                "To stop it completely, use Settings → Background → Quit, or Quit TopFrag Stats below."
            })
            .color(style::MUTED),
            row![
                button(text("Close window")).on_press(Message::CloseWindow).padding([8, 14]).style(style::primary),
                button(text("Quit TopFrag Stats")).on_press(Message::QuitAll).padding([8, 14]).style(style::secondary),
                iced::widget::space::horizontal(),
                button(text("Cancel")).on_press(Message::CancelClose).padding([8, 14]).style(style::secondary),
            ]
            .spacing(8),
        ]
        .spacing(12),
    )
    .padding(24)
    .max_width(520)
    .style(style::card);
    opaque(
        container(card)
            .center(Length::Fill)
            .style(|_: &Theme| container::Style::default().background(iced::Color { a: 0.7, ..style::BACKGROUND })),
    )
}

fn centered(content: Element<'_, Message>) -> Element<'_, Message> {
    container(content)
        .width(Length::Fill)
        .height(Length::Fill)
        .center(Length::Fill)
        .style(style::page)
        .into()
}

fn load_settings() -> Task<Message> {
    Task::perform(
        async {
            let r = client::system().get_settings(pb::GetSettingsRequest {}).await?;
            Ok(r.into_inner().settings.unwrap_or_default())
        },
        Message::Settings,
    )
}

/// Back and forward with the mouse's side buttons and Alt+← / Alt+→.
fn back_forward() -> Subscription<Message> {
    use iced::keyboard::{Key, key::Named};
    use iced::{Event, keyboard, mouse};
    iced::event::listen_with(|event, _status, _window| match event {
        Event::Mouse(mouse::Event::ButtonPressed(mouse::Button::Back)) => Some(Message::Nav(nav::Msg::Back)),
        Event::Mouse(mouse::Event::ButtonPressed(mouse::Button::Forward)) => Some(Message::Nav(nav::Msg::Forward)),
        Event::Keyboard(keyboard::Event::KeyPressed { key: Key::Named(Named::ArrowLeft), modifiers, .. }) if modifiers.alt() => {
            Some(Message::Nav(nav::Msg::Back))
        }
        Event::Keyboard(keyboard::Event::KeyPressed { key: Key::Named(Named::ArrowRight), modifiers, .. }) if modifiers.alt() => {
            Some(Message::Nav(nav::Msg::Forward))
        }
        _ => None,
    })
}

/// The daemon's event stream, reopened whenever it drops (e.g. the daemon restarted).
fn watch_events() -> impl iced::futures::Stream<Item = Message> {
    iced::stream::channel(64, async |mut out: iced::futures::channel::mpsc::Sender<Message>| {
        loop {
            if let Ok(r) = client::system().watch_events(pb::WatchEventsRequest {}).await {
                let mut stream = r.into_inner();
                while let Some(Ok(ev)) = stream.next().await {
                    if out.send(Message::Event(ev)).await.is_err() {
                        return;
                    }
                }
            }
            tokio::time::sleep(Duration::from_secs(2)).await;
        }
    })
}

/// Development hooks, only in debug builds: open the wizard at a step, and save a screenshot of
/// the window a few seconds after start (raw RGBA with a "W H" header line), then quit.
mod dev {
    use super::Message;
    use iced::Task;

    /// Development only: a taller window for full-page screenshots (TFPARSER_UI_HEIGHT).
    pub fn height() -> Option<f32> {
        if !cfg!(debug_assertions) {
            return None;
        }
        std::env::var("TFPARSER_UI_HEIGHT").ok()?.parse().ok()
    }

    /// Development only: a window of another width, to check layouts at common screen sizes
    /// (TFPARSER_UI_WIDTH).
    pub fn width() -> Option<f32> {
        if !cfg!(debug_assertions) {
            return None;
        }
        std::env::var("TFPARSER_UI_WIDTH").ok()?.parse().ok()
    }

    /// Development only: press the window's close button 1 s after connecting (TFPARSER_UI_CLOSE=ask),
    /// then "Close window" or "Quit TopFrag Stats" in the first-close message (=close, =quit).
    pub fn close() -> Task<Message> {
        let Some(how) = std::env::var("TFPARSER_UI_CLOSE").ok().filter(|_| cfg!(debug_assertions)) else { return Task::none() };
        let then = match how.as_str() {
            "close" => Some(Message::CloseWindow),
            "quit" => Some(Message::QuitAll),
            _ => None,
        };
        let wait = || async { tokio::time::sleep(std::time::Duration::from_secs(1)).await };
        Task::perform(wait(), |_| Message::CloseRequested).chain(match then {
            Some(m) => Task::perform(wait(), move |_| m.clone()),
            None => Task::none(),
        })
    }

    pub fn step() -> Option<usize> {
        if !cfg!(debug_assertions) {
            return None;
        }
        std::env::var("TFPARSER_UI_STEP").ok()?.parse().ok()
    }

    pub fn screenshot_later() -> Task<Message> {
        if !cfg!(debug_assertions) || std::env::var_os("TFPARSER_UI_SCREENSHOT").is_none() {
            return Task::none();
        }
        let secs = std::env::var("TFPARSER_UI_SCREENSHOT_AFTER").ok().and_then(|s| s.parse().ok()).unwrap_or(4);
        Task::perform(tokio::time::sleep(std::time::Duration::from_secs(secs)), |_| ())
            .then(|_| iced::window::latest())
            .then(|id| id.map(iced::window::screenshot).unwrap_or_else(Task::none))
            .map(Message::Screenshot)
    }

    pub fn save(shot: iced::window::Screenshot) -> Task<Message> {
        if let Some(path) = std::env::var_os("TFPARSER_UI_SCREENSHOT") {
            let mut data = format!("{} {}\n", shot.size.width, shot.size.height).into_bytes();
            data.extend_from_slice(&shot.rgba);
            let _ = std::fs::write(path, data);
        }
        iced::exit()
    }
}
