//! The first-run setup wizard: first time or restore, demo folders, Steam API key,
//! automatic downloads, "Who are you?". The daemon starts reading demos as soon as a folder is
//! added, so the later steps fill in while the user goes through the Steam ones.

pub mod apikey;
pub mod downloads;
pub mod folders;
pub mod welcome;
mod whoami;

use iced::widget::{button, column, container, row, space, text};
use iced::{Alignment, Element, Length, Task};

use crate::rpc::pb;
use crate::style;

pub use whoami::WhoAmI;

const STEPS: [&str; 5] = ["Welcome", "Demo folders", "Steam API key", "Downloads", "Who are you"];

/// What a step says when it's done with.
#[derive(Debug, Clone, Copy)]
pub enum Done {
    Next,
    Back,
    /// The step is skipped (with its warning already shown).
    Skip,
    /// Offline mode was chosen: both Steam steps are skipped.
    Offline,
    /// A backup was restored and the daemon is back.
    Restored,
    /// The user picked themselves.
    Finished(u64),
}

#[derive(Debug, Clone)]
pub enum Msg {
    Welcome(welcome::Msg),
    Folders(folders::Msg),
    ApiKey(apikey::Msg),
    Downloads(downloads::Msg),
    WhoAmI(whoami::Msg),
    /// "Viewing as" in a restored backup.
    ViewingAs(Option<u64>),
    /// The linked account was saved as "Viewing as": the wizard is done.
    LinkedIsMe(Result<u64, String>),
}

enum Step {
    Welcome(welcome::Welcome),
    Folders(folders::Folders),
    ApiKey(apikey::ApiKey),
    Downloads(downloads::Downloads),
    WhoAmI(WhoAmI),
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
    /// The account downloads were set up for, pre-selected in "Who are you?".
    linked: Option<u64>,
    /// "Viewing as" from a restored backup, pre-selected in "Who are you?".
    viewing_as: Option<u64>,
    offline: bool,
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
            linked: None,
            viewing_as: None,
            offline: false,
            progress: Progress::default(),
        }
    }

    /// Development only: open at a step (0 to 4), as if the earlier ones were done.
    pub fn at(step: usize) -> (Self, Task<Msg>) {
        let mut w = Wizard::new();
        let task = match step {
            1 => w.go_folders(),
            2 => w.advance_from(1),
            3 => w.advance_from(2),
            4 => w.go_whoami(),
            _ => Task::none(),
        };
        (w, task)
    }

    fn advance_from(&mut self, index: usize) -> Task<Msg> {
        match index {
            1 => {
                let (s, t) = apikey::ApiKey::new();
                self.step = Step::ApiKey(s);
                t.map(Msg::ApiKey)
            }
            _ => {
                let (s, t) = downloads::Downloads::new();
                self.step = Step::Downloads(s);
                t.map(Msg::Downloads)
            }
        }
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
            Step::Downloads(d) => d.refresh().map(Msg::Downloads),
            _ => Task::none(),
        }
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Outcome>) {
        if let Msg::ViewingAs(id) = msg {
            self.viewing_as = id.filter(|&id| id != 0);
            return (Task::none(), None);
        }
        if let Msg::LinkedIsMe(r) = msg {
            return match r {
                Ok(id) => (Task::none(), Some(Outcome::Finished(id))),
                Err(_) => (self.go_whoami(), None), // couldn't save it: ask instead
            };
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
            _ => (Task::none(), None), // a late answer for a step already left
        };
        let Some(done) = done else { return (task, None) };
        if let Done::Finished(id) = done {
            return (task, Some(Outcome::Finished(id)));
        }
        (Task::batch([task, self.advance(done)]), None)
    }

    fn advance(&mut self, done: Done) -> Task<Msg> {
        if let Step::Downloads(d) = &self.step {
            self.linked = d.linked_account().or(self.linked);
        }
        let index = self.index();
        match (index, done) {
            (_, Done::Restored) => {
                self.restored = true;
                self.go_folders()
            }
            (0, _) => self.go_folders(),
            (1, Done::Back) => {
                self.step = Step::Welcome(welcome::Welcome::new());
                Task::none()
            }
            (1, _) | (3, Done::Back) => {
                self.offline = false;
                let (s, t) = apikey::ApiKey::new();
                self.step = Step::ApiKey(s);
                t.map(Msg::ApiKey)
            }
            (2, Done::Back) => self.go_folders(),
            (2, Done::Next) => {
                let (s, t) = downloads::Downloads::new();
                self.step = Step::Downloads(s);
                t.map(Msg::Downloads)
            }
            (2, Done::Offline) => {
                self.offline = true;
                self.go_whoami()
            }
            // The account downloads were set up for is the user's own: no need to
            // pick it again in "Who are you?".
            (3, Done::Next) if self.linked.is_some() => {
                let id = self.linked.expect("checked");
                Task::perform(
                    async move {
                        folders::update_settings(pb::Settings { viewing_as_steam_id: id, ..Default::default() }, "viewing_as_steam_id")
                            .await
                            .map(|_| id)
                            .map_err(|e| e.to_string())
                    },
                    Msg::LinkedIsMe,
                )
            }
            (2, _) | (3, _) => self.go_whoami(),
            (4, Done::Back) if self.offline => {
                let (s, t) = apikey::ApiKey::new();
                self.step = Step::ApiKey(s);
                t.map(Msg::ApiKey)
            }
            (4, Done::Back) => {
                let (s, t) = downloads::Downloads::new();
                self.step = Step::Downloads(s);
                t.map(Msg::Downloads)
            }
            _ => Task::none(),
        }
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
        let (s, t) = WhoAmI::new(self.linked.or(self.viewing_as));
        self.step = Step::WhoAmI(s);
        t.map(Msg::WhoAmI)
    }

    fn index(&self) -> usize {
        match self.step {
            Step::Welcome(_) => 0,
            Step::Folders(_) => 1,
            Step::ApiKey(_) => 2,
            Step::Downloads(_) => 3,
            Step::WhoAmI(_) => 4,
        }
    }

    pub fn view(&self) -> Element<'_, Msg> {
        match &self.step {
            Step::Welcome(s) => s.view().map(Msg::Welcome),
            Step::Folders(s) => s.view().map(Msg::Folders),
            Step::ApiKey(s) => s.view().map(Msg::ApiKey),
            Step::Downloads(s) => s.view().map(Msg::Downloads),
            Step::WhoAmI(s) => s.view(&self.progress).map(Msg::WhoAmI),
        }
    }
}

/// A wizard screen: the steps on top, a title and intro, the body, and the actions at the bottom.
pub fn frame<'a, M: 'a>(step: usize, title: &'a str, intro: &'a str, body: Element<'a, M>, actions: Element<'a, M>) -> Element<'a, M> {
    let steps = row(STEPS.iter().enumerate().map(|(i, name)| {
        let color = if i == step { style::TEXT } else if i < step { style::ACCENT } else { style::LINE };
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
    .max_width(760);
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
