//! The detailed match view: header with score, halves, context and actions; one scoreboard
//! per team, the "Viewing as" player highlighted, with a second tab for more detail; and the round
//! timeline, whose tiles show who won, how, and each side's buy, with details on hover.

use std::path::{Path, PathBuf};

use chrono::{DateTime, Local, Utc};
use iced::widget::{button, column, container, mouse_area, row, scrollable, space, text};
use iced::{Alignment, Color, Element, Length, Task};

use crate::client;
use crate::format;
use crate::round;
use crate::rpc::pb;
use crate::style;


#[derive(Debug, Clone)]
pub enum Msg {
    Loaded(client::Result<(pb::GetMatchResponse, pb::ListRoundsResponse)>),
    Files(client::Result<Vec<pb::DemoFile>>),
    Tab(Tab),
    /// The rounds the tables count.
    Part(Part),
    Hover(Option<i32>),
    ShowFile,
    Reparse,
    Reparsed(client::Result<i32>),
    Cs2Folder(Option<String>),
    Round(i32),
    RoundLoaded(i32, client::Result<pb::GetRoundResponse>),
    MovementLoaded(i32, client::Result<pb::GetRoundMovementResponse>),
    /// The round picked has had time to load: show what there is.
    RoundWaited(i32),
    /// A round's events, or its summary.
    Events(bool),
    /// The player whose movement the round's chart shows.
    MovementPlayer(u64),
    Watch,
    CopyAndWatch,
    CancelWatch,
    Copied(Result<String, String>),
    /// Handled by the navigation: open this player's profile.
    OpenPlayer(u64),
    /// The player whose kills the timeline shows.
    Pick(u64),
    Redraw,
}

/// The match view's scrollable.
/// From this width on, a round's kills go beside its table.
const WIDE: f32 = 1280.0;
/// What's beside a round's detail in the page: the page's, the panel's and the scroll's margins, and
/// the page's scrollbar.
const ROUND_MARGINS: f32 = 48.0 + 28.0 + 8.0 + 14.0;

/// The header's height: the size of the map's picture.
const HEADER_H: f32 = crate::mapicons::HEADER.1;

/// The switch between a round's summary and its events, above them.
const ROUND_SWITCH_H: f32 = 34.0;

const SCROLL: &str = "match-view";

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Tab {
    Scoreboard,
    /// Opening kills and trades.
    Duels,
    /// Clutches by size, and rounds with 2 to 5 kills.
    Clutches,
    Aim,
    Utility,
}

/// The rounds a match's tables count. In a half both teams are measured over the same rounds,
/// one as CT and the other as T; Ct and T compare the teams at the same job, in different rounds.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Part {
    Match,
    First,
    Second,
    Overtime,
    Ct,
    T,
}

impl Part {
    fn name(self) -> &'static str {
        match self {
            Part::Match => "Full match",
            Part::First => "1st half",
            Part::Second => "2nd half",
            Part::Overtime => "OT",
            Part::Ct => "CT vs CT",
            Part::T => "T vs T",
        }
    }

    fn tip(self) -> &'static str {
        match self {
            Part::Match => "Every round",
            Part::First | Part::Second => "Both teams over the same rounds, on opposite sides",
            Part::Overtime => "Every overtime round, on both sides",
            Part::Ct => "Each team over its own CT rounds: who defended better?",
            Part::T => "Each team over its own T rounds: who attacked better?",
        }
    }

    /// The player's stats in this part, None for the whole match.
    fn of(self, p: &pb::MatchPlayer) -> Option<&pb::PartStats> {
        match self {
            Part::Match => None,
            Part::First => p.first_half.as_ref(),
            Part::Second => p.second_half.as_ref(),
            Part::Overtime => p.overtime.as_ref(),
            Part::Ct => p.ct.as_ref(),
            Part::T => p.t.as_ref(),
        }
    }
}

/// The last round of the first half; None when halftime wasn't recorded (as the daemon's
/// matchParts: a later change of sides is overtime's).
fn halftime(r: &pb::ListRoundsResponse) -> Option<i32> {
    r.breaks_after_rounds.first().copied().filter(|&n| n <= 15)
}

/// The side your team (or the first one) played in a round.
fn own_side(r: &pb::RoundSummary) -> pb::Side {
    match (r.winner_side(), r.won_by_perspective_team) {
        (pb::Side::Ct, true) | (pb::Side::T, false) => pb::Side::Ct,
        _ => pb::Side::T,
    }
}

/// What a match is showing, for back and forward.
#[derive(Debug, Clone, PartialEq)]
pub struct View {
    tab: Tab,
    part: Part,
    round: Option<i32>,
    movement_player: Option<u64>,
    picked: Option<u64>,
}

impl View {
    /// What going from here to `to` changes, for the buttons' tips.
    pub fn change(&self, to: &View) -> String {
        match to.round {
            Some(n) if self.round != to.round => format!("round {n}"),
            None if self.round.is_some() || self.tab != to.tab => match to.tab {
                Tab::Scoreboard => "the scoreboard".into(),
                Tab::Duels => "Duels & trades".into(),
                Tab::Clutches => "Clutches & multikills".into(),
                Tab::Aim => "Aim".into(),
                Tab::Utility => "Utility".into(),
            },
            _ if self.part != to.part => to.part.name().into(),
            _ => "the other player".into(),
        }
    }
}

pub struct MatchView {
    id: String,
    me: u64,
    data: Option<(pb::GetMatchResponse, pb::ListRoundsResponse)>,
    files: Vec<pb::DemoFile>,
    tab: Tab,
    /// The rounds the tables count.
    part: Part,
    hovered: Option<i32>,
    note: Option<String>,
    error: Option<String>,
    /// CS2's game/csgo folder, when found.
    cs2: Option<PathBuf>,
    /// The round open in the teams' place.
    round: Option<OpenRound>,
    /// Whether rounds show their events, not the summary; kept from round to round.
    events: bool,
    /// The player picked in the movement chart (parser 7), kept from round to round.
    movement_player: Option<u64>,
    /// The player clicked in the scoreboard, whose kills the timeline shows; None: you.
    picked: Option<u64>,
    /// Asking to copy a demo from outside CS2's folder before watching it.
    confirm_copy: bool,
}

/// The round picked, and what's on screen: until the new round's detail and chart are in, the ones
/// before stay, so going from round to round changes the panel once instead of emptying it.
struct OpenRound {
    number: i32,
    /// None: nothing yet, right after opening the first round.
    shown: Option<(pb::GetRoundResponse, crate::movement::State)>,
    /// Whether `shown` is this round's, not the one's before.
    current: bool,
    detail: Option<pb::GetRoundResponse>,
    movement: Option<crate::movement::State>,
    /// ROUND_WAIT is over: a chart that takes longer doesn't hold up the rest.
    waited: bool,
}

/// How long a round's detail waits for its chart, so both change at once. The first round opened in
/// a match takes seconds: its demo is read again.
const ROUND_WAIT: std::time::Duration = std::time::Duration::from_millis(400);

impl OpenRound {
    /// Picks a round; `before` is the one open until now.
    fn new(number: i32, before: Option<OpenRound>) -> Self {
        OpenRound { number, shown: before.and_then(|b| b.shown), current: false, detail: None, movement: None, waited: false }
    }

    /// Shows what came in, once there's enough.
    fn settle(&mut self) {
        if self.current {
            if let (Some((_, state)), Some(m)) = (&mut self.shown, self.movement.take()) {
                *state = m;
            }
        } else if self.detail.is_some() && (self.movement.is_some() || self.waited) {
            self.shown = self.detail.take().map(|d| (d, self.movement.take().unwrap_or(crate::movement::State::Loading)));
            self.current = true;
        }
    }
}

impl MatchView {
    pub fn new(id: String, me: u64) -> (Self, Task<Msg>) {
        let mut v = MatchView {
            id,
            me,
            data: None,
            files: Vec::new(),
            tab: Tab::Scoreboard,
            part: Part::Match,
            hovered: None,
            note: None,
            error: None,
            cs2: None,
            round: None,
            // Development only: start on the events (TFPARSER_UI_EVENTS), for screenshots.
            events: cfg!(debug_assertions) && std::env::var_os("TFPARSER_UI_EVENTS").is_some(),
            movement_player: None,
            // Development only: another player's kills (TFPARSER_UI_PICK=<SteamID64>).
            picked: std::env::var("TFPARSER_UI_PICK").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse().ok()),
            confirm_copy: false,
        };
        let cs2 = Task::perform(
            async {
                let st = client::system().get_status(pb::GetStatusRequest {}).await.ok()?.into_inner();
                let dir = st.game?.integration?.cs2_folder;
                (!dir.is_empty()).then_some(dir)
            },
            Msg::Cs2Folder,
        );
        // Development only: start on another tab (TFPARSER_UI_TAB=duels, clutches, aim or utility).
        if cfg!(debug_assertions) {
            v.tab = match std::env::var("TFPARSER_UI_TAB").as_deref() {
                Ok("duels") => Tab::Duels,
                Ok("clutches") => Tab::Clutches,
                Ok("aim") => Tab::Aim,
                Ok("utility") => Tab::Utility,
                _ => v.tab,
            };
        }
        // Development only: start on a part of the match (TFPARSER_UI_PART=1, 2, ot, ct or t).
        if cfg!(debug_assertions) {
            v.part = match std::env::var("TFPARSER_UI_PART").as_deref() {
                Ok("1") => Part::First,
                Ok("2") => Part::Second,
                Ok("ot") => Part::Overtime,
                Ok("ct") => Part::Ct,
                Ok("t") => Part::T,
                _ => Part::Match,
            };
        }
        let task = v.load();
        // Development only: open a round's detail (TFPARSER_UI_ROUND) for screenshots.
        let round = std::env::var("TFPARSER_UI_ROUND")
            .ok()
            .filter(|_| cfg!(debug_assertions))
            .and_then(|r| r.parse().ok())
            .map(|n| Task::done(Msg::Round(n)))
            .unwrap_or_else(Task::none);
        (v, Task::batch([task, cs2, round]))
    }

    /// The match changed (e.g. reparsed): fetch it again.
    pub fn load(&self) -> Task<Msg> {
        let (id, me) = (self.id.clone(), self.me);
        let id2 = id.clone();
        Task::batch([
            Task::perform(
                async move {
                    let m = client::matches()
                        .get_match(pb::GetMatchRequest { id: id.clone(), perspective_steam_id: me })
                        .await?
                        .into_inner();
                    let r = client::matches()
                        .list_rounds(pb::ListRoundsRequest { match_id: id, perspective_steam_id: me, include_restored: false })
                        .await?
                        .into_inner();
                    Ok((m, r))
                },
                Msg::Loaded,
            ),
            Task::perform(
                async move {
                    let r = client::library().list_match_files(pb::ListMatchFilesRequest { match_id: id2 }).await?;
                    Ok(r.into_inner().files)
                },
                Msg::Files,
            ),
        ])
    }

    /// The breadcrumb label: "Mirage 13–11 (Sep 20)".
    pub fn label(&self) -> String {
        let Some(s) = self.data.as_ref().and_then(|(m, _)| m.summary.as_ref()) else { return "Match".into() };
        let date = s
            .start_time
            .as_ref()
            .and_then(|t| DateTime::<Utc>::from_timestamp(t.seconds, 0))
            .map(|t| format!(" ({})", t.with_timezone(&Local).format("%b %-d")))
            .unwrap_or_default();
        format!("{} {}:{}{date}", format::map_name(&s.map), s.own_score, s.opponent_score)
    }

    /// What's on screen, for the history.
    pub fn seen(&self) -> View {
        View { tab: self.tab, part: self.part, round: self.round.as_ref().map(|r| r.number), movement_player: self.movement_player, picked: self.picked }
    }

    /// Shows `v` again (back or forward).
    pub fn restore(&mut self, v: View) -> Task<Msg> {
        self.tab = v.tab;
        self.part = v.part;
        self.movement_player = v.movement_player;
        self.picked = v.picked;
        self.confirm_copy = false;
        match v.round {
            Some(n) if self.seen().round != v.round => self.update(Msg::Round(n)),
            Some(_) => Task::none(),
            None => {
                self.round = None;
                Task::none()
            }
        }
    }

    pub fn update(&mut self, msg: Msg) -> Task<Msg> {
        match msg {
            Msg::Loaded(Ok(d)) => {
                let ids: Vec<u64> =
                    d.0.teams.iter().flat_map(|t| &t.players).filter(|p| !p.avatar_url.is_empty()).map(|p| p.steam_id).collect();
                let ranks = crate::rankicons::fetch(
                    d.0.teams.iter().flat_map(|t| t.players.iter().filter_map(|p| p.rank.as_ref()).chain(t.average_rank.as_ref())),
                    Msg::Redraw,
                );
                let map = d.0.summary.as_ref().map(|s| s.map.clone()).unwrap_or_default();
                self.data = Some(d);
                self.error = None;
                return Task::batch([
                    crate::avatars::fetch(ids, Msg::Redraw),
                    ranks,
                    crate::mapicons::fetch_images([map.as_str()], Msg::Redraw),
                    crate::weaponicons::fetch(crate::modebadge::ICONS, Msg::Redraw),
                    crate::weaponicons::fetch(["ui_elimination", "ui_kill", "ui_kill_headshot", "ui_bomb", "ui_defused", "ui_time", "ui_headshot", "ui_wallbang", "disconnect"], Msg::Redraw),
                ]);
            }
            Msg::Redraw => {}
            Msg::Loaded(Err(e)) => {
                self.error = Some(if e.code == tonic::Code::NotFound {
                    "This match isn't in the library anymore.".into()
                } else {
                    "Couldn't load the match.".into()
                })
            }
            Msg::Files(r) => self.files = r.unwrap_or_default(),
            Msg::Tab(t) => {
                self.tab = t;
                self.round = None; // back from a round's detail
            }
            Msg::Part(p) => self.part = p,
            Msg::Hover(r) => self.hovered = r,
            Msg::Pick(id) => self.picked = Some(id),
            Msg::ShowFile => {
                if let Some(dir) = self.file().and_then(|f| Path::new(&f.path).parent().map(Path::to_path_buf)) {
                    let _ = open::that_detached(dir);
                }
            }
            Msg::Reparse => {
                let id = self.id.clone();
                self.note = Some("Asking for a reparse…".into());
                return Task::perform(
                        async move {
                            let r = client::library()
                                .reparse_matches(pb::ReparseMatchesRequest {
                                    target: Some(pb::reparse_matches_request::Target::MatchIds(pb::MatchIds { ids: vec![id] })),
                                    ..Default::default()
                                })
                                .await?;
                            Ok(r.into_inner().queued)
                        },
                        Msg::Reparsed,
                    );
            }
            Msg::Reparsed(r) => {
                self.note = Some(match r {
                    Ok(0) => "The demo file isn't on this PC, so it can't be parsed again.".into(),
                    Ok(_) => "Queued for parsing again. The stats update here when it's done.".into(),
                    Err(_) => "Couldn't ask for a reparse. Try again.".into(),
                });
                return self.load();
            }
            Msg::Cs2Folder(dir) => self.cs2 = dir.map(PathBuf::from),
            Msg::Round(n) => {
                if self.round.as_ref().is_some_and(|r| r.number == n) {
                    self.round = None;
                    return Task::none();
                }
                self.round = Some(OpenRound::new(n, self.round.take()));
                let (id, id2) = (self.id.clone(), self.id.clone());
                return Task::batch([
                    Task::perform(
                        async move { Ok(client::matches().get_round(pb::GetRoundRequest { match_id: id, number: n }).await?.into_inner()) },
                        move |r| Msg::RoundLoaded(n, r),
                    ),
                    // The first round opened in a match reads its demo again: a few seconds.
                    Task::perform(
                        async move {
                            Ok(client::matches().get_round_movement(pb::GetRoundMovementRequest { match_id: id2, number: n }).await?.into_inner())
                        },
                        move |r| Msg::MovementLoaded(n, r),
                    ),
                    Task::perform(tokio::time::sleep(ROUND_WAIT), move |_| Msg::RoundWaited(n)),
                ]);
            }
            Msg::MovementLoaded(n, r) => {
                if let Some(open) = self.round.as_mut().filter(|o| o.number == n) {
                    open.movement = Some(match r {
                        Ok(m) => crate::movement::State::Loaded(m),
                        Err(e) => crate::movement::State::Failed(e.to_string()),
                    });
                    open.settle();
                    // Development only: scroll down to the chart (TFPARSER_UI_SCROLL_END) for
                    // screenshots.
                    if cfg!(debug_assertions) && std::env::var_os("TFPARSER_UI_SCROLL_END").is_some() {
                        return iced::widget::operation::snap_to_end(SCROLL);
                    }
                }
            }
            Msg::RoundWaited(n) => {
                if let Some(open) = self.round.as_mut().filter(|o| o.number == n) {
                    open.waited = true;
                    open.settle();
                }
            }
            Msg::MovementPlayer(p) => self.movement_player = Some(p),
            Msg::RoundLoaded(n, r) => {
                if let Some(open) = self.round.as_mut().filter(|o| o.number == n) {
                    match r {
                        Ok(d) => {
                            let icons = crate::weaponicons::fetch(round::weapons(&d), Msg::Redraw);
                            open.detail = Some(d);
                            open.settle();
                            return icons;
                        }
                        Err(_) => self.round = None,
                    }
                }
            }
            Msg::Events(on) => self.events = on,
            Msg::Watch => match self.watch_plan() {
                Watch::Play(rel) => {
                    self.note = Some(launch(&rel));
                }
                Watch::Copy(_) => self.confirm_copy = true,
                Watch::Unavailable(why) => self.note = Some(why),
            },
            Msg::CancelWatch => self.confirm_copy = false,
            Msg::CopyAndWatch => {
                self.confirm_copy = false;
                let (Watch::Copy(src), Some(cs2)) = (self.watch_plan(), self.cs2.clone()) else { return Task::none() };
                self.note = Some("Copying the demo to CS2's replays folder…".into());
                return Task::perform(
                        async move {
                            tokio::task::spawn_blocking(move || copy_into_replays(&src, &cs2))
                                .await
                                .map_err(|e| e.to_string())?
                        },
                        Msg::Copied,
                    );
            }
            Msg::Copied(Ok(rel)) => self.note = Some(launch(&rel)),
            Msg::Copied(Err(e)) => self.note = Some(format!("Couldn't copy the demo: {e}")),
            Msg::OpenPlayer(_) => {} // the navigation opens it
        }
        Task::none()
    }

    /// How "Watch in CS2" can play this match's demo: CS2 plays demos from its own folder, so
    /// one elsewhere is copied into its replays folder first, only when the user confirms.
    fn watch_plan(&self) -> Watch {
        let Some(file) = self.file() else { return Watch::Unavailable("The demo file isn't on this PC.".into()) };
        let Some(cs2) = &self.cs2 else {
            return Watch::Unavailable("CS2 wasn't found on this PC. Pick its folder in Settings.".into());
        };
        let path = PathBuf::from(&file.path);
        if path.extension().and_then(|e| e.to_str()) != Some("dem") {
            return Watch::Unavailable("This demo is compressed, and CS2 only plays .dem files.".into());
        }
        match path.strip_prefix(cs2) {
            Ok(rel) => Watch::Play(rel.to_string_lossy().replace('\\', "/")),
            Err(_) => Watch::Copy(path),
        }
    }

    /// The file "Show file" opens: the primary demo's, if it's on this PC.
    fn file(&self) -> Option<&pb::DemoFile> {
        self.files.iter().find(|f| f.present)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        iced::widget::responsive(|size| self.page(size.width, if size.width >= 1600.0 && size.height >= 790.0 { &LARGE } else { &SMALL })).into()
    }

    /// In a page `width` wide.
    fn page(&self, width: f32, z: &'static Sizes) -> Element<'_, Msg> {
        // There's room for a round's kills beside its table.
        let wide = width >= WIDE;
        let body: Element<'_, Msg> = match (&self.data, &self.error) {
            (_, Some(e)) => text(e).color(style::LOSS_RED).into(),
            (None, None) => text("Loading the match…").color(style::MUTED).into(),
            (Some((m, rounds)), None) => {
                let mut c = column![self.header(m)].spacing(10);
                if let Some(n) = &self.note {
                    c = c.push(text(n).size(14).color(style::SOFT));
                }
                if self.confirm_copy {
                    c = c.push(self.copy_prompt());
                }
                // Without the demo there's only a scoreboard.
                let no_demo = no_demo(m);
                if !no_demo {
                    c = c.push(self.tabs(wide));
                }
                // One panel, as in CS2: the teams, then the rounds. An open round takes the teams'
                // place at the same height, so the rounds stay where they are.
                let teams = self.teams(m, z);
                let height = if self.tab == Tab::Duels { DUEL_LABELS_H } else { LABELS_H } + m.teams.iter().map(|t| team_height(t, z) + TEAM_GAP).sum::<f32>();
                let inside: Element<'_, Msg> = match &self.round {
                    Some(OpenRound { shown: Some((detail, _)), .. }) => {
                        let choice = |label: &'static str, on: bool| button(text(label).size(13)).padding([3, 9]).style(style::toggle(self.events == on)).on_press(Msg::Events(on));
                        let mut switch = row![choice("Summary", false), choice("Events", true)].spacing(6).align_y(Alignment::Center);
                        let inside = if self.events {
                            switch = switch.push(style::info(round::EVENTS_TIP));
                            round::events(detail)
                        } else {
                            round::view(detail, self.me, wide, width - ROUND_MARGINS)
                        };
                        let inside = container(inside).padding(iced::Padding { right: 8.0, ..Default::default() });
                        column![
                            container(switch).height(ROUND_SWITCH_H),
                            scrollable(inside).direction(style::thin()).style(style::scroll).height(height - TEAM_GAP - ROUND_SWITCH_H),
                        ]
                        .into()
                    }
                    Some(OpenRound { number: n, waited: true, .. }) => container(text(format!("Loading round {n}…")).color(style::MUTED)).height(height).into(),
                    _ => teams, // also for the moment a first round takes
                };
                let inside = container(inside).height(height);
                // The rounds belong to the scoreboard; an open round keeps them, to go on to the next.
                let mut panel = column![inside];
                if no_demo {
                    panel = panel.push(
                        text("There's no demo of this match: Steam only keeps this much of it. The rounds and the other stats need the demo.").size(13).color(style::MUTED),
                    );
                } else if self.tab == Tab::Scoreboard || self.round.is_some() {
                    panel = panel.push(self.timeline(m, rounds, z));
                }
                c = c.push(container(panel).padding([8, 14]).width(Length::Fill).style(style::card));
                if self.tab == Tab::Duels && self.round.is_none() && !no_demo {
                    c = c.push(self.duels(m, rounds, z));
                }
                // Development only: a round's panel without hovering (TFPARSER_UI_TIP=7).
                if let Some(r) = std::env::var("TFPARSER_UI_TIP").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse::<i32>().ok()).and_then(|n| rounds.rounds.iter().find(|r| r.number == n)) {
                    c = c.push(container(round_tip(r, m, self.shown_player(m).map(|(_, p)| p))).width(TIP_W).padding([10, 12]).style(style::menu));
                }
                if let Some((detail, state)) = self.round.as_ref().and_then(|r| r.shown.as_ref()) {
                    let player = crate::movement::player_for(detail, self.movement_player, self.me);
                    c = c.push(crate::movement::view(state, detail, player, Msg::MovementPlayer));
                }
                // Fits the default window; scrolls only when there's more (a round's detail, a
                // smaller window).
                scrollable(c).direction(style::thin()).style(style::scroll).id(SCROLL).spacing(8).height(Length::Fill).into()
            }
        };
        container(body).padding([12, 24]).width(Length::Fill).height(Length::Fill).into()
    }

    fn header<'a>(&'a self, m: &'a pb::GetMatchResponse) -> Element<'a, Msg> {
        let s = m.summary.clone().unwrap_or_default();
        let when = s
            .start_time
            .as_ref()
            .and_then(|t| DateTime::<Utc>::from_timestamp(t.seconds, 0))
            .map(|t| t.with_timezone(&Local).format("%b %-d, %Y, %H:%M").to_string());
        let duration = s.duration.as_ref().map(|d| format!("{} min", (d.seconds + 30) / 60));
        // Where it was played, in words only when the mode doesn't say it: Premier, Competitive and
        // Wingman are Valve's.
        // Development only: another source's badge (TFPARSER_UI_SOURCE=2, FACEIT; 5, Gamers Club).
        let mut s = s;
        if let Some(n) = std::env::var("TFPARSER_UI_SOURCE").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse().ok()) {
            s.source = n;
        }
        let (kind, more) = crate::modebadge::name(s.source(), s.mode());
        let mut context: Vec<String> = more.map(String::from).into_iter().collect();
        context.extend(when);
        context.extend(duration);
        if s.partial {
            context.push(format!("rounds {}–{} recorded", s.first_recorded_round, s.last_recorded_round));
        }

        // One line: map and score, with the actions on the right; the details under it.
        let title = row![
            text(format::map_name(&s.map).to_uppercase()).font(style::BARLOW).size(34),
            format::score(s.own_score, s.opponent_score, s.result(), 34.0, Some(style::BARLOW)),
        ]
        .spacing(16)
        .align_y(Alignment::Center);
        let actions = row![
            button(text("Watch in CS2")).on_press_maybe(self.file().map(|_| Msg::Watch)).padding([6, 12]).style(style::primary),
            button(text("Show file")).on_press_maybe(self.file().map(|_| Msg::ShowFile)).padding([6, 12]).style(style::secondary),
            button(text("Reparse")).on_press_maybe(self.file().map(|_| Msg::Reparse)).padding([6, 12]).style(style::secondary),
        ]
        .spacing(6);
        let details = row![crate::modebadge::labeled(s.source(), s.mode(), kind), text(context.join(" · ")).color(style::SOFT)].spacing(14).align_y(Alignment::Center);
        let mut col = column![title, details].spacing(4);
        if self.file().is_none() && !self.files.is_empty() {
            col = col.push(text("The demo file isn't on this PC anymore: its stats are kept.").size(13).color(style::MUTED));
        }
        let actions = if no_demo(m) { row![] } else { actions };
        let content = container(row![col.width(Length::Fill), actions].spacing(14).align_y(Alignment::Center)).padding([4, 16]).width(Length::Fill).height(HEADER_H).align_y(Alignment::Center);
        // The map's picture behind the title, as in the match list.
        let content: Element<'a, Msg> = match crate::mapicons::header(&s.map) {
            Some(h) => {
                let picture = iced::widget::image(h).opacity(0.6_f32).width(crate::mapicons::HEADER.0).height(HEADER_H).border_radius(style::RADIUS);
                iced::widget::stack![picture, content].width(Length::Fill).height(HEADER_H).into()
            }
            None => content.into(),
        };
        container(content).width(Length::Fill).style(style::card).into()
    }

    /// The rounds as CS2's own scoreboard shows them: a row per team with the round numbers
    /// between them, the way each round ended in its winner's row, in the side's color, and a bar
    /// for each player, bright if they survived.
    fn timeline<'a>(&'a self, m: &'a pb::GetMatchResponse, r: &'a pb::ListRoundsResponse, z: &'static Sizes) -> Element<'a, Msg> {
        if r.rounds.is_empty() {
            return text("No rounds recorded.").color(style::MUTED).into();
        }
        // Regulation is twice the first half: what's after it is overtime, one score for all of it.
        let half = halftime(r);
        let after = |n: i32| r.rounds.iter().find(|x| x.number == n).map(|x| (x.own_score_after, x.opponent_score_after));
        let last = r.rounds.last().map_or(0, |x| x.number);
        let overtime = half.map(|h| 2 * h).filter(|&n| last > n);
        let scores: Vec<(i32, i32)> = match (half.and_then(after), overtime.and_then(after), after(last)) {
            (Some(a), Some(b), Some(c)) => vec![a, (b.0 - a.0, b.1 - a.1), (c.0 - b.0, c.1 - b.1)],
            _ => m.halves.iter().map(|h| (h.own, h.opponent)).collect(),
        };
        // The side your team played in a half, from any of its rounds.
        let side_in = |from: i32, to: i32| {
            r.rounds.iter().find(|x| x.number > from && x.number <= to && x.recording() != pb::RoundRecording::NotRecorded).map(own_side)
        };
        let mut halves = column![].spacing(2);
        for (i, (own, opponent)) in scores.into_iter().enumerate() {
            let h = half.unwrap_or(last);
            let side = match i {
                0 => side_in(0, h),
                1 => side_in(h, 2 * h),
                _ => None, // overtime has both
            };
            let (top, bottom) = match side {
                Some(pb::Side::Ct) => (style::CT_BRIGHT, style::T_BRIGHT),
                Some(_) => (style::T_BRIGHT, style::CT_BRIGHT),
                None => (style::SOFT, style::SOFT),
            };
            let score = |n: i32, c: Color, side: Alignment| container(text(n.to_string()).font(style::BARLOW).size(18).line_height(1.1).color(c)).width(20).align_x(side);
            halves = halves.push(
                row![
                    container(text(match i { 0 => "1st", 1 => "2nd", _ => "OT" }).font(style::BARLOW).size(14).color(style::MUTED)).width(26),
                    score(own, top, Alignment::End),
                    text(":").font(style::BARLOW).size(18).line_height(1.1).color(style::MUTED),
                    score(opponent, bottom, Alignment::Start),
                ]
                .spacing(4)
                .align_y(Alignment::Center),
            );
        }
        // Room for the kills of the best round of anyone in the match, so it stays the same when
        // another player is picked.
        let most = r.rounds.iter().flat_map(|x| &x.kills).map(|k| k.kills).max().unwrap_or(0).clamp(3, 5);
        let lane = most as f32 * (z.kill + KILL_GAP) + LANE_PAD;
        let shown = self.shown_player(m);
        let mut rounds = row![];
        let mut dividers = 0;
        for round in &r.rounds {
            rounds = rounds.push(self.round_column(round, m, half, shown, lane, z));
            if (r.breaks_after_rounds.contains(&round.number) || overtime == Some(round.number)) && round.number != last {
                dividers += 1;
                rounds = rounds.push(
                    container(container(space::vertical()).width(1).height(Length::Fill).style(|_| container::Style::default().background(style::LINE)))
                        .padding([0, 8])
                        .height(lane + LINE_H + z.half + NUMBER_H),
                );
            }
        }
        let widest = r.rounds.len() as f32 * z.round + dividers as f32 * 17.0;
        let mut left = column![container(halves).center_x(LEFT_W)];
        if let Some((_, p)) = shown {
            let in_part = |x: &&pb::RoundSummary| !self.faded(x, half, shown.is_some_and(|(top, _)| top));
            let kills: i32 = r.rounds.iter().filter(in_part).map(|x| kills_in(x, p.steam_id).0).sum();
            left = left.push(
                container(
                    column![
                        text(player_name(p)).size(13).color(style::TEXT).wrapping(text::Wrapping::None),
                        row![
                            text(if kills == 1 { "1 kill".into() } else { format!("{kills} kills") }).size(12).color(style::MUTED),
                            style::info("The rounds their team won are lit. A skull per kill; with a hole, a headshot. Click another player's row to see theirs."),
                        ]
                        .spacing(4)
                        .align_y(Alignment::Center),
                    ]
                    .align_x(Alignment::Center),
                )
                .center_x(LEFT_W)
                .padding(iced::Padding { top: 8.0, ..Default::default() })
                .clip(true),
            );
        }
        row![left, container(container(rounds).max_width(widest)).center_x(Length::Fill)].spacing(LEFT_GAP).into()
    }

    /// The player whose kills the timeline shows, and whether they're in the team on top: the one
    /// picked, or you, or in a match you didn't play the first in the list.
    fn shown_player<'a>(&self, m: &'a pb::GetMatchResponse) -> Option<(bool, &'a pb::MatchPlayer)> {
        let all = || m.teams.iter().enumerate().flat_map(|(i, t)| t.players.iter().map(move |p| (i == 0, p))).filter(|(_, p)| p.steam_id != 0);
        let find = |id: u64| all().find(|(_, p)| p.steam_id == id);
        self.picked.and_then(find).or_else(|| find(self.me)).or_else(|| all().next())
    }

    /// Whether a round isn't in the numbers shown for the team on top, or the other.
    fn faded(&self, r: &pb::RoundSummary, half: Option<i32>, top: bool) -> bool {
        let h = half.unwrap_or(i32::MAX / 2);
        let side = side_in_round(r, top);
        match self.part {
            Part::Match => false,
            Part::First => r.number > h,
            Part::Second => r.number <= h || r.number > 2 * h,
            Part::Overtime => r.number <= 2 * h,
            Part::Ct => side != pb::Side::Ct,
            Part::T => side != pb::Side::T,
        }
    }

    /// `shown`: whose kills go in the lane under the round, `lane` tall.
    fn round_column<'a>(
        &self,
        r: &'a pb::RoundSummary,
        m: &'a pb::GetMatchResponse,
        half: Option<i32>,
        shown: Option<(bool, &'a pb::MatchPlayer)>,
        lane: f32,
        z: &'static Sizes,
    ) -> Element<'a, Msg> {
        let not_recorded = r.recording() == pb::RoundRecording::NotRecorded;
        let color = |side: pb::Side| if side == pb::Side::Ct { style::CT_BRIGHT } else { style::T_BRIGHT };
        // A team's color in this round; dim in the rounds that aren't in its numbers.
        let tint = |top: bool| Color { a: if self.faded(r, half, top) { 0.22 } else { 1.0 }, ..color(side_in_round(r, top)) };
        // As CS2's "Round Performance": the picked player's kills stand on a line, and the rounds
        // their team won glow up from it, those lost red down from it. Under it, how it was won.
        let top = shown.is_none_or(|(top, _)| top);
        let won = r.won_by_perspective_team == top && !not_recorded;
        let faded = self.faded(r, half, top);
        let mine = tint(top);
        let kills: Element<'a, Msg> = match shown {
            Some((_, p)) => {
                let (kills, headshots) = kills_in(r, p.steam_id);
                column((0..kills.min(5)).rev().map(|i| kill_icon(i < headshots, mine, z.kill))).spacing(KILL_GAP).into()
            }
            None => space::vertical().height(0).into(),
        };
        let strength = if faded { 0.25 } else { 1.0 };
        let glow = move |c: Color, up: bool| {
            let angle = if up { iced::Radians(0.0) } else { iced::Radians(std::f32::consts::PI) };
            let at = |a: f32| Color { a: a * strength, ..c };
            container::Style::default().background(iced::gradient::Linear::new(angle).add_stop(0.0, at(0.34)).add_stop(0.35, at(0.14)).add_stop(1.0, at(0.02)))
        };
        let above = container(kills)
            .center_x(Length::Fill)
            .height(lane)
            .align_y(Alignment::End)
            .padding(iced::Padding { bottom: 5.0, ..Default::default() })
            .style(move |_| if won { glow(mine, true) } else { container::Style::default() });
        let line = container(space::horizontal()).width(Length::Fill).height(LINE_H).style(move |_| {
            container::Style::default().background(if not_recorded { style::LINE } else { Color { a: mine.a * 0.8, ..mine } })
        });
        let how: Element<'a, Msg> = if not_recorded { space::vertical().height(z.icon).into() } else { end_icon(r.end_reason(), tint(r.won_by_perspective_team), z.icon) };
        let below = container(how).center_x(Length::Fill).center_y(z.half).style(move |_| match (not_recorded, won) {
            (true, _) => container::Style::default(),
            (_, true) => container::Style::default().background(Color { a: 0.10 * strength, ..mine }),
            _ => glow(style::LOSS_RED, false),
        });
        let open = self.round.as_ref().is_some_and(|o| o.number == r.number);
        let hovered = self.hovered == Some(r.number);
        let number_color = match (open || hovered, not_recorded) {
            (true, _) => style::TEXT,
            (_, true) => style::MUTED,
            _ => Color { a: 0.75, ..color(r.winner_side()) },
        };
        let number = container(text(r.number.to_string()).font(style::BARLOW).size(14).color(number_color)).center_x(Length::Fill).center_y(NUMBER_H);
        let cell = container(container(column![above, line, below, number]).padding([0, 1])).width(Length::Fill).style(move |_| {
            let s = container::Style::default().border(iced::Border {
                color: if open { style::ACCENT } else { Color::TRANSPARENT },
                width: 1.0,
                radius: 4.0.into(),
            });
            if open || hovered { s.background(style::SURFACE_HIGH) } else { s }
        });
        let mut area = mouse_area(cell).on_enter(Msg::Hover(Some(r.number))).on_exit(Msg::Hover(None));
        if !not_recorded {
            area = area.on_press(Msg::Round(r.number)).interaction(iced::mouse::Interaction::Pointer);
        }
        let tip = round_tip(r, m, shown.map(|(_, p)| p));
        iced::widget::tooltip(area, container(tip).width(TIP_W).padding([10, 12]).style(style::menu), iced::widget::tooltip::Position::Top).into()
    }

    fn copy_prompt(&self) -> Element<'_, Msg> {
        let size = self.file().map(|f| super_size(f.size_bytes)).unwrap_or_default();
        container(
            column![
                text("CS2 only plays demos from its own folder."),
                text(format!(
                    "Copy this demo ({size}) to CS2's replays folder and watch it? The original stays where it is; the copy shows up in CS2's own match list too."
                ))
                .size(14)
                .color(style::MUTED),
                row![
                    button(text("Copy and watch")).on_press(Msg::CopyAndWatch).padding([8, 14]).style(style::primary),
                    button(text("Cancel")).on_press(Msg::CancelWatch).padding([8, 14]).style(style::secondary),
                ]
                .spacing(8),
            ]
            .spacing(8),
        )
        .padding(14)
        .width(Length::Fill)
        .style(style::warning)
        .into()
    }

    /// Closer together in a small window: with overtime's button it's a tight fit at 1000 wide.
    fn tabs(&self, wide: bool) -> Element<'_, Msg> {
        let tab = |label: &'static str, t: Tab| {
            let on = self.tab == t && self.round.is_none();
            style::tab(label, 15.0, on, Msg::Tab(t))
        };
        let mut r = row![tab("Scoreboard", Tab::Scoreboard), tab("Duels & trades", Tab::Duels), tab("Clutches & multikills", Tab::Clutches), tab("Aim", Tab::Aim), tab("Utility", Tab::Utility)].spacing(if wide { 24 } else { 13 });
        if let Some(OpenRound { number: n, .. }) = &self.round {
            // Clicking it again closes it, as clicking its tile does.
            r = r.push(style::tab(format!("Round {n}"), 15.0, true, Msg::Round(*n)));
        }
        // Which rounds the tables count; an open round has only itself.
        if self.round.is_none() {
            r = r.push(space::horizontal());
            let mut sides = row![].spacing(4);
            let has = |part: Part| self.data.iter().flat_map(|(m, _)| &m.teams).flat_map(|t| &t.players).any(|p| part.of(p).is_some());
            for part in [Part::Match, Part::First, Part::Second, Part::Overtime, Part::Ct, Part::T] {
                if part != Part::Match && !has(part) {
                    continue;
                }
                if part == Part::Ct {
                    sides = sides.push(space::horizontal().width(8)); // another way to split it
                }
                let b = button(text(part.name()).size(13)).on_press(Msg::Part(part)).padding([5, 10]).style(style::toggle(self.part == part));
                sides = sides.push(iced::widget::tooltip(b, container(text(part.tip()).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Top));
            }
            r = r.push(sides);
        }
        r.align_y(Alignment::Center).into()
    }

    fn team_name(&self, t: &pb::MatchTeam, m: &pb::GetMatchResponse) -> String {
        let mine = t.players.iter().any(|p| p.steam_id == self.me);
        if !t.name.is_empty() {
            t.name.clone()
        } else if mine {
            "Your team".into()
        } else if m.teams.iter().any(|t| t.players.iter().any(|p| p.steam_id == self.me)) {
            "Opponents".into()
        } else {
            match t.final_side() {
                pb::Side::Ct => "Team CT".into(),
                pb::Side::T => "Team T".into(),
                // Without the demo the sides aren't known.
                _ => format!("Team {}", if m.teams.first() == Some(t) { 1 } else { 2 }),
            }
        }
    }

    /// Both teams under one row of labels, as on CS2's scoreboard: each team's score at its left,
    /// each number in a cell of its own, in the team's color.
    fn teams<'a>(&'a self, m: &'a pb::GetMatchResponse, z: &'static Sizes) -> Element<'a, Msg> {
        let columns = self.columns();
        let labels = row(columns.iter().map(|&(label, w)| {
            // On two lines, so their info icons fit in a small window.
            let words = if matches!(
                label,
                "Flash assists" | "Utility assists" | "Nades unused" | "Clutch attempts"
            ) { label.replace(' ', "\n") } else { label.to_string() };
            let t = text(words).font(style::BARLOW).size(14).line_height(1.1).color(style::MUTED).align_x(Alignment::Center);
            let info = match label {
                "Counter-strafing" if self.part != Part::Match => Some("Only for the whole match: demos keep how many shots counted per match, not per round. Pick Full match to see it."),
                "Counter-strafing" => Some(style::COUNTER_STRAFING_TIP),
                "HS deaths" => Some(style::HS_DEATHS_TIP),
                "Clutch attempts" => Some(style::CLUTCHES_TIP),
                "Placement" => Some(style::PLACEMENT_TIP),
                "Height" => Some(style::HEIGHT_TIP),
                "To damage" => Some(style::TIME_TO_DAMAGE_TIP),
                "Swing" => Some(style::SWING_TIP),
                "Flash assists" => Some(style::FLASH_ASSISTS_TIP),
                "Team flash deaths" => Some(style::TEAM_FLASH_DEATHS_TIP),
                "Utility assists" => Some(style::UTILITY_ASSISTS_TIP),
                "Nades unused" => Some(style::UNUSED_UTILITY_TIP),
                _ => None,
            };
            let width = Length::FillPortion(w);
            match info {
                // The header's own info icon: what the stat means.
                Some(tip) => container(row![t, style::info(tip)].spacing(4).align_y(Alignment::Center)).center_x(width).into(),
                None if label == "Player" => container(t).padding([0, 6]).width(width).into(),
                None => container(t).center_x(width).into(),
            }
        }))
        .spacing(CELL_GAP)
        .align_y(Alignment::End)
        .height(LABELS_H)
        .padding(iced::Padding { bottom: 4.0, ..Default::default() });
        let labels: Element<'a, Msg> = if self.tab == Tab::Duels { self.duel_labels(columns) } else { labels.into() };
        let mut all = column![row![space::horizontal().width(LEFT_W), labels].spacing(LEFT_GAP)];
        for (i, t) in m.teams.iter().enumerate() {
            let team_color = match t.final_side() {
                pb::Side::Ct => style::CT_BRIGHT,
                pb::Side::T => style::T_BRIGHT,
                _ => style::TEXT,
            };
            // The numbers' color is the side they were played on.
            let color = match self.side_of(i == 0) {
                Some(pb::Side::Ct) => style::CT_BRIGHT,
                Some(_) => style::T_BRIGHT,
                None => team_color,
            };
            let mut left = column![
                text(t.score.to_string()).font(style::BARLOW).size(60).line_height(1.0).color(team_color),
                text(self.team_name(t, m)).font(style::BARLOW).size(18).color(team_color).wrapping(text::Wrapping::None),
            ]
            .spacing(2)
            .align_x(Alignment::Center);
            if let Some(r) = t.average_rank.as_ref().and_then(|r| crate::rankicons::view(r, 22.0, false)) {
                left = left.push(iced::widget::tooltip(r, container(text("Average rank").size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Right));
            }
            let rows = column(t.players.iter().map(|p| self.player_row(p, columns, color, z))).spacing(ROW_GAP);
            let height = team_height(t, z);
            all = all.push(row![container(left).center_x(LEFT_W).center_y(height).clip(true), rows].spacing(LEFT_GAP).height(height + TEAM_GAP));
        }
        all.into()
    }

    /// Duels & trades' labels: each group's title, with its info icon, on a bar as wide as its columns.
    fn duel_labels<'a>(&self, columns: &[(&'static str, u16)]) -> Element<'a, Msg> {
        let label = |s: &'static str, size: f32, c: Color| text(s).font(style::BARLOW).size(size).line_height(1.1).color(c).wrapping(text::Wrapping::None);
        let player = container(label("Player", 14.0, style::MUTED)).padding([0, 6]).width(Length::Fill).into();
        let names = columns[1..].iter().map(|&(s, w)| container(label(s, 14.0, style::MUTED)).center_x(Length::FillPortion(w)).clip(true).into()).collect();
        let heads = DUEL_GROUPS.iter().map(|&(title, tip, _)| {
            let head = row![label(title, 16.0, style::TEXT), style::info(tip)].spacing(6).align_y(Alignment::Center);
            container(head).center_x(Length::Fill).center_y(24).style(|_| container::Style::default().background(style::SURFACE_HIGH)).into()
        });
        container(duel_groups(columns, player, names, Some(heads.collect())).align_y(Alignment::End))
            .padding(iced::Padding { bottom: 4.0, ..Default::default() })
            .height(DUEL_LABELS_H)
            .into()
    }

    /// Who killed whom: the team on top down the side, the other across, and in each cell how
    /// often the row's player killed the column's and died to them, in the part's rounds.
    fn duels<'a>(&'a self, m: &'a pb::GetMatchResponse, r: &'a pb::ListRoundsResponse, z: &'static Sizes) -> Element<'a, Msg> {
        let [own, other] = m.teams.as_slice() else { return space::vertical().height(0).into() };
        let half = halftime(r);
        let counts = duel_counts(r.rounds.iter().filter(|x| !self.faded(x, half, true)));
        let players = |t: &'a pb::MatchTeam| t.players.iter().filter(|p| p.steam_id != 0);
        let color = |t: &pb::MatchTeam, own: bool| match self.side_of(own).unwrap_or(t.final_side()) {
            pb::Side::Ct => style::CT_BRIGHT,
            pb::Side::T => style::T_BRIGHT,
            _ => style::TEXT,
        };
        // CT vs CT takes each team's own rounds, but a duel has two sides: the top team's rounds.
        let (mine, theirs) = match self.part {
            Part::Ct => (style::CT_BRIGHT, style::T_BRIGHT),
            Part::T => (style::T_BRIGHT, style::CT_BRIGHT),
            _ => (color(own, true), color(other, false)),
        };
        let name = |p: &'a pb::MatchPlayer, color: Color| {
            let line = row![crate::avatars::view(p.steam_id, 22.0), text(player_name(p)).size(z.name).color(color).wrapping(text::Wrapping::None)].spacing(8).align_y(Alignment::Center);
            button(line).on_press(Msg::OpenPlayer(p.steam_id)).padding(0).style(player_link)
        };
        let own_name = self.team_name(own, m);
        let what = match self.part {
            Part::Match => "Every round".to_string(),
            Part::Ct => format!("{own_name}'s CT rounds"),
            Part::T => format!("{own_name}'s T rounds"),
            part => part.name().to_string(),
        };
        let labels = players(other).fold(row![container(text("Kills – deaths").font(style::BARLOW).size(14).color(style::MUTED)).padding([0, 6]).width(Length::FillPortion(9))], |l, p| {
            l.push(container(name(p, theirs)).center_x(Length::FillPortion(4)).padding([0, 4]).clip(true))
        });
        let mut grid = column![labels.spacing(CELL_GAP).height(z.row).align_y(Alignment::Center)].spacing(ROW_GAP);
        for p in players(own) {
            let you = p.steam_id == self.me;
            let fill = if you { Color { a: 0.16, ..mine } } else { Color { a: 0.035, ..Color::WHITE } };
            let mut line = row![container(name(p, mine)).padding([0, 6]).width(Length::FillPortion(9)).center_y(Length::Fill).clip(true).style(move |_| container::Style::default().background(fill))]
                .spacing(CELL_GAP)
                .height(z.row);
            for q in players(other) {
                let at = |a: u64, b: u64| counts.get(&(a, b)).copied().unwrap_or(0);
                let (won, lost) = (at(p.steam_id, q.steam_id), at(q.steam_id, p.steam_id));
                let number = if won + lost == 0 {
                    text("–").color(style::MUTED)
                } else {
                    text(format!("{won} – {lost}")).color(if won > lost { style::WIN_GREEN } else if won < lost { style::LOSS_RED } else { style::TEXT })
                };
                let tint = duel_tint(won, lost);
                let cell = container(number.font(style::BARLOW).size(z.number)).center(Length::Fill).style(move |_| container::Style::default().background(tint));
                let times = |n: i32| match n { 1 => "once".to_string(), 2 => "twice".into(), n => format!("{n} times") };
                let (a, b) = (player_name(p), player_name(q));
                let tip = match (won, lost) {
                    (0, 0) => format!("{a} and {b} never killed each other"),
                    (w, 0) => format!("{a} killed {b} {}", times(w)),
                    (0, l) => format!("{b} killed {a} {}", times(l)),
                    (w, l) => format!("{a} killed {b} {}, {b} killed {a} {}", times(w), times(l)),
                };
                line = line.push(container(iced::widget::tooltip(cell, container(text(tip).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Top)).width(Length::FillPortion(4)));
            }
            grid = grid.push(line);
        }
        let title = row![text("Who killed whom").size(16), text(what).size(13).color(style::MUTED)].spacing(10).align_y(Alignment::Center);
        container(column![title, row![space::horizontal().width(LEFT_W), grid].spacing(LEFT_GAP)].spacing(4)).padding([10, 14]).width(Length::Fill).style(style::card).into()
    }

    /// The side a team's shown numbers were played on; None for both.
    fn side_of(&self, own: bool) -> Option<pb::Side> {
        let (_, r) = self.data.as_ref()?;
        let h = halftime(r);
        let round = |from: i32, to: i32| r.rounds.iter().find(|x| x.number > from && x.number <= to && x.recording() != pb::RoundRecording::NotRecorded);
        let mine = match self.part {
            Part::Match | Part::Overtime => return None,
            Part::Ct => return Some(pb::Side::Ct),
            Part::T => return Some(pb::Side::T),
            Part::First => own_side(round(0, h?)?),
            Part::Second => own_side(round(h?, 2 * h?)?),
        };
        Some(match (own, mine) {
            (true, s) => s,
            (false, pb::Side::Ct) => pb::Side::T,
            (false, _) => pb::Side::Ct,
        })
    }

    /// The open tab's columns and their share of the width.
    fn columns(&self) -> &'static [(&'static str, u16)] {
        match self.tab {
            Tab::Scoreboard => &[
                ("Player", 5), ("Rank", 3), ("K", 1), ("D", 1), ("A", 1), ("+/–", 1), ("K/D", 1), ("ADR", 1), ("HS %", 1), ("KAST", 1), ("Swing", 2), ("MVP", 1), ("Score", 1),
            ],
            Tab::Duels => &[
                ("Player", 8), ("Kills", 3), ("Attempts", 3), ("Opportunities", 4), ("Attempts", 4), ("Success", 4), ("Opportunities", 4), ("Attempts", 4), ("Success", 4), ("Deaths", 4),
            ],
            Tab::Clutches => &[
                ("Player", 9), ("Clutch attempts", 4), ("Clutches won", 4), ("1v1 won", 3), ("1v2 won", 3), ("1v3 won", 3), ("1v4 won", 3), ("1v5 won", 3), ("2k", 2), ("3k", 2), ("4k", 2), ("5k", 2),
            ],
            // The aim stats; "–" for CS:GO.
            Tab::Aim => &[("Player", 9), ("HS %", 4), ("HS deaths", 4), ("Placement", 4), ("Height", 4), ("To damage", 4), ("Counter-strafing", 5)],
            Tab::Utility => &[
                ("Player", 11), ("Enemies flashed", 5), ("Blind time", 4), ("Flash assists", 5), ("Team flashed", 4), ("Team flash deaths", 6), ("HE dmg", 3), ("Fire dmg", 3), ("Utility assists", 5), ("Nades unused", 5),
            ],
        }
    }

    fn player_row<'a>(&self, p: &'a pb::MatchPlayer, columns: &[(&str, u16)], color: Color, z: &'static Sizes) -> Element<'a, Msg> {
        // The picked player's cells take the team's color: whose kills the rounds show, you at first.
        let picked = p.steam_id != 0 && self.data.as_ref().and_then(|(m, _)| self.shown_player(m)).is_some_and(|(_, s)| s.steam_id == p.steam_id);
        let fill = if picked { Color { a: 0.16, ..color } } else { Color { a: 0.035, ..Color::WHITE } };
        let cell = move |e: Element<'a, Msg>, w: u16| -> Element<'a, Msg> {
            container(e).center_x(Length::FillPortion(w)).center_y(Length::Fill).clip(true).style(move |_| container::Style::default().background(fill)).into()
        };
        // Without rounds in the part shown, every number is "–".
        let (stats, trade_utility, aim) = match (self.part, self.part.of(p)) {
            (Part::Match, _) => (p.stats.as_ref(), p.trade_utility.as_ref(), p.aim.as_ref()),
            (_, Some(s)) => (s.stats.as_ref(), s.trade_utility.as_ref(), s.aim.as_ref()),
            (_, None) => (None, None, None),
        };
        let played = stats.is_some();
        let s = stats.cloned().unwrap_or_default();
        let count = |n: i32| if played { n.to_string() } else { "–".into() };
        let name = player_name(p);
        let name: Element<'a, Msg> = if p.steam_id == 0 {
            text(format!("{name} (bot)")).size(z.name).color(color).into()
        } else {
            let mut line = row![crate::avatars::view(p.steam_id, 22.0), text(name).size(z.name).color(color).wrapping(text::Wrapping::None)].spacing(8).align_y(Alignment::Center);
            if p.banned {
                line = line.push(style::ban_badge(p.vac_banned));
            }
            button(line).on_press(Msg::OpenPlayer(p.steam_id)).padding(0).style(player_link).into()
        };
        // The badge at the cell's right end, so a long name can't push it out.
        let mut who = row![container(name).width(Length::Fill).clip(true)].spacing(6).align_y(Alignment::Center);
        if let Some((left, tip)) = self.data.as_ref().and_then(|(_, r)| missed_rounds(p, r)) {
            who = who.push(disconnect_badge(left, tip));
        }
        let num = |v: String, w: u16| -> Element<'a, Msg> { cell(text(v).font(style::BARLOW).size(z.number).color(color).into(), w) };
        let colored = |v: String, c: Color, w: u16| -> Element<'a, Msg> { cell(text(v).font(style::BARLOW).size(z.number).color(c).into(), w) };
        let opt = |v: Option<i32>| v.map(|v| v.to_string()).unwrap_or_else(|| "–".into());
        let mut cells: Vec<Element<'a, Msg>> = vec![cell(container(who).padding([0, 6]).width(Length::Fill).into(), columns[0].1)];
        match self.tab {
            Tab::Scoreboard => {
                let rank: Element<'a, Msg> = match p.rank.as_ref().and_then(|r| crate::rankicons::view(r, 22.0, true)) {
                    Some(r) => {
                        let mut rr = row![r].spacing(4).align_y(Alignment::Center);
                        if let Some((ch, cc)) = p.rank.as_ref().and_then(format::rank_change) {
                            rr = rr.push(text(ch).size(12).color(cc));
                        }
                        cell(rr.into(), 3)
                    }
                    None => num(String::new(), 3),
                };
                let diff = s.kills - s.deaths;
                let diff_color = if diff > 0 { style::WIN_GREEN } else if diff < 0 { style::LOSS_RED } else { style::MUTED };
                cells.extend([
                    rank,
                    num(count(s.kills), 1),
                    num(count(s.deaths), 1),
                    num(count(s.assists), 1),
                    colored(if played { format!("{diff:+}") } else { "–".into() }, diff_color, 1),
                    num(format::ratio(s.kd_ratio), 1),
                    num(format::whole(s.adr), 1),
                    num(format::pct(s.hs_pct), 1),
                    num(format::pct(s.kast_pct), 1),
                    colored(format::swing(s.swing_pct), format::swing_color(s.swing_pct), 2),
                    num(count(s.mvps), 1),
                    num(count(s.score), 1),
                ]);
            }
            Tab::Duels => {
                // One number a cell, no "6 of 8". "–": no chances, not computed yet, or
                // parsed before parser 6 (reparse).
                let pct = |n: i32, all: i32| if all > 0 { format!("{:.0}%", 100.0 * n as f64 / all as f64) } else { "–".into() };
                let trade = |f: fn(&pb::TradeUtilityStats) -> i32| trade_utility.map(f);
                // How many, and which share of the step before: attempts of opportunities, successes
                // of attempts.
                let share = |n: Option<i32>, all: Option<i32>| match (n, all) {
                    (Some(n), Some(all)) if all > 0 => format!("{n} ({})", pct(n, all)),
                    _ => "–".into(),
                };
                let kill_chances = trade(|u| u.trade_kills + u.missed_trades);
                let kill_attempts = trade(|u| u.trade_kills + u.missed_trades_attempted);
                let death_chances = trade(|u| u.traded_death_opportunities);
                let death_attempts = trade(|u| u.traded_death_attempts);
                let values = [
                    pct(s.entry_kills(), s.rounds_played),
                    pct(s.entry_kills() + s.opening_deaths(), s.rounds_played),
                    opt(kill_chances),
                    share(kill_attempts, kill_chances),
                    share(trade(|u| u.trade_kills), kill_attempts),
                    opt(death_chances),
                    share(death_attempts, death_chances),
                    share(trade(|u| u.traded_deaths), death_attempts),
                    share(trade(|u| u.untradeable_deaths), trade(|u| u.deaths)),
                ];
                let numbers = values.into_iter().zip(&columns[1..]).map(|(v, &(_, w))| num(v, w)).collect();
                return duel_groups(columns, cells.remove(0), numbers, None).height(z.row).into();
            }
            Tab::Clutches => {
                // What didn't happen is dim, so the rare ones stand out.
                let dim = |v: String, on: bool, w: u16| colored(v, if on { color } else { style::MUTED }, w);
                let at = |v: &[i32], i: usize| v.get(i).copied().unwrap_or(0);
                let all: i32 = s.clutches.iter().sum();
                let won: i32 = s.clutches_won_by_size.iter().sum();
                cells.push(dim(count(all), all > 0, 4));
                cells.push(dim(count(won), won > 0, 4));
                for i in 0..5 {
                    // "–": never in that clutch; 0: lost them.
                    let won = at(&s.clutches_won_by_size, i);
                    cells.push(dim(if at(&s.clutches, i) > 0 { won.to_string() } else { "–".into() }, won > 0, 3));
                }
                for n in [s.kills_2k, s.kills_3k, s.kills_4k, s.kills_5k] {
                    cells.push(dim(opt(n), n.unwrap_or(0) > 0, 2));
                }
            }
            Tab::Aim => {
                let pct = |v: Option<f64>| v.map(|v| format!("{v:.0}%")).unwrap_or_else(|| "–".into());
                let values = [
                    format::pct(s.hs_pct),
                    // "–" when the player never died to an enemy's gun.
                    pct(s.hs_deaths_pct),
                    // "–" for CS:GO, a match parsed before parser 9, or no encounter.
                    aim.and_then(|a| a.placement).map(|v| format!("{v:.1}°")).unwrap_or_else(|| "–".into()),
                    aim.and_then(|a| a.height).map(|v| format!("{v:.1}°")).unwrap_or_else(|| "–".into()),
                    aim.and_then(|a| a.time_to_damage_ms).map(|v| format!("{v:.0} ms")).unwrap_or_else(|| "–".into()),
                    // "–" without rifle shots, or until a match parsed before is reparsed.
                    pct(s.counter_strafing_pct),
                ];
                cells.extend(values.into_iter().zip(&columns[1..]).map(|(v, &(_, w))| num(v, w)));
            }
            Tab::Utility => {
                let u = trade_utility;
                let values = [
                    opt(s.enemies_flashed),
                    s.enemy_blind_seconds.map(|b| format!("{b:.1} s")).unwrap_or_else(|| "–".into()),
                    opt(s.flash_assists), // the game's
                    opt(s.teammates_flashed),
                    opt(u.map(|u| u.team_flash_deaths)),
                    opt(u.map(|u| u.he_damage)),
                    opt(u.map(|u| u.fire_damage)),
                    opt(u.and_then(|u| u.utility_assists)),
                    opt(u.map(|u| u.unused_utility)),
                ];
                cells.extend(values.into_iter().zip(&columns[1..]).map(|(v, &(_, w))| num(v, w)));
            }
        }
        let line = row(cells).spacing(CELL_GAP).height(z.row);
        if self.tab != Tab::Scoreboard || p.steam_id == 0 || self.data.as_ref().is_some_and(|(m, _)| no_demo(m)) {
            return line.into();
        }
        // Clicking a row shows that player's kills under the rounds; the name opens the profile.
        mouse_area(line).on_press(Msg::Pick(p.steam_id)).interaction(iced::mouse::Interaction::Pointer).into()
    }
}

/// The panel's sizes: the column at the left with the scores, a player's row, the space between
/// rows, cells and teams, and the labels.
const LEFT_W: f32 = 116.0;

/// What grows in a large window: a 1080p screen's comes first, and the small
/// sizes fit 1000 × 760.
struct Sizes {
    /// A player's row, its name and its numbers.
    row: f32,
    name: f32,
    number: f32,
    /// The part of a round with how it ended, a round's width when there's room, the icon of how it
    /// ended, and a kill.
    half: f32,
    round: f32,
    icon: f32,
    kill: f32,
}

const LARGE: Sizes = Sizes { row: 33.0, name: 16.0, number: 20.0, half: 36.0, round: 62.0, icon: 24.0, kill: 21.0 };
const SMALL: Sizes = Sizes { row: 28.0, name: 15.0, number: 18.0, half: 28.0, round: 46.0, icon: 20.0, kill: 16.0 };

const LEFT_GAP: f32 = 12.0;
const ROW_GAP: f32 = 2.0;
const CELL_GAP: f32 = 2.0;
const TEAM_GAP: f32 = 12.0;
const LABELS_H: f32 = 36.0; // two lines, for the long ones in a small window
const DUEL_LABELS_H: f32 = 48.0; // the groups' bars over the labels
/// Between Duels & trades' groups of columns, all the way down, so it's clear which belong together.
const GROUP_GAP: f32 = 14.0;

/// Duels & trades' groups: the title, what it means and how many columns.
const DUEL_GROUPS: [(&str, &str, usize); 4] =
    [("Openings", style::OPENINGS_TIP, 2), ("Trade kills", style::TRADE_KILLS_TIP, 3), ("Traded deaths", style::TRADED_DEATHS_TIP, 3), ("Isolated", style::ISOLATED_DEATHS_TIP, 1)];

/// A line of Duels & trades, its cells in their groups: the labels and every row share it, so they
/// line up. The labels also have a head over each group.
fn duel_groups<'a>(columns: &[(&str, u16)], player: Element<'a, Msg>, cells: Vec<Element<'a, Msg>>, heads: Option<Vec<Element<'a, Msg>>>) -> iced::widget::Row<'a, Msg> {
    let mut line = row![container(player).width(Length::FillPortion(columns[0].1))].spacing(GROUP_GAP);
    let (mut cells, mut widths) = (cells.into_iter(), columns[1..].iter().map(|c| c.1));
    let mut heads = heads.map(Vec::into_iter);
    for (_, _, n) in DUEL_GROUPS {
        let width = Length::FillPortion(widths.by_ref().take(n).sum());
        let group = row(cells.by_ref().take(n)).spacing(CELL_GAP);
        line = line.push(match heads.as_mut().and_then(Iterator::next) {
            Some(head) => container(column![head, group].spacing(4)).width(width),
            None => container(group).width(width),
        });
    }
    line
}

/// How often each player killed each other one, by (killer, victim).
fn duel_counts<'a>(rounds: impl Iterator<Item = &'a pb::RoundSummary>) -> std::collections::HashMap<(u64, u64), i32> {
    let mut out = std::collections::HashMap::new();
    for k in rounds.flat_map(|r| &r.kill_pairs) {
        *out.entry((k.killer_steam_id, k.victim_steam_id)).or_default() += 1;
    }
    out
}

/// A duel's cell: greener the more it was won by, redder the more it was lost by.
fn duel_tint(won: i32, lost: i32) -> Color {
    let by = (won - lost).abs().min(5) as f32;
    match won.cmp(&lost) {
        std::cmp::Ordering::Equal => Color { a: 0.035, ..Color::WHITE },
        std::cmp::Ordering::Greater => Color { a: 0.04 + 0.045 * by, ..style::WIN_GREEN },
        std::cmp::Ordering::Less => Color { a: 0.04 + 0.045 * by, ..style::LOSS_RED },
    }
}

/// Whether only the match's scoreboard is known.
fn no_demo(m: &pb::GetMatchResponse) -> bool {
    m.summary.as_ref().is_some_and(|s| s.demo_unavailable() != pb::DemoUnavailable::Unspecified)
}

/// A team's height in the panel; at least the score's, for Wingman.
fn team_height(t: &pb::MatchTeam, z: &Sizes) -> f32 {
    let n = t.players.len() as f32;
    (n * (z.row + ROW_GAP) - ROW_GAP).max(108.0)
}

/// The line the kills stand on, and the round numbers at the bottom.
const LINE_H: f32 = 2.0;
const NUMBER_H: f32 = 18.0;
/// The space between two kills in a round, and around them.
const KILL_GAP: f32 = 2.0;
const LANE_PAD: f32 = 12.0;
/// The panel over a round.
const TIP_W: f32 = 270.0;

/// The side a team played in a round.
fn side_in_round(r: &pb::RoundSummary, top: bool) -> pb::Side {
    match own_side(r) {
        s if top => s,
        pb::Side::Ct => pb::Side::T,
        _ => pb::Side::Ct,
    }
}

/// A player's kills in a round, and how many were headshots.
fn kills_in(r: &pb::RoundSummary, id: u64) -> (i32, i32) {
    r.kills.iter().find(|k| k.steam_id == id).map_or((0, 0), |k| (k.kills, k.headshots.min(k.kills)))
}

fn player_name(p: &pb::MatchPlayer) -> String {
    p.name.as_ref().map(format::player).unwrap_or_default()
}

/// The recorded rounds a player missed: whether they were gone at the end, and what the badge's tip
/// says. None for a player of every round, or a bot.
fn missed_rounds(p: &pb::MatchPlayer, r: &pb::ListRoundsResponse) -> Option<(bool, String)> {
    let recorded: Vec<i32> = r.rounds.iter().filter(|x| x.recording() != pb::RoundRecording::NotRecorded).map(|x| x.number).collect();
    let played = |n: i32| p.played_rounds.iter().any(|x| x.first <= n && n <= x.last);
    let missed: Vec<i32> = recorded.iter().copied().filter(|&n| !played(n)).collect();
    if p.steam_id == 0 || missed.is_empty() {
        return None;
    }
    let Some(last) = recorded.iter().copied().filter(|&n| played(n)).max() else {
        return Some((true, "Disconnected before the first round\nPlayed no rounds".into()));
    };
    let left = recorded.last().is_some_and(|&n| n > last);
    let first = recorded.iter().copied().find(|&n| played(n)).unwrap_or(last);
    let what = if left {
        format!("Disconnected: gone after round {last}")
    } else if missed.iter().all(|&n| n < first) {
        format!("Joined late, in round {first}")
    } else {
        "Disconnected and came back".into()
    };
    // The missed rounds as ranges, "5–8, 12".
    let mut ranges: Vec<(i32, i32)> = Vec::new();
    for n in &missed {
        match ranges.last_mut() {
            Some((_, to)) if *to + 1 == *n => *to = *n,
            _ => ranges.push((*n, *n)),
        }
    }
    let ranges: Vec<String> = ranges.iter().map(|(a, b)| if a == b { a.to_string() } else { format!("{a}–{b}") }).collect();
    let word = if missed.len() == 1 { "round" } else { "rounds" };
    Some((left, format!("{what}\nPlayed {} of {} rounds, missed {word} {}", recorded.len() - missed.len(), recorded.len(), ranges.join(", "))))
}

/// A disconnected player's badge, CS2's icon: red when they were gone at the end, gray when not.
fn disconnect_badge<'a>(left: bool, tip: String) -> Element<'a, Msg> {
    let color = if left { style::LOSS_RED } else { style::MUTED };
    let icon: Element<'a, Msg> = if crate::weaponicons::has("disconnect") {
        crate::weaponicons::view("disconnect", 15.0, 15.0, color)
    } else {
        text("DC").font(style::BARLOW).size(12).color(color).into()
    };
    let badge = container(icon).padding([2, 5]).style(move |_| container::Style {
        background: Some(Color { a: 0.16, ..color }.into()),
        border: iced::Border { radius: 3.0.into(), ..Default::default() },
        ..Default::default()
    });
    iced::widget::tooltip(badge, container(text(tip).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Right).into()
}

/// A kill: CS2's skull, the one with a hole for a headshot. The skull means only this: a round won
/// by elimination has CS2's cross. Without CS2: a dot, and a ring for a headshot.
fn kill_icon<'a>(headshot: bool, color: Color, size: f32) -> Element<'a, Msg> {
    let icon = if headshot { "ui_kill_headshot" } else { "ui_kill" };
    if crate::weaponicons::has(icon) {
        return crate::weaponicons::view(icon, size, size, color);
    }
    let dot = container(space::horizontal()).width(9).height(9).style(move |_| container::Style {
        background: (!headshot).then(|| color.into()),
        border: iced::Border { color, width: 2.0, radius: 4.5.into() },
        ..Default::default()
    });
    container(dot).center_x(size).center_y(size).into()
}

/// How a round ended: CS2's icon, or without CS2 a character.
fn end_icon<'a>(why: pb::RoundEndReason, color: Color, size: f32) -> Element<'a, Msg> {
    let (icon, plain) = match why {
        pb::RoundEndReason::Elimination => ("ui_elimination", "✕"),
        pb::RoundEndReason::BombExploded => ("ui_bomb", "💣"),
        pb::RoundEndReason::BombDefused => ("ui_defused", "✂"),
        pb::RoundEndReason::TimeRanOut => ("ui_time", "⏱"),
        pb::RoundEndReason::Surrender => ("", "🏳"),
        _ => ("", "•"),
    };
    if crate::weaponicons::has(icon) {
        return crate::weaponicons::view(icon, size, size, color);
    }
    container(text(plain).size(15).color(color)).center_y(size).into()
}

fn buy(b: pb::BuyType) -> &'static str {
    match b {
        pb::BuyType::Pistol => "pistol",
        pb::BuyType::Eco => "eco",
        pb::BuyType::Force => "force buy",
        pb::BuyType::Full => "full buy",
        pb::BuyType::Unspecified => "unknown",
    }
}

/// The panel over a round: its number and the score after it, how it was won, each team's buy and
/// who survived, and the picked player's kills.
fn round_tip<'a>(r: &'a pb::RoundSummary, m: &'a pb::GetMatchResponse, shown: Option<&'a pb::MatchPlayer>) -> Element<'a, Msg> {
    let title = text(format!("Round {}", r.number)).font(style::BARLOW).size(20);
    if r.recording() == pb::RoundRecording::NotRecorded {
        return column![title, text("Before the recording started").size(13).color(style::MUTED)].spacing(4).into();
    }
    let color = |top: bool| if side_in_round(r, top) == pb::Side::Ct { style::CT_BRIGHT } else { style::T_BRIGHT };
    let number = |n: i32, top: bool| text(n.to_string()).font(style::BARLOW).size(20).color(color(top));
    let head = row![
        title,
        space::horizontal(),
        number(r.own_score_after, true),
        text(":").font(style::BARLOW).size(20).color(style::MUTED),
        number(r.opponent_score_after, false),
    ]
    .spacing(4)
    .align_y(Alignment::Center);
    let top_won = r.won_by_perspective_team;
    let side = if r.winner_side() == pb::Side::Ct { "CT" } else { "T" };
    let how = match r.end_reason() {
        pb::RoundEndReason::Elimination => format!("{side} won by elimination"),
        pb::RoundEndReason::BombExploded => format!("{side} won, the bomb exploded"),
        pb::RoundEndReason::BombDefused => format!("{side} won, bomb defused"),
        pb::RoundEndReason::TimeRanOut => format!("{side} won, time ran out"),
        pb::RoundEndReason::Surrender => format!("{side} won by surrender"),
        _ => format!("{side} won"),
    };
    let how = row![end_icon(r.end_reason(), color(top_won), SMALL.icon), text(how).size(14).color(color(top_won))].spacing(8).align_y(Alignment::Center);
    let line = || container(space::horizontal()).width(Length::Fill).height(1).style(|_| container::Style::default().background(style::LINE));

    // A team: its side and buy, a bar per player, lit for the living, and their names.
    let team = |top: bool| -> Element<'a, Msg> {
        let c = color(top);
        let players: Vec<&pb::MatchPlayer> = m.teams.get(usize::from(!top)).map(|t| t.players.iter().filter(|p| p.steam_id != 0).collect()).unwrap_or_default();
        let alive: Vec<String> = players.iter().filter(|p| r.survivors.contains(&p.steam_id)).map(|p| player_name(p)).collect();
        let size = players.len().min(5).max(alive.len());
        let bars = row((0..size).map(|i| {
            let c = if i < alive.len() { c } else { Color { a: 0.12, ..Color::WHITE } };
            container(space::horizontal()).width(14).height(4).style(move |_| container::Style::default().background(c).border(iced::Border { radius: 1.0.into(), ..Default::default() })).into()
        }))
        .spacing(3);
        let side = if side_in_round(r, top) == pb::Side::Ct { "CT" } else { "T" };
        let mut bought = buy(if top { r.own_buy() } else { r.opponent_buy() }).to_string();
        bought[..1].make_ascii_uppercase();
        let names = if alive.is_empty() { "No survivors".to_string() } else { alive.join(", ") };
        column![
            row![
                container(text(side).font(style::BARLOW).size(16).color(c)).width(20),
                text(bought).size(13).color(style::TEXT),
                space::horizontal(),
                bars,
            ]
            .spacing(6)
            .align_y(Alignment::Center),
            container(text(names).size(12).color(style::MUTED)).padding(iced::Padding { left: 26.0, ..Default::default() }),
        ]
        .spacing(2)
        .into()
    };
    let mut c = column![head, how, line(), team(true), team(false)].spacing(8);
    if let Some(p) = shown {
        let (kills, headshots) = kills_in(r, p.steam_id);
        let count: Element<'a, Msg> = if kills == 0 {
            text("No kills").size(13).color(style::MUTED).into()
        } else {
            let top = m.teams.first().is_some_and(|t| t.players.iter().any(|x| x.steam_id == p.steam_id));
            row((0..kills).map(|i| kill_icon(i < headshots, color(top), SMALL.kill))).spacing(KILL_GAP).into()
        };
        c = c.push(line());
        c = c.push(row![container(text(player_name(p)).size(13).wrapping(text::Wrapping::None)).width(Length::Fill).clip(true), count].spacing(8).align_y(Alignment::Center));
    }
    if r.recording() == pb::RoundRecording::Partial {
        c = c.push(text("Partly recorded").size(12).color(style::MUTED));
    }
    c.into()
}

enum Watch {
    /// Play this path, relative to CS2's game/csgo folder.
    Play(String),
    /// The demo is elsewhere: copy it first.
    Copy(PathBuf),
    Unavailable(String),
}

/// CS2's Steam app ID and the console command that plays a demo.
fn launch(relative: &str) -> String {
    // The quoted path survives spaces; Steam passes "+playdemo <path>" on to the game.
    let arg: String = format!("+playdemo \"{relative}\"")
        .chars()
        .map(|c| match c {
            ' ' => "%20".to_string(),
            '"' => "%22".to_string(),
            c => c.to_string(),
        })
        .collect();
    match open::that_detached(format!("steam://rungame/730/76561202255233023/{arg}")) {
        Ok(()) => "Starting CS2 with the demo…".into(),
        Err(_) => "Couldn't start CS2: is Steam installed?".into(),
    }
}

/// Copies a demo into CS2's replays folder (keeping a same-sized copy already there) and returns
/// its path relative to game/csgo.
fn copy_into_replays(src: &Path, cs2: &Path) -> Result<String, String> {
    let name = src.file_name().ok_or("no file name")?;
    let replays = cs2.join("replays");
    std::fs::create_dir_all(&replays).map_err(|e| e.to_string())?;
    let dst = replays.join(name);
    let size = std::fs::metadata(src).map_err(|e| e.to_string())?.len();
    if std::fs::metadata(&dst).map(|m| m.len()).ok() != Some(size) {
        let tmp = dst.with_extension("dem.part");
        std::fs::copy(src, &tmp).map_err(|e| e.to_string())?;
        std::fs::rename(&tmp, &dst).map_err(|e| e.to_string())?;
    }
    Ok(format!("replays/{}", name.to_string_lossy()))
}

fn super_size(bytes: i64) -> String {
    format!("{:.0} MB", bytes as f64 / 1e6)
}

/// A player's name in a scoreboard: plain text that opens their profile.
fn player_link(_: &iced::Theme, status: button::Status) -> button::Style {
    let text_color = if matches!(status, button::Status::Hovered | button::Status::Pressed) { style::SOFT } else { style::TEXT };
    button::Style { text_color, ..button::Style::default() }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Going to another round keeps the one before on screen until the new one is in, all at once.
    #[test]
    fn rounds_change_at_once() {
        use crate::movement::State;
        let detail = |n: i32| pb::GetRoundResponse { summary: Some(pb::RoundSummary { number: n, ..Default::default() }), ..Default::default() };
        let on_screen = |o: &OpenRound| o.shown.as_ref().map(|(d, m)| (d.summary.as_ref().unwrap().number, matches!(m, State::Loaded(_))));
        let loaded = || Some(State::Loaded(Default::default()));

        // The first one: the detail waits for the chart, but not for long.
        let mut o = OpenRound::new(3, None);
        o.detail = Some(detail(3));
        o.settle();
        assert_eq!(on_screen(&o), None);
        o.waited = true;
        o.settle();
        assert_eq!(on_screen(&o), Some((3, false)));
        o.movement = loaded();
        o.settle();
        assert_eq!(on_screen(&o), Some((3, true)));

        // The next: round 3 stays, whichever part comes first, then everything is round 4's.
        let mut o = OpenRound::new(4, Some(o));
        o.movement = loaded();
        o.settle();
        assert_eq!(on_screen(&o), Some((3, true)));
        o.detail = Some(detail(4));
        o.settle();
        assert_eq!(on_screen(&o), Some((4, true)));

        // One skipped before it came in: the last one shown stays.
        let o = OpenRound::new(6, Some(OpenRound::new(5, Some(o))));
        assert_eq!(on_screen(&o), Some((4, true)));
    }

    #[test]
    fn duels_are_counted() {
        let round = |pairs: &[(u64, u64)]| pb::RoundSummary {
            kill_pairs: pairs.iter().map(|&(killer_steam_id, victim_steam_id)| pb::KillPair { killer_steam_id, victim_steam_id }).collect(),
            ..Default::default()
        };
        let rounds = [round(&[(1, 6), (7, 1)]), round(&[(1, 6)]), round(&[(6, 1)])];
        let all = duel_counts(rounds.iter());
        assert_eq!((all[&(1, 6)], all[&(6, 1)], all[&(7, 1)], all.get(&(1, 7))), (2, 1, 1, None));
        assert_eq!(duel_counts(rounds.iter().skip(1))[&(1, 6)], 1);
    }

    #[test]
    fn missed_rounds_say_how() {
        let rounds = |from: i32, to: i32| pb::ListRoundsResponse {
            rounds: (1..=to)
                .map(|n| {
                    let mut r = pb::RoundSummary { number: n, ..Default::default() };
                    r.set_recording(if n < from { pb::RoundRecording::NotRecorded } else { pb::RoundRecording::Full });
                    r
                })
                .collect(),
            ..Default::default()
        };
        let player = |ranges: &[(i32, i32)]| pb::MatchPlayer {
            steam_id: 1,
            played_rounds: ranges.iter().map(|&(first, last)| pb::RoundRange { first, last }).collect(),
            ..Default::default()
        };
        let all = rounds(1, 20);
        assert_eq!(missed_rounds(&player(&[(1, 20)]), &all), None);
        // Rounds before the recording started aren't missed.
        assert_eq!(missed_rounds(&player(&[(5, 20)]), &rounds(5, 20)), None);
        let tip = |ranges: &[(i32, i32)]| missed_rounds(&player(ranges), &all).unwrap();
        assert_eq!(tip(&[(1, 14)]), (true, "Disconnected: gone after round 14\nPlayed 14 of 20 rounds, missed rounds 15–20".into()));
        assert_eq!(tip(&[(1, 4), (9, 11), (13, 20)]), (false, "Disconnected and came back\nPlayed 15 of 20 rounds, missed rounds 5–8, 12".into()));
        assert_eq!(tip(&[(2, 20)]), (false, "Joined late, in round 2\nPlayed 19 of 20 rounds, missed round 1".into()));
        assert!(tip(&[]).0);
    }
}
