//! The first-run setup wizard. First what the app needs, which is all on this PC: the demo folders
//! and "Who are you?". After those it works, and the last step offers the extras: the Steam API key,
//! automatic downloads and the rest. Every Steam screen says what it's for and what to know first.

pub mod apikey;
pub mod downloads;
mod extras;
pub mod folders;
pub mod welcome;
mod whoami;

use iced::widget::{button, column, container, row, scrollable, space, text};
use iced::{Alignment, Element, Length, Task};

use crate::icons::{self, Icon};
use crate::rpc::pb;
use crate::style;

use extras::Extra;

pub use whoami::WhoAmI;

const STEPS: [&str; 4] = ["Welcome", "Your demos", "Who are you", "Extras"];

/// What a step says when it's done with.
#[derive(Debug, Clone, Copy)]
pub enum Done {
    Next,
    Back,
    /// A backup was restored and the daemon is back.
    Restored,
    /// The user picked themselves.
    Me(u64),
    /// An extra's own screens.
    SetUp(Extra),
}

#[derive(Debug, Clone)]
pub enum Msg {
    Welcome(welcome::Msg),
    Folders(folders::Msg),
    ApiKey(apikey::Msg),
    Downloads(downloads::Msg),
    WhoAmI(whoami::Msg),
    Extras(extras::Msg),
    /// "Viewing as" in the settings: a restored backup's.
    ViewingAs(Option<u64>),
}

enum Step {
    Welcome(welcome::Welcome),
    Folders(folders::Folders),
    ApiKey(apikey::ApiKey),
    Downloads(downloads::Downloads),
    WhoAmI(WhoAmI),
    Extras(extras::Extras),
}

/// The quick scan's and the import's progress, from WatchEvents.
#[derive(Default)]
pub struct Progress {
    quick_scan: Option<(i32, i32, bool)>,
    import: Option<(i32, i32, bool)>,
}

impl Progress {
    pub fn line(&self) -> Option<String> {
        match (self.quick_scan, self.import) {
            (Some((done, total, false)), _) => Some(format!("Reading your demos… {done} of {total}")),
            (_, Some((done, _, false))) => Some(format!(
                "Reading your demos in the background, newest first ({done} fully parsed so far). The list fills in as more are read."
            )),
            _ => None,
        }
    }
}

pub struct Wizard {
    step: Step,
    restored: bool,
    /// The player picked in "Who are you?", or a restored backup's.
    me: Option<u64>,
    choices: extras::Choices,
    /// Automatic downloads were asked for: their screens follow the key's.
    downloads_next: bool,
    pub progress: Progress,
}

pub enum Outcome {
    Finished(u64),
}

impl Wizard {
    pub fn new() -> Self {
        Wizard {
            step: Step::Welcome(welcome::Welcome::new()),
            restored: false,
            me: None,
            choices: extras::Choices::default(),
            downloads_next: false,
            progress: Progress::default(),
        }
    }

    /// Development only: open at a step (0 to 3; 4 and 5 are the extras' key and downloads), as if
    /// the earlier ones were done by this player.
    pub fn at(step: usize, me: u64) -> (Self, Task<Msg>) {
        let mut w = Wizard::new();
        w.me = Some(me).filter(|&id| id != 0);
        let task = match step {
            1 => w.go_folders(),
            2 => w.go_whoami(),
            3 => w.go_extras(),
            4 => w.go_key(),
            5 => w.go_downloads(),
            _ => Task::none(),
        };
        (w, task)
    }

    /// Something changed in the daemon: refresh the player lists, and keep the progress.
    pub fn event(&mut self, ev: &pb::WatchEventsResponse) -> Task<Msg> {
        use pb::watch_events_response::Event;
        use pb::job_progress::Kind;
        let mut refresh = false;
        match &ev.event {
            Some(Event::JobProgress(j)) => {
                let p = Some((j.done, j.total, j.finished));
                match j.kind() {
                    Kind::QuickScan => {
                        self.progress.quick_scan = p;
                        refresh = j.done % 10 == 0 || j.finished;
                    }
                    Kind::Import => {
                        self.progress.import = p;
                        refresh = j.finished;
                    }
                    _ => {}
                }
            }
            Some(Event::PlayerChanged(_)) => refresh = true,
            _ => {}
        }
        if !refresh {
            return Task::none();
        }
        match &mut self.step {
            Step::WhoAmI(w) => w.refresh().map(Msg::WhoAmI),
            _ => Task::none(),
        }
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Outcome>) {
        if let Msg::ViewingAs(id) = msg {
            self.me = id.filter(|&id| id != 0).or(self.me);
            return (Task::none(), None);
        }
        let (task, done) = match (&mut self.step, msg) {
            (Step::Welcome(s), Msg::Welcome(m)) => {
                let (t, d) = s.update(m);
                (t.map(Msg::Welcome), d)
            }
            (Step::Folders(s), Msg::Folders(m)) => {
                let (t, d) = s.update(m);
                (t.map(Msg::Folders), d)
            }
            (Step::ApiKey(s), Msg::ApiKey(m)) => {
                let (t, d) = s.update(m);
                (t.map(Msg::ApiKey), d)
            }
            (Step::Downloads(s), Msg::Downloads(m)) => {
                let (t, d) = s.update(m);
                (t.map(Msg::Downloads), d)
            }
            (Step::WhoAmI(s), Msg::WhoAmI(m)) => {
                let (t, d) = s.update(m);
                (t.map(Msg::WhoAmI), d)
            }
            (Step::Extras(s), Msg::Extras(m)) => {
                let (t, d) = s.update(m);
                self.choices = s.choices;
                (t.map(Msg::Extras), d)
            }
            _ => (Task::none(), None), // a late answer for a step already left
        };
        let Some(done) = done else { return (task, None) };
        if let (Step::Extras(_), Done::Next, Some(me)) = (&self.step, done, self.me) {
            return (task, Some(Outcome::Finished(me)));
        }
        (Task::batch([task, self.advance(done)]), None)
    }

    fn advance(&mut self, done: Done) -> Task<Msg> {
        if let Done::Me(id) = done {
            self.me = Some(id);
        }
        match (&self.step, done) {
            (_, Done::Restored) => {
                self.restored = true;
                self.go_folders()
            }
            (Step::Folders(_), Done::Back) => {
                self.step = Step::Welcome(welcome::Welcome::new());
                Task::none()
            }
            (Step::Welcome(_), _) | (Step::WhoAmI(_), Done::Back) => self.go_folders(),
            (Step::Folders(_), _) | (Step::Extras(_), Done::Back) => self.go_whoami(),
            (Step::Extras(e), Done::SetUp(extra)) => {
                self.downloads_next = extra == Extra::Downloads;
                if self.downloads_next && e.has_key() { self.go_downloads() } else { self.go_key() }
            }
            (Step::ApiKey(_), Done::Next) if self.downloads_next => self.go_downloads(),
            // Nobody picked: can't happen from the screens, but the extras need a player.
            (Step::Extras(_), _) => self.go_whoami(),
            (Step::WhoAmI(_) | Step::ApiKey(_) | Step::Downloads(_), _) => self.go_extras(),
        }
    }

    fn go_extras(&mut self) -> Task<Msg> {
        let (s, t) = extras::Extras::new(self.choices);
        self.step = Step::Extras(s);
        t.map(Msg::Extras)
    }

    fn go_key(&mut self) -> Task<Msg> {
        let (s, t) = apikey::ApiKey::new(self.downloads_next);
        self.step = Step::ApiKey(s);
        t.map(Msg::ApiKey)
    }

    fn go_downloads(&mut self) -> Task<Msg> {
        let (s, t) = downloads::Downloads::new(self.me.unwrap_or(0));
        self.step = Step::Downloads(s);
        t.map(Msg::Downloads)
    }

    fn go_folders(&mut self) -> Task<Msg> {
        let (s, t) = folders::Folders::new(self.restored);
        self.step = Step::Folders(s);
        let settings = if self.restored {
            Task::perform(
                async {
                    crate::client::system()
                        .get_settings(pb::GetSettingsRequest {})
                        .await
                        .ok()
                        .and_then(|r| r.into_inner().settings)
                        .map(|s| s.viewing_as_steam_id)
                },
                Msg::ViewingAs,
            )
        } else {
            Task::none()
        };
        Task::batch([t.map(Msg::Folders), settings])
    }

    fn go_whoami(&mut self) -> Task<Msg> {
        let (s, t) = WhoAmI::new(self.me);
        self.step = Step::WhoAmI(s);
        t.map(Msg::WhoAmI)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        match &self.step {
            Step::Welcome(s) => s.view().map(Msg::Welcome),
            Step::Folders(s) => s.view().map(Msg::Folders),
            Step::ApiKey(s) => s.view().map(Msg::ApiKey),
            Step::Downloads(s) => s.view().map(Msg::Downloads),
            Step::WhoAmI(s) => s.view(&self.progress).map(Msg::WhoAmI),
            Step::Extras(s) => s.view(&self.progress).map(Msg::Extras),
        }
    }
}

/// A wizard screen: the steps on top, a title and intro, the body, and the actions at the bottom.
pub fn frame<'a, M: 'a>(step: usize, title: &'a str, intro: &'a str, body: Element<'a, M>, actions: Element<'a, M>) -> Element<'a, M> {
    let steps = row(STEPS.iter().enumerate().map(|(i, name)| {
        let color = if i == step { style::TEXT } else if i < step { style::ACCENT } else { style::MUTED };
        text(format!("{} {name}", i + 1)).size(13).color(color).into()
    }))
    .spacing(18);
    let logo = row![
        text("T").font(style::BARLOW).size(26).color(style::BRAND_RED),
        text("F").font(style::BARLOW).size(26).color(style::BRAND_ORANGE),
    ];
    let mut head = column![text(title).font(style::BARLOW).size(34)].spacing(8);
    if !intro.is_empty() {
        head = head.push(text(intro).color(style::MUTED));
    }
    let content = column![
        row![logo, space::horizontal().width(Length::Fill), steps].align_y(Alignment::Center),
        space::vertical().height(24),
        head,
        space::vertical().height(20),
        container(body).height(Length::Fill),
        space::vertical().height(16),
        actions,
    ]
    .max_width(820);
    container(content)
        .padding([24, 32])
        .width(Length::Fill)
        .height(Length::Fill)
        .align_x(Alignment::Center)
        .style(style::page)
        .into()
}

/// Back on the left, the main action on the right.
pub fn footer<'a, M: Clone + 'a>(back: Option<M>, next: &'a str, on_next: Option<M>) -> Element<'a, M> {
    let mut r = row![].align_y(Alignment::Center);
    if let Some(b) = back {
        r = r.push(button(text("Back")).on_press(b).padding([10, 18]).style(style::secondary));
    }
    r.push(space::horizontal().width(Length::Fill))
        .push(button(text(next)).on_press_maybe(on_next).padding([10, 18]).style(style::primary))
        .into()
}

/// A body that may be taller than the window: it scrolls, with the title and the actions in place.
pub fn scrolled<'a, M: 'a>(body: Element<'a, M>) -> Element<'a, M> {
    // The bar takes its room only when there's something to scroll.
    scrollable(body)
        .direction(scrollable::Direction::Vertical(scrollable::Scrollbar::new().width(6).scroller_width(6).spacing(6)))
        .style(style::scroll)
        .height(Length::Fill)
        .into()
}

/// What a Steam screen asks for, in the open: on the left what it's used for, on the right what to
/// know before giving it, starting with what calls for care.
pub fn explain<'a, M: 'a>(used: &[&'a str], care: &'a str, safe: &[&'a str]) -> Element<'a, M> {
    let line = |icon, color, l: &'a str| row![icons::icon(icon, 16.0, color), text(l).size(14).width(Length::Fill)].spacing(10);
    let list = |title: &'a str| column![text(title).font(style::BARLOW).size(18)].spacing(9).width(Length::Fill);
    let left = used.iter().fold(list("What it's used for"), |c, l| c.push(line(Icon::Right, style::ACCENT, l)));
    let mut right = list("Good to know");
    if !care.is_empty() {
        right = right.push(line(Icon::Warning, style::T_GOLD, care));
    }
    let right = safe.iter().fold(right, |c, l| c.push(line(Icon::Shield, style::WIN_GREEN, l)));
    container(row![left, right].spacing(28))
        .padding(16)
        .width(Length::Fill)
        .style(style::card)
        .into()
}

/// A page on Steam's site to open, as a button.
pub fn open_page<'a, M: Clone + 'a>(label: &'a str, msg: M) -> Element<'a, M> {
    button(icons::after(label, Icon::External, 15.0, style::TEXT)).on_press(msg).padding([7, 12]).style(style::secondary).into()
}

/// A login's QR code, dark on white: phones read those best.
pub fn qr<'a, M: 'a>(data: &'a iced::widget::qr_code::Data) -> Element<'a, M> {
    use iced::widget::qr_code;
    container(qr_code(data).cell_size(4).style(|_| qr_code::Style { cell: iced::Color::BLACK, background: iced::Color::WHITE }))
        .padding(8)
        .style(|_| container::Style::default().background(iced::Color::WHITE).border(iced::Border { radius: style::RADIUS.into(), ..Default::default() }))
        .into()
}

/// Whether to show Windows' screens; in development also elsewhere, for screenshots
/// (TFPARSER_UI_WINDOWS).
pub fn windows() -> bool {
    cfg!(windows) || (cfg!(debug_assertions) && std::env::var_os("TFPARSER_UI_WINDOWS").is_some())
}

/// Where keys and logins are kept, said the way the system calls it.
pub fn kept() -> &'static str {
    if windows() { "Kept in Windows Credential Manager on this PC, and sent to nobody but Steam." } else { "Kept in this PC's secure storage, and sent to nobody but Steam." }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(w: &Wizard) -> &'static str {
        match w.step {
            Step::Welcome(_) => "welcome",
            Step::Folders(_) => "folders",
            Step::WhoAmI(_) => "who",
            Step::Extras(_) => "extras",
            Step::ApiKey(_) => "key",
            Step::Downloads(_) => "downloads",
        }
    }

    fn go(w: &mut Wizard, done: Done, to: &str) {
        let from = at(w);
        let _ = w.advance(done);
        assert_eq!(at(w), to, "{done:?} from {from}");
    }

    #[test]
    fn needed_steps_come_first_and_extras_return() {
        let mut w = Wizard::new();
        go(&mut w, Done::Next, "folders");
        go(&mut w, Done::Back, "welcome");
        go(&mut w, Done::Next, "folders");
        go(&mut w, Done::Next, "who");
        go(&mut w, Done::Back, "folders");
        go(&mut w, Done::Next, "who");
        go(&mut w, Done::Me(7), "extras");
        assert_eq!(w.me, Some(7));
        // The key alone.
        go(&mut w, Done::SetUp(Extra::SteamKey), "key");
        go(&mut w, Done::Next, "extras");
        // Downloads without a key: the key first, and backing out of either returns.
        go(&mut w, Done::SetUp(Extra::Downloads), "key");
        go(&mut w, Done::Back, "extras");
        go(&mut w, Done::SetUp(Extra::Downloads), "key");
        go(&mut w, Done::Next, "downloads");
        go(&mut w, Done::Next, "extras");
        go(&mut w, Done::Back, "who");
    }

    #[test]
    fn a_restored_backup_goes_on_at_the_folders() {
        let mut w = Wizard::new();
        go(&mut w, Done::Restored, "folders");
        assert!(w.restored);
        let _ = w.update(Msg::ViewingAs(Some(9)));
        assert_eq!(w.me, Some(9));
        go(&mut w, Done::Next, "who");
    }

    #[test]
    fn only_the_extras_finish_the_setup() {
        let mut w = Wizard::new();
        let _ = w.advance(Done::Me(7));
        w.step = Step::WhoAmI(WhoAmI::new(None).0);
        go(&mut w, Done::Me(7), "extras");
        let (_, outcome) = w.update(Msg::Extras(extras::Msg::Saved(Ok(()))));
        assert!(matches!(outcome, Some(Outcome::Finished(7))));
    }
}
