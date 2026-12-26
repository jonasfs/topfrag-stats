//! Navigation: the top bar (Home, Back and Forward, breadcrumbs, player search) and the
//! screens it moves between. Back undoes the last step, whatever it was: another screen, or a tab,
//! filter, order, page or round on this one; also with the mouse's side buttons and Alt+← /
//! Alt+→. Breadcrumbs follow the path from Home; opening a screen from search starts a fresh trail,
//! without losing where Back goes.

use iced::widget::{button, column, container, row, space, responsive, text, text_input, tooltip};
use iced::{Alignment, Element, Length, Task};

use crate::activity;
use crate::client;
use crate::matchview::{self, MatchView};
use crate::profile::{self, Profile};
use crate::rpc::pb;
use crate::settings::{self, Section, Settings};
use crate::icons::{Icon, icon};
use crate::{status, style};

pub enum Page {
    Profile(Profile),
    Match(MatchView),
}

struct Entry {
    id: u64,
    page: Page,
}

impl Entry {
    fn label(&self) -> String {
        match &self.page {
            Page::Profile(p) => p.label(),
            Page::Match(m) => m.label(),
        }
    }
}

/// What a screen is showing.
#[derive(Debug, Clone, PartialEq)]
enum View {
    Profile(Box<profile::View>),
    Match(matchview::View),
}

/// A step in the history: the breadcrumbs, ending in the screen shown, and what it showed.
#[derive(Debug, Clone, PartialEq)]
struct Place {
    trail: Vec<u64>,
    view: View,
}

/// The oldest steps go beyond this many.
const MAX_STEPS: usize = 200;

#[derive(Debug, Clone)]
pub enum PageMsg {
    Profile(profile::Msg),
    Match(matchview::Msg),
}

#[derive(Debug, Clone)]
pub enum Msg {
    Page(u64, PageMsg),
    Back,
    Forward,
    Crumb(usize),
    /// The new version's button: installs it, or opens its page for a copy without the installer.
    Update,
    UpdateStarted(client::Result<()>),
    StatusPanel(status::Msg),
    /// Something asked for in the status panel was passed on.
    StatusAsked,
    Search(String),
    Found(String, client::Result<Vec<pb::PlayerSummary>>),
    OpenFound(u64),
    SubmitSearch,
    OpenSettings(Section),
    Settings(settings::Msg),
    Status(client::Result<(pb::GetStatusResponse, pb::GetLibraryStatusResponse)>),
    RefreshStatus,
    Redraw,
    /// Show or hide the search results.
    ShowFound(bool),
    /// The window was resized: the list may fit more rows.
    Resized,
}

/// The top bar, and the window width under which its search and buttons get shorter.
const BAR_H: f32 = 50.0;
const NARROW: f32 = 1300.0;

/// What the app must do after a navigation update.
pub enum Outcome {
    /// Start over from this player's Home (0: back to the setup wizard).
    ViewingAs(u64),
    Quit,
}

pub struct Nav {
    me: u64,
    /// The screens in the breadcrumbs or the history; they stay alive while in either.
    screens: Vec<Entry>,
    /// The breadcrumbs: the screens' ids, from Home to the one shown.
    trail: Vec<u64>,
    /// Where Back goes, the latest last, and Forward.
    back: Vec<Place>,
    ahead: Vec<Place>,
    next_id: u64,
    search: String,
    /// The answer to the search as typed; None until it comes.
    found: Option<Vec<pb::PlayerSummary>>,
    /// The results show; a click outside or Esc hides them, a click on the field brings them back.
    found_open: bool,
    /// Settings, over the screens; not a step in the history, but Back closes it.
    settings: Option<Settings>,
    status: Option<(pb::GetStatusResponse, pb::GetLibraryStatusResponse)>,
    status_pending: bool,
    status_open: bool,
}

impl Nav {
    pub fn new(me: u64) -> (Self, Task<Msg>) {
        let mut n = Nav {
            me,
            screens: Vec::new(),
            trail: Vec::new(),
            back: Vec::new(),
            ahead: Vec::new(),
            next_id: 0,
            search: String::new(),
            found: None,
            found_open: false,
            settings: None,
            status: None,
            status_pending: false,
            status_open: cfg!(debug_assertions) && std::env::var("TFPARSER_UI_PANEL").is_ok_and(|p| !p.ends_with("-closed")),
        };
        let mut task = Task::batch([n.open_profile(me, true), load_status(me), crate::weaponicons::fetch([status::STEAM], Msg::Redraw)]);
        // Development only: open a settings section (TFPARSER_UI_SETTINGS=0…4).
        if let Some(i) = std::env::var("TFPARSER_UI_SETTINGS").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse::<usize>().ok()) {
            let section = [
                Section::General,
                Section::Steam,
                Section::Demos,
                Section::Backup,
                Section::About,
            ][i.min(4)];
            task = Task::batch([task, Task::done(Msg::OpenSettings(section))]);
        }
        // Development only: use the app by itself, a step every 0.4 s (TFPARSER_UI_GO=maps,mirage,
        // date,back,back,forward), for screenshots of back and forward.
        if let Some(go) = std::env::var("TFPARSER_UI_GO").ok().filter(|_| cfg!(debug_assertions)) {
            for (i, act) in go.split(',').enumerate() {
                let home = |m| Msg::Page(1, PageMsg::Profile(m));
                let m = match act {
                    "maps" => home(profile::Msg::Tab(profile::Tab::Maps)),
                    "mirage" => home(profile::Msg::OpenMap("de_mirage".into())),
                    "month" => home(profile::Msg::Period(pb::Period::ThisMonth)),
                    "page" => home(profile::Msg::GoTo(10)),
                    "forward" => Msg::Forward,
                    _ => Msg::Back,
                };
                let wait = std::time::Duration::from_millis(400 * (i as u64 + 1));
                task = Task::batch([task, Task::perform(tokio::time::sleep(wait), move |_| m.clone())]);
            }
        }
        // Development only: search for a player (TFPARSER_UI_SEARCH=name); in Compare's field with
        // TFPARSER_UI_COMPARE_SEARCH.
        if let Some(q) = std::env::var("TFPARSER_UI_SEARCH").ok().filter(|_| cfg!(debug_assertions)) {
            task = Task::batch([task, Task::done(Msg::Search(q))]);
        }
        // Development only: also open a player's profile (TFPARSER_UI_PROFILE=<SteamID64>).
        if let Some(id) = std::env::var("TFPARSER_UI_PROFILE").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse().ok()) {
            task = Task::batch([task, n.open_profile(id, false)]);
        }
        (n, task)
    }

    /// Opens a new screen at the end of the breadcrumbs, or right after Home with `fresh`.
    fn push(&mut self, page: Page, fresh: bool) -> u64 {
        self.next_id += 1;
        let id = self.next_id;
        self.screens.push(Entry { id, page });
        if fresh {
            self.trail.truncate(1);
        }
        self.trail.push(id);
        id
    }

    fn screen(&self, id: u64) -> Option<&Entry> {
        self.screens.iter().find(|e| e.id == id)
    }

    fn current(&mut self) -> Option<&mut Entry> {
        let id = *self.trail.last()?;
        self.screens.iter_mut().find(|e| e.id == id)
    }

    /// Where the user is now.
    fn here(&self) -> Option<Place> {
        let view = match &self.screen(*self.trail.last()?)?.page {
            Page::Profile(p) => View::Profile(Box::new(p.seen())),
            Page::Match(v) => View::Match(v.seen()),
        };
        Some(Place { trail: self.trail.clone(), view })
    }

    /// Does something the user asked for. When it changes what's on screen, that's a step Back
    /// undoes: found by comparing, so nothing has to say it is one.
    fn step(&mut self, act: impl FnOnce(&mut Self) -> Task<Msg>) -> Task<Msg> {
        let before = self.here();
        let task = act(self);
        if let Some(before) = before.filter(|b| self.here().as_ref() != Some(b)) {
            self.back.push(before);
            if self.back.len() > MAX_STEPS {
                self.back.remove(0);
            }
            self.ahead.clear();
            // Screens nothing leads to anymore.
            let Nav { screens, trail, back, .. } = self;
            screens.retain(|e| trail.contains(&e.id) || back.iter().any(|p| p.trail.contains(&e.id)));
        }
        task
    }

    /// One step back, or forward.
    fn travel(&mut self, back: bool) -> Task<Msg> {
        let Some(now) = self.here() else { return Task::none() };
        let Some(to) = (if back { self.back.pop() } else { self.ahead.pop() }) else { return Task::none() };
        let moved = now.trail.last() != to.trail.last();
        if back { self.ahead.push(now) } else { self.back.push(now) }
        self.trail = to.trail;
        self.found_open = false;
        let Some(e) = self.current() else { return Task::none() };
        let id = e.id;
        let task = match (&mut e.page, to.view) {
            (Page::Profile(p), View::Profile(v)) => p.restore(*v).map(move |m| Msg::Page(id, PageMsg::Profile(m))),
            (Page::Match(p), View::Match(v)) => p.restore(v).map(move |m| Msg::Page(id, PageMsg::Match(m))),
            _ => Task::none(),
        };
        // Another screen may have missed changes while it was away.
        if moved { Task::batch([task, self.refresh_current()]) } else { task }
    }

    /// Where a step leads, for the buttons' tips: another screen's name, or what changes on this one.
    fn leads_to(&self, to: &Place) -> String {
        let last = to.trail.last();
        match (self.here().map(|h| h.view), &to.view) {
            (Some(View::Profile(a)), View::Profile(b)) if last == self.trail.last() => a.change(b),
            (Some(View::Match(a)), View::Match(b)) if last == self.trail.last() => a.change(b),
            _ => last.and_then(|&id| self.screen(id)).map(Entry::label).unwrap_or_default(),
        }
    }

    fn open_profile(&mut self, subject: u64, fresh: bool) -> Task<Msg> {
        self.open_profile_on(subject, fresh, false)
    }

    /// Opens a profile on the current Premier season, or on all time with `all_time`.
    fn open_profile_on(&mut self, subject: u64, fresh: bool, all_time: bool) -> Task<Msg> {
        if subject == self.me && !self.trail.is_empty() {
            // Your own profile is Home.
            self.trail.truncate(1);
            return self.refresh_current();
        }
        let (p, task) = Profile::new(subject, self.me, all_time);
        let id = self.push(Page::Profile(p), fresh);
        task.map(move |m| Msg::Page(id, PageMsg::Profile(m)))
    }

    fn open_match(&mut self, match_id: String, fresh: bool) -> Task<Msg> {
        let (v, task) = MatchView::new(match_id, self.me);
        let id = self.push(Page::Match(v), fresh);
        task.map(move |m| Msg::Page(id, PageMsg::Match(m)))
    }

    /// Opens a screen from outside, e.g. a clicked notification's: a fresh trail from Home.
    pub fn open(&mut self, t: &pb::OpenTarget) -> Task<Msg> {
        use pb::open_target::Target;
        let section = |s: i32| match pb::SettingsSection::try_from(s) {
            Ok(pb::SettingsSection::Demos) => Section::Demos,
            Ok(pb::SettingsSection::Backup) => Section::Backup,
            Ok(pb::SettingsSection::About) => Section::About,
            _ => Section::Steam,
        };
        match &t.target {
            Some(Target::SteamId(id)) => {
                // A ban notification's player (your own profile is Home): all their matches, like
                // a Banned row's.
                self.settings = None;
                self.step(|n| n.open_profile_on(*id, true, true))
            }
            Some(Target::MatchId(id)) => {
                self.settings = None;
                self.step(|n| n.open_match(id.clone(), true))
            }
            Some(Target::SettingsSection(s)) => self.navigate(Msg::OpenSettings(section(*s))),
            None => Task::none(),
        }
    }

    /// An event from the daemon: refresh what's on screen and the status.
    pub fn event(&mut self, ev: &pb::WatchEventsResponse) -> Task<Msg> {
        use pb::watch_events_response::Event;
        match &ev.event {
            Some(Event::MatchChanged(_)) | Some(Event::PlayerChanged(_)) | Some(Event::StatsChanged(_)) => Task::batch([self.refresh_current(), self.status_soon()]),
            Some(Event::StatusChanged(st)) => {
                if let Some((s, _)) = &mut self.status {
                    *s = st.clone();
                }
                let settings = self.settings.as_ref().map(|s| s.reload().map(Msg::Settings)).unwrap_or_else(Task::none);
                Task::batch([settings, self.status_soon()])
            }
            Some(Event::JobProgress(_)) => self.status_soon(),
            _ => Task::none(),
        }
    }

    /// The status again in a moment, once for a burst of events.
    fn status_soon(&mut self) -> Task<Msg> {
        if self.status_pending {
            return Task::none();
        }
        self.status_pending = true;
        Task::perform(tokio::time::sleep(std::time::Duration::from_secs(2)), |_| Msg::RefreshStatus)
    }

    fn refresh_current(&mut self) -> Task<Msg> {
        let Some(e) = self.current() else { return Task::none() };
        let id = e.id;
        match &mut e.page {
            Page::Profile(p) => p.changed().map(move |m| Msg::Page(id, PageMsg::Profile(m))),
            Page::Match(v) => v.load().map(move |m| Msg::Page(id, PageMsg::Match(m))),
        }
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Outcome>) {
        if let Msg::Settings(m) = msg {
            let Some(s) = &mut self.settings else { return (Task::none(), None) };
            let (task, outcome) = s.update(m);
            let task = task.map(Msg::Settings);
            return match outcome {
                None => (task, None),
                Some(settings::Outcome::Close) => {
                    self.settings = None;
                    (Task::batch([task, self.refresh_current(), load_status(self.me)]), None)
                }
                Some(settings::Outcome::ViewingAs(id)) => (task, Some(Outcome::ViewingAs(id))),
                Some(settings::Outcome::Quit) => (task, Some(Outcome::Quit)),
            };
        }
        (self.navigate(msg), None)
    }

    fn navigate(&mut self, msg: Msg) -> Task<Msg> {
        match &msg {
            // Settings covers the screens: Back closes it, and never moves what's under it unseen.
            Msg::Back if self.settings.is_some() => {
                self.settings = None;
                Task::batch([self.refresh_current(), load_status(self.me)])
            }
            Msg::Forward if self.settings.is_some() => Task::none(),
            Msg::Back => self.travel(true),
            Msg::Forward => self.travel(false),
            // Answers that adjust what's shown by themselves aren't the user's steps: a game without
            // some picked map, the default tier, a round that couldn't load.
            Msg::Page(_, PageMsg::Profile(profile::Msg::Options(..) | profile::Msg::Page(..) | profile::Msg::Compare(crate::compare::Msg::MyRank(_) | crate::compare::Msg::Named(..))))
            | Msg::Page(_, PageMsg::Match(matchview::Msg::RoundLoaded(..))) => self.act(msg),
            _ => self.step(|n| n.act(msg)),
        }
    }

    fn act(&mut self, msg: Msg) -> Task<Msg> {
        match msg {
            Msg::Back | Msg::Forward => Task::none(), // navigate does these
            Msg::OpenSettings(section) => {
                let (s, t) = Settings::new(section);
                self.settings = Some(s);
                t.map(Msg::Settings)
            }
            Msg::Settings(_) => Task::none(),
            Msg::Status(r) => {
                if let Ok(s) = r {
                    #[cfg(debug_assertions)]
                    let s = status::shown((crate::settings::shown_update(s.0), s.1));
                    self.status = Some(s);
                }
                Task::none()
            }
            Msg::StatusPanel(m) => {
                use status::Msg as S;
                self.status_open = match m {
                    S::Toggle => !self.status_open,
                    S::Close | S::Settings(_) | S::OpenMatch(_) => false,
                    _ => true,
                };
                match m {
                    S::Toggle | S::Close => Task::none(),
                    S::Settings(section) => self.act(Msg::OpenSettings(section)),
                    S::OpenMatch(id) => self.open_match(id, true),
                    ask => Task::perform(
                        async move {
                            let mut system = client::system();
                            let _ = match ask {
                                S::CheckNow => system.check_for_matches(pb::CheckForMatchesRequest {}).await.map(|_| ()),
                                S::ParseNow => system.bypass_game_pause(pb::BypassGamePauseRequest {}).await.map(|_| ()),
                                S::Pause(hours) => {
                                    let resume_at = hours.map(|h| prost_types::Timestamp { seconds: chrono::Utc::now().timestamp() + h * 3600, nanos: 0 });
                                    system.pause_background_work(pb::PauseBackgroundWorkRequest { resume_at }).await.map(|_| ())
                                }
                                _ => system.resume_background_work(pb::ResumeBackgroundWorkRequest {}).await.map(|_| ()),
                            };
                        },
                        |_| Msg::StatusAsked,
                    ),
                }
            }
            Msg::StatusAsked => load_status(self.me),
            Msg::Update => {
                let Some(u) = self.status.as_ref().and_then(|(s, _)| s.update.as_ref()) else { return Task::none() };
                if !u.can_install {
                    if u.page_url.starts_with("https://") {
                        let _ = open::that_detached(&u.page_url);
                    }
                    return Task::none();
                }
                Task::perform(
                    async {
                        client::system().install_update(pb::InstallUpdateRequest {}).await?;
                        Ok(())
                    },
                    Msg::UpdateStarted,
                )
            }
            // It didn't start: the settings say what they know, and have the button too.
            Msg::UpdateStarted(Err(_)) => self.act(Msg::OpenSettings(Section::About)),
            Msg::UpdateStarted(Ok(())) => load_status(self.me),
            Msg::RefreshStatus => {
                self.status_pending = false;
                load_status(self.me)
            }
            Msg::Resized => {
                let Some(e) = self.current() else { return Task::none() };
                if !matches!(e.page, Page::Profile(_)) {
                    return Task::none();
                }
                // After the new layout has measured how many rows fit.
                let id = e.id;
                Task::perform(tokio::time::sleep(std::time::Duration::from_millis(100)), move |_| {
                    Msg::Page(id, PageMsg::Profile(profile::Msg::CheckRange))
                })
            }
            Msg::Page(id, pm) => {
                // Navigation requests from the screens.
                match &pm {
                    PageMsg::Profile(profile::Msg::OpenMatch(m)) => return self.open_match(m.clone(), false),
                    PageMsg::Match(matchview::Msg::OpenPlayer(p)) => return self.open_profile(*p, false),
                    PageMsg::Profile(profile::Msg::OpenBannedPlayer(p)) => return self.open_profile_on(*p, false, true),
                    _ => {}
                }
                let Some(e) = self.screens.iter_mut().find(|e| e.id == id) else {
                    return Task::none(); // a screen no longer in the history
                };
                match (&mut e.page, pm) {
                    (Page::Profile(p), PageMsg::Profile(m)) => p.update(m).map(move |m| Msg::Page(id, PageMsg::Profile(m))),
                    (Page::Match(v), PageMsg::Match(m)) => v.update(m).map(move |m| Msg::Page(id, PageMsg::Match(m))),
                    _ => Task::none(),
                }
            }
            Msg::Crumb(i) => {
                self.trail.truncate(i + 1);
                self.refresh_current()
            }
            Msg::Search(q) => {
                self.search = q.clone();
                self.found_open = true;
                if q.trim().is_empty() {
                    self.found = None;
                    return Task::none();
                }
                Task::perform(
                    {
                        let q = q.clone();
                        async move {
                            let r = client::players()
                                .search_players(pb::SearchPlayersRequest { query: q.trim().to_string(), page_size: 8, ..Default::default() })
                                .await?;
                            Ok(r.into_inner().players)
                        }
                    },
                    move |r| Msg::Found(q.clone(), r),
                )
            }
            Msg::Found(q, r) => {
                if q != self.search {
                    return Task::none();
                }
                let found = r.unwrap_or_default();
                let ids: Vec<u64> = found.iter().filter(|p| !p.avatar_url.is_empty()).map(|p| p.steam_id).collect();
                self.found = Some(found);
                crate::avatars::fetch(ids, Msg::Redraw)
            }
            Msg::ShowFound(on) => {
                self.found_open = on;
                Task::none()
            }
            Msg::Redraw => Task::none(),
            Msg::SubmitSearch => match self.found.as_ref().and_then(|f| f.first()) {
                Some(p) => {
                    let id = p.steam_id;
                    self.act(Msg::OpenFound(id))
                }
                None => Task::none(),
            },
            Msg::OpenFound(id) => {
                self.search.clear();
                self.found = None;
                self.open_profile(id, true)
            }
        }
    }

    pub fn view(&self) -> Element<'_, Msg> {
        if let Some(s) = &self.settings {
            return s.view().map(Msg::Settings);
        }
        let Some(current) = self.trail.last().and_then(|&id| self.screen(id)) else { return text("").into() };
        let id = current.id;
        let page: Element<'_, Msg> = match &current.page {
            Page::Profile(p) => p.view().map(move |m| Msg::Page(id, PageMsg::Profile(m))),
            Page::Match(v) => v.view().map(move |m| Msg::Page(id, PageMsg::Match(m))),
        };
        container(column![container(responsive(|size| self.top_bar(size.width < NARROW))).height(BAR_H), page]).width(Length::Fill).height(Length::Fill).style(style::page).into()
    }

    fn top_bar(&self, narrow: bool) -> Element<'_, Msg> {
        let logo = button(row![
            text("T").font(style::BARLOW).size(26).color(style::BRAND_RED),
            text("F").font(style::BARLOW).size(26).color(style::BRAND_ORANGE),
        ])
        .on_press(Msg::Crumb(0))
        .padding(0)
        .style(style::link);
        // Each says where it leads: a step can be another screen, or a change on this one.
        let arrow = |i: Icon, to: Option<&Place>, name: &str, keys: &str, msg: Msg| -> Element<'_, Msg> {
            let color = if to.is_some() { style::SOFT } else { style::LINE };
            let b = button(icon(i, 18.0, color)).on_press_maybe(to.map(|_| msg)).padding([4, 6]).style(style::link);
            let Some(to) = to else { return b.into() };
            let which = if name == "Back" { "the previous" } else { "the next" };
            let tip = format!("{name} to {} ({keys})", self.leads_to(to).replace("the other", which));
            tooltip(b, container(text(tip).size(13)).padding([4, 8]).style(style::menu), tooltip::Position::Bottom).into()
        };
        let nav = row![
            arrow(Icon::Left, self.back.last(), "Back", "Alt+Left", Msg::Back),
            arrow(Icon::Right, self.ahead.last(), "Forward", "Alt+Right", Msg::Forward),
        ];
        let settings = button(icon(Icon::Gear, 20.0, style::SOFT)).on_press(Msg::OpenSettings(Section::General)).padding([4, 6]).style(style::link);
        let settings = tooltip(settings, container(text("Settings").size(13)).padding([4, 8]).style(style::menu), tooltip::Position::Bottom);
        let search = text_input("Search players", &self.search).style(style::input)
            .on_input(Msg::Search)
            .on_submit(Msg::SubmitSearch)
            .padding([6, 10])
            .width(if narrow { 160 } else { 260 });
        let results = self.found.as_ref().filter(|_| self.found_open).map(|f| search_results(f));
        let search = crate::dropdown::dropdown(search, results, Msg::ShowFound(false)).on_press(Msg::ShowFound(true));
        // The status gives way in a narrow window, never the buttons after it.
        let status = container(self.status_view()).width(Length::Fill).align_x(Alignment::End).clip(true);
        container(
            row![logo, nav, self.breadcrumbs(), status, self.update_view(narrow), search, settings]
                .spacing(14)
                .align_y(Alignment::Center),
        )
        .padding([8, 24])
        .width(Length::Fill)
        .height(Length::Fill)
        .align_y(Alignment::Center)
        .style(|_| container::Style::default().background(style::SURFACE))
        .into()
    }

    /// `Home › Mirage 13–9 (Nov 11) › s1mple`, collapsed in the middle when long. Hidden on
    /// Home itself.
    fn breadcrumbs(&self) -> Element<'_, Msg> {
        if self.trail.len() < 2 {
            return space::horizontal().width(0).into();
        }
        let n = self.trail.len();
        let label = |i: usize| self.screen(self.trail[i]).map(Entry::label).unwrap_or_default();
        let shown: Vec<Option<usize>> = if n > 4 { vec![Some(0), None, Some(n - 2), Some(n - 1)] } else { (0..n).map(Some).collect() };
        let mut r = row![].spacing(6).align_y(Alignment::Center);
        for (k, i) in shown.into_iter().enumerate() {
            if k > 0 {
                r = r.push(icon(Icon::Right, 14.0, style::MUTED));
            }
            r = r.push(match i {
                None => Element::from(text("…").color(style::MUTED)),
                Some(i) if i == n - 1 => text(label(i)).into(),
                Some(i) => button(text(label(i)).color(style::MUTED))
                    .on_press(Msg::Crumb(i))
                    .padding(0)
                    .style(style::link)
                    .into(),
            });
        }
        r.into()
    }

    /// A new version, beside the status whatever that says: its button, then how far it is.
    fn update_view(&self, narrow: bool) -> Element<'_, Msg> {
        use pb::update_status::State;
        let none = || space::horizontal().width(0).into();
        let Some(u) = self.status.as_ref().and_then(|(s, _)| s.update.as_ref()) else { return none() };
        let tip = |line: Element<'static, Msg>, t: String| -> Element<'_, Msg> {
            tooltip(line, container(text(t).size(13)).padding([8, 10]).max_width(420).style(style::menu), tooltip::Position::Bottom).into()
        };
        if u.state() != State::Available {
            let Some(doing) = activity::update(Some(u)) else { return none() };
            let line = button(text(doing).size(14).color(style::T_GOLD)).on_press(Msg::OpenSettings(Section::About)).padding(0).style(style::link);
            return tip(line.into(), "TopFrag Stats closes and opens again by itself.".into());
        }
        let offline = self.status.as_ref().and_then(|(s, _)| s.steam.as_ref()).is_some_and(|c| c.state() == pb::steam_connection::State::OfflineMode);
        if offline || !u.can_install && u.page_url.is_empty() {
            return none();
        }
        let about = if !u.error.is_empty() {
            u.error.clone()
        } else if u.can_install {
            "TopFrag Stats closes for a moment and opens again. Your stats and settings are kept.".into()
        } else {
            "Opens the download page: this copy wasn't installed with the installer.".into()
        };
        let notes = if u.notes.is_empty() { String::new() } else { format!("\n\nWhat's new\n{}", u.notes.replace("- ", "•  ")) };
        let label = if narrow { "Update app".into() } else if u.error.is_empty() { format!("New app version {} · Update", u.version) } else { "Try the app update again".into() };
        tip(button(text(label).size(14)).on_press(Msg::Update).padding([5, 12]).style(style::primary).into(), format!("{about}{notes}"))
    }

    /// The status indicator and its panel (status.rs).
    fn status_view(&self) -> Element<'_, Msg> {
        let Some((s, lib)) = &self.status else { return space::horizontal().width(0).into() };
        status::view(s, lib, self.status_open).map(Msg::StatusPanel)
    }
}

/// The search's floating menu: the players found, or that there's none.
fn search_results(found: &[pb::PlayerSummary]) -> Element<'_, Msg> {
    if found.is_empty() {
        return container(text("No player found.").size(14).color(style::MUTED)).padding(14).width(420).into();
    }
    let items = found.iter().map(|p| {
        let mut name = column![text(&p.current_name).size(14)].width(Length::Fill);
        if !p.matched_name.is_empty() {
            name = name.push(text(format!("played as {}", p.matched_name)).size(12).color(style::MUTED));
        }
        let mut line = row![crate::avatars::view(p.steam_id, 24.0), name].spacing(10).align_y(Alignment::Center);
        if p.banned {
            line = line.push(style::ban_badge(p.vac_banned));
        }
        let n = if p.match_count == 1 { "1 match".to_string() } else { format!("{} matches", p.match_count) };
        line = line.push(text(n).size(13).color(style::MUTED));
        button(line).on_press(Msg::OpenFound(p.steam_id)).padding([6, 10]).width(Length::Fill).style(style::menu_item(false)).into()
    });
    container(column(items).spacing(2)).padding(6).width(420).into()
}

fn load_status(me: u64) -> Task<Msg> {
    Task::perform(
        async move {
            let s = client::system().get_status(pb::GetStatusRequest {}).await?.into_inner();
            let l = client::library().get_library_status(pb::GetLibraryStatusRequest { perspective_steam_id: me }).await?.into_inner();
            Ok((s, l))
        },
        Msg::Status,
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::compare;

    const ME: u64 = 1;

    /// Home, with nothing done yet. The requests are never sent: nothing runs the tasks.
    fn nav() -> Nav {
        Nav::new(ME).0
    }

    fn at(n: &Nav) -> Place {
        n.here().expect("a screen")
    }

    fn profile(n: &mut Nav, m: profile::Msg) {
        let id = *n.trail.last().expect("a screen");
        drop(n.update(Msg::Page(id, PageMsg::Profile(m))));
    }

    fn in_match(n: &mut Nav, m: matchview::Msg) {
        let id = *n.trail.last().expect("a screen");
        drop(n.update(Msg::Page(id, PageMsg::Match(m))));
    }

    fn go(n: &mut Nav, m: Msg) {
        drop(n.update(m));
    }

    /// Does each thing, then goes all the way back and forward again, checking every stop.
    fn there_and_back(n: &mut Nav, acts: Vec<Box<dyn Fn(&mut Nav)>>) {
        let mut stops = vec![at(n)];
        for (i, act) in acts.iter().enumerate() {
            act(n);
            assert_ne!(stops.last(), Some(&at(n)), "act {i} changed nothing");
            stops.push(at(n));
            assert_eq!(n.back.len(), i + 1, "act {i} isn't one step");
        }
        for (i, stop) in stops.iter().enumerate().rev().skip(1) {
            go(n, Msg::Back);
            assert_eq!(&at(n), stop, "back to {i}");
        }
        assert!(n.back.is_empty());
        for (i, stop) in stops.iter().enumerate().skip(1) {
            go(n, Msg::Forward);
            assert_eq!(&at(n), stop, "forward to {i}");
        }
        assert!(n.ahead.is_empty());
    }

    #[tokio::test]
    async fn everything_on_a_profile_is_a_step() {
        use profile::{BanColumn, MapColumn, Msg as P, Tab};
        let person = |id: u64| pb::PlayerSummary { steam_id: id, current_name: format!("p{id}"), ..Default::default() };
        let msgs = vec![
            P::Tab(Tab::Maps),
            P::SortMaps(MapColumn::Adr),
            P::OpenMap("de_mirage".into()), // the filter and the tab: one step
            P::Mode(pb::GameMode::Premier, true),
            P::Sort(pb::match_sort::Field::Map),
            P::GoTo(50),
            P::Period(pb::Period::ThisMonth),
            P::Clear(profile::Dropdown::Map),
            P::AddWith(person(7), true),
            P::Solo(true),
            P::Game(pb::Game::Csgo),
            P::ShowDay(chrono::NaiveDate::from_ymd_opt(2026, 12, 1).expect("a date")),
            P::ClearAll,
            P::Tab(Tab::Weapons),
            P::Weapons(crate::weapons::Msg::FullBuys(true)),
            P::Tab(Tab::Compare),
            P::Compare(compare::Msg::Add(9, "nine".into())),
            P::Compare(compare::Msg::Remove(9)),
            P::Tab(Tab::Banned),
            P::SortBanned(BanColumn::Matches),
            P::ShowUnbanned(true),
            P::Panel(crate::summary::Msg::OpenMaps),
        ];
        let acts = msgs.into_iter().map(|m| Box::new(move |n: &mut Nav| profile(n, m.clone())) as Box<dyn Fn(&mut Nav)>).collect();
        there_and_back(&mut nav(), acts);
    }

    #[tokio::test]
    async fn screens_and_what_they_showed() {
        there_and_back(
            &mut nav(),
            vec![
                Box::new(|n| profile(n, profile::Msg::Tab(profile::Tab::Maps))),
                Box::new(|n| profile(n, profile::Msg::OpenMatch("5".into()))),
                Box::new(|n| in_match(n, matchview::Msg::Tab(matchview::Tab::Aim))),
                Box::new(|n| in_match(n, matchview::Msg::Tab(matchview::Tab::Clutches))),
                Box::new(|n| in_match(n, matchview::Msg::Part(matchview::Part::First))),
                Box::new(|n| in_match(n, matchview::Msg::Round(3))),
                Box::new(|n| in_match(n, matchview::Msg::Round(4))),
                Box::new(|n| in_match(n, matchview::Msg::OpenPlayer(7))),
                Box::new(|n| profile(n, profile::Msg::OpenMatch("6".into()))),
                Box::new(|n| go(n, Msg::Crumb(1))),
                // From search, and to yourself: Home, whatever was open.
                Box::new(|n| go(n, Msg::OpenFound(8))),
                Box::new(|n| go(n, Msg::OpenFound(ME))),
            ],
        );
    }

    #[tokio::test]
    async fn what_is_not_a_step() {
        let mut n = nav();
        profile(&mut n, profile::Msg::Tab(profile::Tab::Matches)); // already there
        profile(&mut n, profile::Msg::Open(profile::Dropdown::Map));
        profile(&mut n, profile::Msg::Dismiss);
        go(&mut n, Msg::Crumb(0));
        go(&mut n, Msg::Search("x".into()));
        go(&mut n, Msg::OpenSettings(Section::Steam));
        assert!(n.back.is_empty());
        // A player without CS2 matches opens on CS:GO by itself.
        let before = at(&n);
        let games = vec![pb::GameOption { game: pb::Game::Csgo as i32, matches: 3 }];
        profile(&mut n, profile::Msg::Options(pb::Game::Cs2, Ok(pb::ListFilterOptionsResponse { games, ..Default::default() })));
        assert_ne!(at(&n), before);
        assert!(n.back.is_empty());
    }

    #[tokio::test]
    async fn settings_closes_first() {
        let mut n = nav();
        profile(&mut n, profile::Msg::Tab(profile::Tab::Maps));
        let maps = at(&n);
        go(&mut n, Msg::OpenSettings(Section::Steam));
        go(&mut n, Msg::Forward);
        go(&mut n, Msg::Back);
        assert!(n.settings.is_none());
        assert_eq!((at(&n), n.back.len()), (maps, 1));
    }

    #[tokio::test]
    async fn a_new_step_replaces_forward() {
        let mut n = nav();
        profile(&mut n, profile::Msg::OpenMatch("5".into()));
        go(&mut n, Msg::Back);
        assert_eq!(n.leads_to(&n.ahead[0]), "Match");
        assert_eq!(n.screens.len(), 2);
        profile(&mut n, profile::Msg::Tab(profile::Tab::Maps));
        assert!(n.ahead.is_empty());
        assert_eq!(n.screens.len(), 1, "the match is let go");
        assert_eq!(n.leads_to(&n.back[0]), "the Matches tab");
        for i in 0..MAX_STEPS + 10 {
            profile(&mut n, profile::Msg::GoTo(i + 1));
        }
        assert_eq!(n.back.len(), MAX_STEPS);
    }
}
