//! A player's profile: their key stats and the period buttons, the row of filter
//! dropdowns (each set one shows its values with an ✕), and their matches below, in pages of
//! as many rows as fit (no scrolling). Period and filters apply to both the stats and the list,
//! through the one MatchFilter. The "Viewing as" player's profile is the main window (Home); another
//! player's adds their past names, "you and them" and their Steam profile link.

use std::time::Duration;

use chrono::{Datelike, Local, NaiveDate, TimeZone, Utc};
use iced::widget::{button, checkbox, column, container, row, text, text_input};
use iced::{Alignment, Color, Element, Length, Task};

use crate::client;
use crate::format;
use crate::rpc::pb;
use crate::icons::{Icon, icon};
use crate::style;

use pb::Period;
use pb::match_sort::Field as SortField;

/// A match row's height and the gap between rows: every row is the same height, so a page holds
/// exactly the rows that fit.
const ROW_H: f32 = 50.0;
const ROW_GAP: f32 = 4.0;
/// The page controls under the list.
const PAGER_H: f32 = 36.0;

/// The Period menu's quick periods; the current Premier season is among the seasons above them.
const PERIODS: [(Period, &str); 6] = [
    (Period::Recent, "Last 10 matches"),
    (Period::ThisWeek, "This week"),
    (Period::ThisMonth, "This month"),
    (Period::ThisYear, "This year"),
    (Period::Last12Months, "Last 12 months"),
    (Period::AllTime, "All time"),
];

/// What the Maps tab's cards can be sorted by.
const SORTS: [(MapColumn, &str); 11] = [
    (MapColumn::Matches, "Matches"),
    (MapColumn::WinPct, "Win %"),
    (MapColumn::CtPct, "CT rounds won"),
    (MapColumn::TPct, "T rounds won"),
    (MapColumn::Kd, "K/D"),
    (MapColumn::Adr, "ADR"),
    (MapColumn::Hs, "HS %"),
    (MapColumn::Kast, "KAST"),
    (MapColumn::Swing, "Swing"),
    (MapColumn::Mmr, "MMR"),
    (MapColumn::Map, "Name"),
];

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Dropdown {
    /// The Maps tab's order.
    Sort,
    Map,
    Mode,
    Source,
    Demo,
    /// Played with: teammates, and solo queue.
    With,
    /// Played against: opponents (its own filter, not a side switch).
    Against,
    /// The Period button's menu: Premier seasons, quick periods and custom dates.
    Period,
}

#[derive(Debug, Clone)]
pub enum Msg {
    Player(client::Result<pb::GetPlayerResponse>),
    /// The filter options, for the game they were asked for.
    Options(pb::Game, client::Result<pb::ListFilterOptionsResponse>),
    /// The game toggle.
    Game(pb::Game),
    /// The Activity tab's "Both games" (true) or the filter's game only.
    ActivityBoth(bool),
    Stats(u64, client::Result<pb::GetPlayerStatsResponse>),
    /// Rows from this position of the list.
    Page(u64, usize, client::Result<pb::ListMatchesResponse>),
    /// Go to this page of the list (0 is the first).
    /// Show the page starting at this row: the matches, the Maps tab, the Teammates tab.
    GoTo(usize),
    MatesGoTo(usize),
    /// The window was resized: fetch rows if more fit now.
    CheckRange,
    Period(Period),
    /// A numbered Premier season from the Period menu.
    Season(i32),
    Open(Dropdown),
    /// Close the open menu: Esc or a click outside it.
    Dismiss,
    Clear(Dropdown),
    ClearAll,
    Map(String, bool),
    Mode(pb::GameMode, bool),
    Source(pb::MatchSource, bool),
    Demos(pb::DemoFilter),
    WithQuery(String),
    WithFound(String, client::Result<Vec<pb::PlayerSummary>>),
    /// Pick a player in "Played with": as a teammate (true) or an opponent.
    AddWith(pb::PlayerSummary, bool),
    RemoveWith(u64),
    /// Typing in the From and To fields: applied as soon as both are valid dates.
    DateFrom(String),
    DateTo(String),
    /// Enter in either field: applied, or an error said.
    ApplyDates,
    Sort(SortField),
    Refresh,
    HeadToHead(u64, client::Result<pb::GetHeadToHeadResponse>),
    SteamProfile,
    Redraw,
    Tab(Tab),
    /// The own profile's Banned tab.
    Banned(u64, client::Result<pb::GetBannedPlayersResponse>),
    SortBanned(BanColumn),
    /// Whether the Banned tab also lists the players unbanned since.
    ShowUnbanned(bool),
    BannedGoTo(usize),
    /// Handled by the navigation: open a banned player's profile on all their matches, whatever
    /// this profile's filters (a Banned row with several demos).
    OpenBannedPlayer(u64),
    Maps(u64, client::Result<Vec<pb::MapStats>>),
    SortMaps(MapColumn),
    /// A row of the Maps tab: filter the matches to that map.
    OpenMap(String),
    Teammates(u64, client::Result<pb::GetTeammatesResponse>),
    /// The Weapons tab: its data, and its own buttons.
    WeaponStats(u64, client::Result<pb::GetWeaponStatsResponse>),
    Weapons(crate::weapons::Msg),
    Compare(crate::compare::Msg),
    /// Every dated match, for the activity tracker.
    Activity(client::Result<pb::GetActivityResponse>),
    /// A day clicked in the Activity tab: its matches.
    ShowDay(NaiveDate),
    /// "Solo queue" in the Played with panel.
    Solo(bool),
    /// The Played with panel's suggestions: the teammates with the most demos together lately.
    Suggested(client::Result<pb::GetTeammatesResponse>),
    /// A row of the Teammates tab: filter to matches with them (None: the solo row).
    OpenTeammate(Option<pb::PlayerSummary>),
    HideTeammate(u64, bool),
    TeammateHidden(client::Result<()>),
    /// "Try again" on a match whose demo failed to download, and the daemon's answer.
    TryAgain(String),
    TriedAgain(String, client::Result<()>),
    /// Handled by the navigation: open this match.
    OpenMatch(String),
    /// The side panel (identity, stats, map chart).
    Panel(crate::summary::Msg),
}

/// The profile's tabs: the match list, per-map results and teammates over the same matches, and
/// on the own profile the players banned after a demo in the library.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Tab {
    Matches,
    Maps,
    Weapons,
    Teammates,
    /// Every match as a calendar.
    Activity,
    /// Players side by side, you first.
    Compare,
    Banned,
}

impl Tab {
    fn name(self) -> &'static str {
        match self {
            Tab::Matches => "Matches",
            Tab::Maps => "Maps",
            Tab::Weapons => "Weapons",
            Tab::Teammates => "Teammates",
            Tab::Activity => "Activity",
            Tab::Compare => "Compare",
            Tab::Banned => "Banned",
        }
    }
}

/// The Banned tab's columns.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum BanColumn {
    BannedOn,
    Player,
    Ban,
    LastSeen,
    TimeToBan,
    Matches,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum MapColumn {
    Map,
    Matches,
    WinPct,
    CtPct,
    TPct,
    Kd,
    Adr,
    Hs,
    Kast,
    Swing,
    Mmr,
}

/// A player in the "played with" filter, as a teammate or an opponent.
#[derive(Debug, Clone, PartialEq)]
struct With {
    id: u64,
    name: String,
    teammate: bool,
}

#[derive(Debug, Default, Clone, PartialEq)]
struct Filter {
    period: Option<Period>,
    /// A numbered Premier season; replaces the period while set.
    season: Option<i32>,
    /// Inclusive local dates; replaces the season and the period while set.
    dates: Option<(NaiveDate, NaiveDate)>,
    maps: Vec<String>,
    modes: Vec<pb::GameMode>,
    sources: Vec<pb::MatchSource>,
    /// All matches (Unspecified), only the ones with their demo, or only the ones without.
    demos: pb::DemoFilter,
    with: Vec<With>,
    /// "Solo queue": none of the regular teammates on the player's team.
    solo: bool,
    /// One game, never both: CS2 by default, CS:GO for a player with no CS2 matches.
    game: pb::Game,
}

impl Filter {
    fn any(&self) -> bool {
        self.dates.is_some()
            || !self.maps.is_empty()
            || !self.modes.is_empty()
            || !self.sources.is_empty()
            || self.demos != pb::DemoFilter::Unspecified
            || !self.with.is_empty()
            || self.solo
    }

    fn to_pb(&self) -> pb::MatchFilter {
        let range = match (self.dates, self.period) {
            (Some((from, to)), _) => {
                let ts = |d: NaiveDate| {
                    let t = Local
                        .from_local_datetime(&d.and_hms_opt(0, 0, 0).expect("midnight"))
                        .earliest()
                        .map(|t| t.timestamp())
                        .unwrap_or_default();
                    prost_types::Timestamp { seconds: t, nanos: 0 }
                };
                Some(pb::match_filter::Range::DateRange(pb::DateRange {
                    start: Some(ts(from)),
                    end: Some(ts(to.succ_opt().unwrap_or(to))),
                }))
            }
            (None, _) if self.season.is_some() => self.season.map(pb::match_filter::Range::PremierSeason),
            (None, Some(p)) => Some(pb::match_filter::Range::Period(p as i32)),
            (None, None) => None,
        };
        pb::MatchFilter {
            range,
            time_zone: iana_time_zone::get_timezone().unwrap_or_default(),
            played_with: self.with.iter().filter(|w| w.teammate).map(|w| w.id).collect(),
            played_against: self.with.iter().filter(|w| !w.teammate).map(|w| w.id).collect(),
            maps: self.maps.clone(),
            sources: self.sources.iter().map(|&s| s as i32).collect(),
            modes: self.modes.iter().map(|&m| m as i32).collect(),
            with_banned_players: false, // the Banned tab replaced this filter
            solo_queue: self.solo,
            demos: self.demos as i32,
            game: self.game as i32,
        }
    }
}

/// What a profile is showing, for back and forward: everything the user can change about it,
/// but not the data, nor what's only open or typed for a moment (menus, searches).
#[derive(Debug, Clone, PartialEq)]
pub struct View {
    tab: Tab,
    filter: Filter,
    sort: (SortField, bool),
    first: usize,
    mate_first: usize,
    ban_first: usize,
    ban_sort: (BanColumn, bool),
    ban_lifted: bool,
    map_sort: (MapColumn, bool),
    activity_both: bool,
    weapons: crate::weapons::View,
    compare: crate::compare::View,
}

impl View {
    /// What going from here to `to` changes, for the buttons' tips.
    pub fn change(&self, to: &View) -> String {
        if self.tab != to.tab {
            format!("the {} tab", to.tab.name())
        } else if self.filter != to.filter {
            "the other filters".into()
        } else if self.ban_lifted != to.ban_lifted {
            if to.ban_lifted { "with the unbanned players" } else { "without the unbanned players" }.into()
        } else if (self.sort, self.map_sort, self.ban_sort) != (to.sort, to.map_sort, to.ban_sort) {
            "the other order".into()
        } else if (self.first, self.mate_first, self.ban_first) != (to.first, to.mate_first, to.ban_first) {
            "the other page".into()
        } else {
            "the other view".into()
        }
    }
}

pub struct Profile {
    /// Whose profile this is.
    subject: u64,
    /// The side panel: who they are, their stats, the map chart.
    pub panel: crate::summary::Panel,
    /// The "Viewing as" player.
    me: u64,
    player: Option<pb::GetPlayerResponse>,
    options: Option<pb::ListFilterOptionsResponse>,
    stats: Option<pb::GetPlayerStatsResponse>,
    filter: Filter,
    sort: (SortField, bool),
    /// Fetched rows of the list, starting at `cache_start`.
    rows: Vec<pb::MatchSummary>,
    cache_start: usize,
    /// All the rows matching the filter.
    total: usize,
    /// The first row on screen: resizing keeps it there.
    first: usize,
    /// How many rows fit, measured when the list is laid out.
    fit: std::cell::Cell<usize>,
    loading: bool,
    loaded: bool,
    /// Bumped on every filter or sort change; answers for an older one are dropped.
    generation: u64,
    open: Option<Dropdown>,
    with_query: String,
    with_found: Vec<pb::PlayerSummary>,
    /// Suggested in Played with: the teammates with the most matches with
    /// their demo together in the last SUGGEST_DAYS days, most first.
    suggested: Vec<pb::TeammateStats>,
    date_from: String,
    date_to: String,
    date_error: Option<String>,
    /// The From and To fields hold the user's typing, not the selection's dates.
    dates_typed: bool,
    refresh_pending: bool,
    /// Matches asked to be tried again: None while it's being tried, or why it couldn't start.
    /// Cleared when the list refreshes with the outcome.
    retrying: std::collections::HashMap<String, Option<String>>,
    /// Expired matches checked again ("Check again") since the list last refreshed with them: still
    /// expired, the row says Valve doesn't have the demo.
    checked: std::collections::HashSet<String>,
    error: Option<String>,
    head_to_head: Option<pb::GetHeadToHeadResponse>,
    tab: Tab,
    maps: Option<Vec<pb::MapStats>>,
    weapons: crate::weapons::Weapons,
    compare: crate::compare::Compare,
    activity: crate::calendar::Activity,
    /// Every dated match, both games, and whether the calendar shows both (by default).
    activity_matches: Vec<pb::ActivityMatch>,
    activity_both: bool,
    /// The options were checked once for a player without CS2 matches.
    game_checked: bool,
    teammates: Option<pb::GetTeammatesResponse>,
    /// The Banned tab's players (own profile only), its order (column, descending) and first row.
    banned: Option<Vec<pb::BannedPlayer>>,
    /// Those whose ban was lifted, and whether the tab lists them too.
    unbanned: Vec<pb::BannedPlayer>,
    ban_lifted: bool,
    /// The ban checks' status, for the Banned tab's status line.
    ban_sync: Option<pb::BanSyncStatus>,
    ban_sort: (BanColumn, bool),
    ban_first: usize,
    /// The Maps tab's order: column and descending.
    map_sort: (MapColumn, bool),
    /// The first row on screen in the Teammates tab.
    mate_first: usize,
    /// Development only: open this row once the list is loaded (TFPARSER_UI_MATCH).
    open_row: Option<usize>,
}

impl Profile {
    /// A profile on the current Premier season, or on all time with `all_time` (a banned player's,
    /// opened from the Banned tab).
    pub fn new(subject: u64, me: u64, all_time: bool) -> (Self, Task<Msg>) {
        let (panel, panel_task) = crate::summary::Panel::new(subject);
        let mut h = Profile {
            subject,
            panel,
            me,
            player: None,
            options: None,
            stats: None,
            // The current Premier season by default.
            filter: Filter {
                period: Some(if all_time { Period::AllTime } else { Period::ThisPremierSeason }),
                game: pb::Game::Cs2,
                ..Filter::default()
            },
            sort: (SortField::Date, false),
            rows: Vec::new(),
            cache_start: 0,
            total: 0,
            first: 0,
            fit: std::cell::Cell::new(10),
            loading: false,
            loaded: false,
            generation: 0,
            open: None,
            with_query: String::new(),
            with_found: Vec::new(),
            suggested: Vec::new(),
            date_from: String::new(),
            date_to: String::new(),
            date_error: None,
            dates_typed: false,
            refresh_pending: false,
            retrying: Default::default(),
            checked: Default::default(),
            error: None,
            head_to_head: None,
            tab: Tab::Matches,
            maps: None,
            weapons: Default::default(),
            compare: crate::compare::Compare::new(subject, me),
            activity: Default::default(),
            activity_matches: Vec::new(),
            activity_both: true,
            game_checked: false,
            teammates: None,
            banned: None,
            unbanned: Vec::new(),
            ban_lifted: cfg!(debug_assertions) && std::env::var("TFPARSER_UI_BANNED").is_ok_and(|v| v == "unbanned"),
            ban_sync: None,
            ban_sort: (BanColumn::BannedOn, true),
            ban_first: 0,
            map_sort: (MapColumn::Matches, true),
            mate_first: 0,
            open_row: None,
        };
        let player = Task::perform(
            async move { Ok(client::players().get_player(pb::GetPlayerRequest { steam_id: subject }).await?.into_inner()) },
            Msg::Player,
        );
        // Development only: open a filter's panel (0 Map, 1 Mode, 2 Source, 3 Played with, 4 Demo,
        // 5 Period, 6 Played against, 7 the Maps tab's Sort by) for screenshots; TFPARSER_UI_SEASON picks a numbered season.
        if cfg!(debug_assertions) {
            const ALL: [Dropdown; 8] =
                [Dropdown::Map, Dropdown::Mode, Dropdown::Source, Dropdown::With, Dropdown::Demo, Dropdown::Period, Dropdown::Against, Dropdown::Sort];
            h.filter.season = std::env::var("TFPARSER_UI_SEASON").ok().and_then(|v| v.parse().ok());
            if let Ok(d) = std::env::var("TFPARSER_UI_DEMOS") {
                h.filter.demos = match d.as_str() {
                    "failed" => pb::DemoFilter::DownloadFailed,
                    "expired" => pb::DemoFilter::Expired,
                    "history" => pb::DemoFilter::HistoryOnly,
                    "unavailable" => pb::DemoFilter::Unavailable,
                    _ => pb::DemoFilter::Available,
                };
            }
            if std::env::var_os("TFPARSER_UI_BANNED").is_some() {
                h.tab = Tab::Banned;
            }
            if std::env::var_os("TFPARSER_UI_MAPS").is_some() {
                h.tab = Tab::Maps;
            }
            if std::env::var_os("TFPARSER_UI_TEAMMATES").is_some() {
                h.tab = Tab::Teammates;
            }
            if std::env::var_os("TFPARSER_UI_WEAPONS").is_some() {
                h.tab = Tab::Weapons;
            }
            if std::env::var_os("TFPARSER_UI_ACTIVITY").is_some() {
                h.tab = Tab::Activity;
            }
            // The Compare tab (TFPARSER_UI_COMPARE=section), with players added as id:name,id:name
            // (TFPARSER_UI_COMPARE_ADD).
            if std::env::var_os("TFPARSER_UI_COMPARE").is_some() {
                h.tab = Tab::Compare;
                for w in std::env::var("TFPARSER_UI_COMPARE_ADD").unwrap_or_default().split(',').filter(|w| !w.is_empty()) {
                    let (id, name) = w.split_once(':').unwrap_or((w, w));
                    if let Ok(id) = id.parse() {
                        drop(h.compare.update(crate::compare::Msg::Add(id, name.into())));
                    }
                }
            }
            h.filter.solo = std::env::var_os("TFPARSER_UI_SOLO").is_some();
            // Players picked in "Played with", as id:name,id:name (a "-" before the id: opponent).
            for w in std::env::var("TFPARSER_UI_WITH").unwrap_or_default().split(',').filter(|w| !w.is_empty()) {
                let (id, name) = w.split_once(':').unwrap_or((w, w));
                let (id, teammate) = id.strip_prefix('-').map_or((id, true), |id| (id, false));
                if let Ok(id) = id.parse() {
                    h.filter.with.push(With { id, name: name.into(), teammate });
                }
            }
            // One map's matches (TFPARSER_UI_MAP=de_mirage).
            h.filter.maps.extend(std::env::var("TFPARSER_UI_MAP"));
            // Start on CS:GO (TFPARSER_UI_GAME=csgo).
            if std::env::var("TFPARSER_UI_GAME").is_ok_and(|g| g == "csgo") {
                h.filter.game = pb::Game::Csgo;
                h.filter.period = Some(Period::AllTime);
                h.game_checked = true;
            }
            if std::env::var_os("TFPARSER_UI_ALL").is_some() {
                h.filter.period = Some(Period::AllTime);
            }
            h.open_row = std::env::var("TFPARSER_UI_MATCH").ok().and_then(|v| v.parse().ok());
            h.open = std::env::var("TFPARSER_UI_OPEN").ok().and_then(|v| v.parse::<usize>().ok()).and_then(|i| ALL.get(i).copied());
        }
        let reload = h.reload();
        // Development only: start at this row of the list (TFPARSER_UI_FIRST).
        let reload = match std::env::var("TFPARSER_UI_FIRST").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse().ok()) {
            Some(first) => {
                h.first = first;
                h.load()
            }
            None => reload,
        };
        // Development only: a search typed in Played with (TFPARSER_UI_WITH_QUERY).
        let query = match std::env::var("TFPARSER_UI_WITH_QUERY").ok().filter(|_| cfg!(debug_assertions)) {
            Some(q) => Task::done(Msg::WithQuery(q)),
            None => Task::none(),
        };
        let options = h_options(subject, h.filter.game);
        (h, Task::batch([player, options, reload, panel_task.map(Msg::Panel), suggest(subject), query, activity(subject)]))
    }

    /// Something changed in the daemon (a match parsed or added): refresh in a moment, once.
    pub fn changed(&mut self) -> Task<Msg> {
        if self.refresh_pending {
            return Task::none();
        }
        self.refresh_pending = true;
        Task::perform(tokio::time::sleep(Duration::from_secs(2)), |_| Msg::Refresh)
    }

    /// Stats and the first page again, for a new filter or sort.
    fn reload(&mut self) -> Task<Msg> {
        self.first = 0;
        self.mate_first = 0;
        self.ban_first = 0;
        self.load()
    }

    /// Stats and the rows on screen again, for the current filter.
    fn load(&mut self) -> Task<Msg> {
        self.generation += 1;
        self.loading = true;
        let generation = self.generation;
        let filter = self.filter.to_pb();
        let subject = self.subject;
        let stats = {
            let filter = filter.clone();
            Task::perform(
                async move {
                    Ok(client::players()
                        .get_player_stats(pb::GetPlayerStatsRequest { steam_id: subject, filter: Some(filter) })
                        .await?
                        .into_inner())
                },
                move |r| Msg::Stats(generation, r),
            )
        };
        // "You and them", over the same matches.
        let h2h = if self.subject != self.me {
            let (me, filter) = (self.me, filter.clone());
            Task::perform(
                async move {
                    Ok(client::players()
                        .get_head_to_head(pb::GetHeadToHeadRequest { steam_id: me, other_steam_id: subject, filter: Some(filter) })
                        .await?
                        .into_inner())
                },
                move |r| Msg::HeadToHead(generation, r),
            )
        } else {
            Task::none()
        };
        // The Maps tab, over the same matches.
        let maps = {
            let filter = filter.clone();
            Task::perform(
                async move {
                    Ok(client::players()
                        .get_map_stats(pb::GetMapStatsRequest { steam_id: subject, filter: Some(filter) })
                        .await?
                        .into_inner()
                        .maps)
                },
                move |r| Msg::Maps(generation, r),
            )
        };
        // The Weapons tab, over the same matches.
        let weapons = {
            let filter = filter.clone();
            Task::perform(
                async move {
                    Ok(client::players()
                        .get_weapon_stats(pb::GetWeaponStatsRequest { steam_id: subject, filter: Some(filter) })
                        .await?
                        .into_inner())
                },
                move |r| Msg::WeaponStats(generation, r),
            )
        };
        let teammates = {
            let filter = filter.clone();
            Task::perform(
                async move {
                    Ok(client::players()
                        .get_teammates(pb::GetTeammatesRequest { steam_id: subject, filter: Some(filter) })
                        .await?
                        .into_inner())
                },
                move |r| Msg::Teammates(generation, r),
            )
        };
        // The Banned tab, on the own profile only: the whole library's demos.
        let banned = if self.subject == self.me {
            let filter = filter.clone();
            Task::perform(
                async move {
                    Ok(client::players()
                        .get_banned_players(pb::GetBannedPlayersRequest { steam_id: subject, filter: Some(filter) })
                        .await?
                        .into_inner())
                },
                move |r| Msg::Banned(generation, r),
            )
        } else {
            Task::none()
        };
        // The side panel's rows and polygons for the players picked in "Played with".
        let with = self.filter.with.iter().map(|w| (w.id, w.name.clone(), w.teammate)).collect();
        let panel = self.panel.set_filter(with, &filter).map(Msg::Panel);
        // The Compare tab, once opened.
        let compare = self.compare.set_filter(&filter, self.tab == Tab::Compare).map(Msg::Compare);
        Task::batch([stats, h2h, maps, weapons, teammates, banned, panel, compare, self.fetch(filter)])
    }

    /// The rows from `first` on: two pages' worth, so the next page and a taller window are often
    /// there already.
    fn fetch(&mut self, filter: pb::MatchFilter) -> Task<Msg> {
        self.loading = true;
        let (generation, start) = (self.generation, self.first);
        let req = pb::ListMatchesRequest {
            perspective_steam_id: self.subject,
            filter: Some(filter),
            page_size: (self.fit.get() * 2).clamp(30, 200) as i32,
            skip: start as i32,
            sort: Some(pb::MatchSort { field: self.sort.0 as i32, ascending: self.sort.1 }),
            ..Default::default()
        };
        Task::perform(
            async move { Ok(client::matches().list_matches(req).await?.into_inner()) },
            move |r| Msg::Page(generation, start, r),
        )
    }

    /// Fetches the rows on screen unless they're here already.
    fn ensure_rows(&mut self) -> Task<Msg> {
        let end = (self.first + self.fit.get()).min(self.total);
        if self.first >= self.cache_start && end <= self.cache_start + self.rows.len() {
            return Task::none();
        }
        self.fetch(self.filter.to_pb())
    }

    pub fn update(&mut self, msg: Msg) -> Task<Msg> {
        match msg {
            Msg::Player(Ok(p)) => {
                let has_avatar = !p.avatar_url.is_empty();
                self.player = Some(p);
                if has_avatar {
                    return crate::avatars::fetch([self.subject], Msg::Redraw);
                }
            }
            Msg::Redraw => {}
            Msg::Tab(t) => {
                self.tab = t;
                if t == Tab::Compare {
                    return self.compare.set_filter(&self.filter.to_pb(), true).map(Msg::Compare);
                }
            }
            Msg::Compare(m) => return self.compare.update(m).map(Msg::Compare),
            Msg::Activity(Ok(r)) => {
                self.activity_matches = r.matches;
                self.rebuild_activity();
            }
            Msg::ActivityBoth(both) => {
                self.activity_both = both;
                self.rebuild_activity();
            }
            Msg::Game(g) if g == self.filter.game => {}
            Msg::Game(g) => {
                self.filter.game = g;
                // Premier seasons are CS2's: a CS:GO selection on one goes to all time.
                if g != pb::Game::Cs2 && (self.filter.season.is_some() || self.filter.period == Some(Period::ThisPremierSeason)) {
                    self.filter.season = None;
                    self.filter.period = Some(Period::AllTime);
                }
                self.open = None;
                self.rebuild_activity();
                // The other filters' options follow the game; picks it lacks go when they're in.
                return Task::batch([h_options(self.subject, g), self.reload()]);
            }
            Msg::Activity(Err(_)) => {}
            Msg::ShowDay(d) => {
                // That day alone, in the match list.
                self.filter.dates = Some((d, d));
                self.date_from = d.format("%Y-%m-%d").to_string();
                self.date_to = self.date_from.clone();
                self.dates_typed = false;
                self.tab = Tab::Matches;
                return self.reload();
            }
            Msg::Maps(g, r) if g == self.generation => {
                self.maps = r.ok();
                // Their icons (the cards' and the side panel's chart's) and the cards' screenshots.
                let maps = || self.maps.iter().flatten().map(|m| m.map.as_str());
                return Task::batch([crate::mapicons::fetch(maps(), Msg::Redraw), crate::mapicons::fetch_images(maps(), Msg::Redraw)]);
            }
            Msg::Maps(..) => {}
            Msg::WeaponStats(g, r) if g == self.generation => {
                self.weapons.data = r.ok();
                let guns = self.weapons.data.iter().flat_map(|d| d.weapons.iter()).map(|w| w.weapon.as_str());
                return crate::weaponicons::fetch(guns, Msg::Redraw);
            }
            Msg::WeaponStats(..) => {}
            Msg::Weapons(m) => self.weapons.update(m),
            Msg::SortMaps(c) => {
                // Same column again flips the order; a new one starts with the biggest first (A–Z
                // for maps).
                self.open = None;
                self.map_sort = if self.map_sort.0 == c { (c, !self.map_sort.1) } else { (c, c != MapColumn::Map) };
            }
            Msg::Teammates(g, r) if g == self.generation => {
                if let Ok(t) = &r {
                    let ids: Vec<u64> = t
                        .teammates
                        .iter()
                        .filter_map(|m| m.teammate.as_ref())
                        .filter(|p| !p.avatar_url.is_empty())
                        .map(|p| p.steam_id)
                        .collect();
                    self.teammates = r.ok();
                    return crate::avatars::fetch(ids, Msg::Redraw);
                }
                self.teammates = None;
            }
            Msg::Teammates(..) => {}
            Msg::Solo(on) => {
                self.filter.solo = on;
                if on {
                    // Solo means no regular teammate: players set as teammates contradict it.
                    self.filter.with.retain(|w| !w.teammate);
                }
                return self.reload();
            }
            Msg::OpenTeammate(who) => {
                match who {
                    None => {
                        self.filter.solo = true;
                        self.filter.with.retain(|w| !w.teammate);
                    }
                    Some(p) => {
                        self.filter.solo = false;
                        self.filter.with.retain(|w| w.id != p.steam_id);
                        self.filter.with.push(With { id: p.steam_id, name: p.current_name, teammate: true });
                    }
                }
                self.tab = Tab::Matches;
                return self.reload();
            }
            Msg::HideTeammate(id, hidden) => {
                let subject = self.subject;
                return Task::perform(
                    async move {
                        client::players()
                            .set_teammate_hidden(pb::SetTeammateHiddenRequest { steam_id: subject, teammate_steam_id: id, hidden })
                            .await?;
                        Ok(())
                    },
                    Msg::TeammateHidden,
                );
            }
            Msg::TeammateHidden(r) => {
                if r.is_err() {
                    self.error = Some("Couldn't change who's hidden. Try again.".into());
                }
                return self.reload();
            }
            Msg::OpenMap(m) => {
                self.filter.maps = vec![m];
                self.tab = Tab::Matches;
                return self.reload();
            }
            Msg::Banned(g, r) if g == self.generation => {
                let (list, unbanned, sync) = match r {
                    Ok(r) => (Some(r.players), r.unbanned, r.sync),
                    Err(_) => (None, Vec::new(), None),
                };
                self.ban_sync = sync;
                let ids: Vec<u64> = list
                    .iter()
                    .flatten()
                    .chain(&unbanned)
                    .filter_map(|b| b.player.as_ref())
                    .filter(|p| !p.avatar_url.is_empty())
                    .map(|p| p.steam_id)
                    .collect();
                self.banned = list;
                self.unbanned = unbanned;
                return crate::avatars::fetch(ids, Msg::Redraw);
            }
            Msg::Banned(..) => {}
            Msg::SortBanned(c) => {
                // Same column again flips the order; a new one starts with the biggest or newest
                // first (A–Z for names).
                self.ban_sort = if self.ban_sort.0 == c { (c, !self.ban_sort.1) } else { (c, c != BanColumn::Player) };
                self.ban_first = 0;
            }
            Msg::ShowUnbanned(on) => {
                self.ban_lifted = on;
                self.ban_first = 0;
            }
            Msg::BannedGoTo(row) => self.ban_first = row,
            Msg::OpenBannedPlayer(_) => {} // the navigation opens it
            Msg::Player(Err(_)) => {}
            Msg::Options(g, Ok(o)) if g == self.filter.game => {
                // A player with no CS2 matches opens on CS:GO.
                let has = |g: pb::Game| o.games.iter().any(|x| x.game() == g && x.matches > 0);
                if !self.game_checked {
                    self.game_checked = true;
                    if g == pb::Game::Cs2 && !has(pb::Game::Cs2) && has(pb::Game::Csgo) {
                        self.options = Some(o);
                        return self.update(Msg::Game(pb::Game::Csgo));
                    }
                }
                // Picks the game doesn't have are dropped.
                let f = &mut self.filter;
                let before = (f.maps.len(), f.modes.len(), f.sources.len());
                f.maps.retain(|m| o.maps.iter().any(|x| &x.map == m));
                f.modes.retain(|&m| o.modes.iter().any(|x| x.mode() == m));
                f.sources.retain(|&s| o.sources.iter().any(|x| x.source() == s));
                let changed = before != (f.maps.len(), f.modes.len(), f.sources.len());
                self.options = Some(o);
                if changed {
                    return self.reload();
                }
            }
            Msg::Options(..) => {}
            Msg::Stats(g, r) if g == self.generation => match r {
                Ok(s) => {
                    // The fields show the selection's dates unless the user set or is typing their own.
                    if self.filter.dates.is_none() && !self.dates_typed {
                        let day = |t: &prost_types::Timestamp, back: i64| {
                            chrono::DateTime::from_timestamp(t.seconds - back, 0)
                                .map(|t| t.with_timezone(&Local).format("%Y-%m-%d").to_string())
                                .unwrap_or_default()
                        };
                        let d = s.dates.as_ref();
                        // The end is exclusive: the day before it ends, one second earlier.
                        self.date_from = d.and_then(|d| d.start.as_ref()).map(|t| day(t, 0)).unwrap_or_default();
                        self.date_to = d.and_then(|d| d.end.as_ref()).map(|t| day(t, 1)).unwrap_or_default();
                    }
                    let rank = crate::rankicons::fetch(s.latest_rank.as_ref(), Msg::Redraw);
                    self.stats = Some(s);
                    self.error = None;
                    return rank;
                }
                Err(e) => self.error = Some(load_error(&e)),
            },
            // Only the answer for the rows now on screen: paging quickly drops the ones in between.
            Msg::Page(g, start, r) if g == self.generation && start == self.first => {
                self.loading = false;
                match r {
                    Ok(p) => {
                        self.rows = p.matches;
                        self.cache_start = start;
                        let badges = Task::batch([
                            crate::mapicons::fetch(self.rows.iter().map(|m| m.map.as_str()), Msg::Redraw),
                            crate::weaponicons::fetch(crate::modebadge::ICONS, Msg::Redraw),
                            crate::mapicons::fetch_images(self.rows.iter().map(|m| m.map.as_str()), Msg::Redraw),
                            crate::rankicons::fetch(
                                self.rows.iter().flat_map(|m| m.perspective_rank.iter().chain(&m.average_rank)),
                                Msg::Redraw,
                            ),
                        ]);
                        self.total = p.total_size.max(0) as usize;
                        self.loaded = true;
                        // Fewer matches than before (a filter elsewhere, a deleted demo): the last page.
                        if self.first > 0 && self.first >= self.total {
                            let fit = self.fit.get().max(1);
                            self.first = self.total.saturating_sub(1) / fit * fit;
                            return self.fetch(self.filter.to_pb());
                        }
                        crate::log_once("first matches on screen");
                        if let Some(id) = self.open_row.take().and_then(|i| self.rows.get(i)).map(|m| m.id.clone()) {
                            return Task::batch([badges, Task::done(Msg::OpenMatch(id))]);
                        }
                        return badges;
                    }
                    Err(e) => self.error = Some(load_error(&e)),
                }
            }
            Msg::Stats(..) | Msg::Page(..) => {} // for an older filter
            Msg::Period(p) => {
                self.filter.period = Some(p);
                self.filter.season = None;
                self.filter.dates = None;
                self.dates_typed = false;
                self.date_error = None;
                self.open = None;
                return self.reload();
            }
            // The current season is the period, so the selection moves on when the next one begins.
            Msg::Season(n) if Some(n) == self.current_season() => return self.update(Msg::Period(Period::ThisPremierSeason)),
            Msg::Season(n) => {
                self.filter.season = Some(n);
                self.filter.dates = None;
                self.dates_typed = false;
                self.date_error = None;
                self.open = None;
                return self.reload();
            }
            Msg::Open(d) => {
                self.open = if self.open == Some(d) { None } else { Some(d) };
                self.date_error = None;
                // Played with and Played against each start with an empty search.
                self.with_query.clear();
                self.with_found.clear();
            }
            Msg::Dismiss => {
                self.open = None;
                self.date_error = None;
            }
            Msg::Clear(d) => {
                match d {
                    Dropdown::Map => self.filter.maps.clear(),
                    Dropdown::Mode => self.filter.modes.clear(),
                    Dropdown::Source => self.filter.sources.clear(),
                    Dropdown::Demo => self.filter.demos = pb::DemoFilter::Unspecified,
                    Dropdown::With => {
                        self.filter.with.retain(|w| !w.teammate);
                        self.filter.solo = false;
                    }
                    Dropdown::Against => self.filter.with.retain(|w| w.teammate),
                    Dropdown::Period | Dropdown::Sort => {} // always set: another choice in its menu replaces it
                }
                return self.reload();
            }
            Msg::ClearAll => {
                self.filter = Filter {
                    period: self.filter.period.or(Some(Period::Recent)),
                    season: self.filter.season,
                    game: self.filter.game,
                    ..Filter::default()
                };
                self.dates_typed = false;
                self.date_error = None;
                self.open = None;
                return self.reload();
            }
            Msg::Map(m, on) => {
                toggle(&mut self.filter.maps, m, on);
                return self.reload();
            }
            Msg::Mode(m, on) => {
                toggle(&mut self.filter.modes, m, on);
                return self.reload();
            }
            Msg::Source(s, on) => {
                toggle(&mut self.filter.sources, s, on);
                return self.reload();
            }
            Msg::Demos(d) => {
                self.filter.demos = d;
                self.open = None;
                return self.reload();
            }
            Msg::WithQuery(q) => {
                self.with_query = q.clone();
                if q.trim().is_empty() {
                    self.with_found.clear();
                    return Task::none();
                }
                return Task::perform(
                    {
                        let q = q.clone();
                        async move {
                            let r = client::players()
                                .search_players(pb::SearchPlayersRequest {
                                    query: q.trim().to_string(),
                                    page_size: 8,
                                    ..Default::default()
                                })
                                .await?;
                            Ok(r.into_inner().players)
                        }
                    },
                    move |r| Msg::WithFound(q.clone(), r),
                );
            }
            Msg::Suggested(r) => {
                let Ok(r) = r else { return Task::none() };
                self.suggested = r.teammates;
                let ids: Vec<u64> = self.suggested.iter().filter_map(|t| t.teammate.as_ref()).map(|p| p.steam_id).collect();
                return crate::avatars::fetch(ids, Msg::Redraw);
            }
            Msg::WithFound(q, r) => {
                if q == self.with_query {
                    self.with_found = r.unwrap_or_default().into_iter().filter(|p| p.steam_id != self.subject).collect();
                    return crate::avatars::fetch(self.with_found.iter().map(|p| p.steam_id).collect::<Vec<_>>(), Msg::Redraw);
                }
            }
            Msg::AddWith(p, teammate) => {
                // Picked on the other side already: moved to this one.
                match self.filter.with.iter_mut().find(|w| w.id == p.steam_id) {
                    Some(w) => w.teammate = teammate,
                    None => self.filter.with.push(With { id: p.steam_id, name: p.current_name, teammate }),
                }
                if teammate {
                    self.filter.solo = false;
                }
                self.with_query.clear();
                self.with_found.clear();
                return self.reload();
            }
            Msg::RemoveWith(id) => {
                self.filter.with.retain(|w| w.id != id);
                return self.reload();
            }
            Msg::DateFrom(_) | Msg::DateTo(_) => {
                match msg {
                    Msg::DateFrom(s) => self.date_from = s,
                    Msg::DateTo(s) => self.date_to = s,
                    _ => {}
                }
                self.dates_typed = true;
                self.date_error = None;
                // Both full dates in order: a custom range at once, without waiting for Enter.
                if let (Some(from), Some(to)) = (typed_date(&self.date_from), typed_date(&self.date_to)) {
                    if from <= to && self.filter.dates != Some((from, to)) {
                        self.filter.dates = Some((from, to));
                        return self.reload();
                    }
                }
            }
            Msg::ApplyDates => {
                match (typed_date(&self.date_from), typed_date(&self.date_to)) {
                    (Some(from), Some(to)) if from <= to => {
                        self.date_error = None;
                        self.open = None;
                        if self.filter.dates != Some((from, to)) {
                            self.filter.dates = Some((from, to));
                            return self.reload();
                        }
                    }
                    (Some(_), Some(_)) => self.date_error = Some("The first date must come before the second.".into()),
                    _ => self.date_error = Some("Enter both dates as YYYY-MM-DD, e.g. 2026-01-31.".into()),
                }
            }
            Msg::Sort(field) => {
                // Same column again flips the order; a new one starts with the biggest first
                // (A–Z for maps).
                self.sort = if self.sort.0 == field { (field, !self.sort.1) } else { (field, field == SortField::Map) };
                return self.reload();
            }
            Msg::GoTo(row) => {
                self.first = row;
                return self.ensure_rows();
            }
            Msg::MatesGoTo(row) => self.mate_first = row,
            Msg::CheckRange => return self.ensure_rows(),
            Msg::Refresh => {
                // New or changed matches: the same rows of the list, refreshed.
                self.refresh_pending = false;
                self.checked.extend(self.retrying.drain().filter(|(_, why)| why.is_none()).map(|(id, _)| id));
                return Task::batch([self.load(), h_options(self.subject, self.filter.game), self.panel.load().map(Msg::Panel), suggest(self.subject), activity(self.subject)]);
            }
            Msg::Panel(m) => {
                if matches!(m, crate::summary::Msg::OpenMaps) {
                    self.tab = Tab::Maps;
                }
                if let crate::summary::Msg::OpenMatch(id) = m {
                    return Task::done(Msg::OpenMatch(id));
                }
                return self.panel.update(m).map(Msg::Panel);
            }
            Msg::HeadToHead(g, r) if g == self.generation => self.head_to_head = r.ok(),
            Msg::HeadToHead(..) => {}
            Msg::SteamProfile => {
                if let Some(p) = &self.player {
                    let _ = open::that_detached(&p.profile_url);
                }
            }
            Msg::TryAgain(id) => {
                self.retrying.insert(id.clone(), None);
                let req = pb::RetryDownloadRequest { match_id: id.clone() };
                return Task::perform(async move { client::matches().retry_download(req).await.map(|_| ()).map_err(Into::into) }, move |r| {
                    Msg::TriedAgain(id.clone(), r)
                });
            }
            Msg::TriedAgain(_, Ok(())) => {} // the outcome comes as a MatchChanged event
            Msg::TriedAgain(id, Err(e)) => {
                let why = if e.unreachable() {
                    "can't reach the background service".to_string()
                } else if e.code == tonic::Code::FailedPrecondition {
                    e.message.clone()
                } else {
                    "couldn't start".to_string()
                };
                self.retrying.insert(id, Some(why));
            }
            Msg::OpenMatch(_) => {} // the navigation opens it
        }
        Task::none()
    }

    /// What's on screen, for the history.
    pub fn seen(&self) -> View {
        View {
            tab: self.tab,
            filter: self.filter.clone(),
            sort: self.sort,
            first: self.first,
            mate_first: self.mate_first,
            ban_first: self.ban_first,
            ban_sort: self.ban_sort,
            ban_lifted: self.ban_lifted,
            map_sort: self.map_sort,
            activity_both: self.activity_both,
            weapons: self.weapons.seen(),
            compare: self.compare.seen(),
        }
    }

    /// Shows `v` again (back or forward), asking only for what isn't here.
    pub fn restore(&mut self, v: View) -> Task<Msg> {
        let now = self.seen();
        self.open = None;
        self.date_error = None;
        self.dates_typed = false;
        self.with_query.clear();
        self.with_found.clear();
        self.tab = v.tab;
        self.sort = v.sort;
        self.first = v.first;
        self.mate_first = v.mate_first;
        self.ban_first = v.ban_first;
        self.ban_sort = v.ban_sort;
        self.ban_lifted = v.ban_lifted;
        self.map_sort = v.map_sort;
        self.activity_both = v.activity_both;
        self.weapons.restore(v.weapons);
        let compare = self.compare.restore(v.compare).map(Msg::Compare);
        self.filter = v.filter;
        if let Some((from, to)) = self.filter.dates {
            self.date_from = from.format("%Y-%m-%d").to_string();
            self.date_to = to.format("%Y-%m-%d").to_string();
        }
        self.rebuild_activity();
        let options = if now.filter.game != self.filter.game { h_options(self.subject, self.filter.game) } else { Task::none() };
        let data = if now.filter != self.filter || now.sort != self.sort {
            self.load()
        } else {
            let opened = if self.tab == Tab::Compare { self.compare.set_filter(&self.filter.to_pb(), true).map(Msg::Compare) } else { Task::none() };
            Task::batch([self.ensure_rows(), opened])
        };
        Task::batch([compare, options, data])
    }

    /// The breadcrumb label.
    pub fn label(&self) -> String {
        if self.subject == self.me {
            return "Home".into();
        }
        self.player.as_ref().map(|p| p.current_name.clone()).unwrap_or_else(|| "Player".into())
    }

    pub fn view(&self) -> Element<'_, Msg> {
        let mut page = column![self.filter_row()].spacing(12);
        if let Some(e) = &self.error {
            page = page.push(text(e).color(style::LOSS_RED));
        }
        page = page.push(match self.tab {
            // The player's summary on top of the list (no more sidebar).
            Tab::Matches => column![self.panel_view(), self.list()].spacing(12).into(),
            Tab::Maps => self.maps_view(),
            Tab::Weapons => {
                let who = if self.subject == self.me { "you" } else { self.player.as_ref().map_or("this player", |p| p.current_name.as_str()) };
                self.weapons.view(who).map(Msg::Weapons)
            }
            Tab::Teammates => self.teammates_view(),
            Tab::Compare => self.compare_view(),
            // The circles grow with the page's width (1080p first).
            Tab::Activity => {
                let cal = iced::widget::responsive(move |size| {
                    iced::widget::scrollable(
                        container(crate::calendar::full(&self.activity, size.width - 12.0, Msg::ShowDay))
                            .padding(iced::Padding { right: 12.0, ..Default::default() }),
                    ).direction(style::thin()).style(style::scroll)
                    .height(Length::Fill)
                    .into()
                });
                match self.activity_toggle() {
                    Some(t) => column![t, cal].spacing(10).into(),
                    None => cal.into(),
                }
            }
            Tab::Banned => self.banned_view(),
        });
        container(page).padding([12, 24]).width(Length::Fill).height(Length::Fill).into()
    }

    /// The Compare tab, with the Played with suggestions; the period and filters apply, but not
    /// Played with / against.
    fn compare_view(&self) -> Element<'_, Msg> {
        let suggested: Vec<(&pb::PlayerSummary, i32)> =
            self.suggested.iter().filter_map(|t| t.teammate.as_ref().map(|p| (p, t.matches))).filter(|(p, _)| p.steam_id != self.me).collect();
        let view = self.compare.view(suggested, SUGGEST_DAYS).map(Msg::Compare);
        if self.filter.with.is_empty() && !self.filter.solo {
            return view;
        }
        let note = text("Played with and Played against don't apply here: each player's own matches count.").size(13).color(style::MUTED);
        column![note, view].spacing(8).into()
    }

    fn panel_view(&self) -> Element<'_, Msg> {
        let name = self.player.as_ref().map(|p| p.current_name.clone()).unwrap_or_default();
        // For the header's graph without a Premier rating: a page's worth is plenty.
        let game = self.filter.game as i32;
        let mut recent: Vec<pb::ActivityMatch> = self.activity_matches.iter().rev().filter(|m| m.game == game).take(60).cloned().collect();
        recent.reverse();
        self.panel.view(name, self.stats.as_ref(), self.maps.as_deref(), self.extras(), recent, self.subject == self.me, Msg::Panel)
    }

    /// The lines about the player under their name in the summary: bans, and for someone else
    /// their past names, you and them, and their Steam profile.
    fn extras(&self) -> Vec<Element<'_, Msg>> {
        let mut extras: Vec<Element<'_, Msg>> = Vec::new();
        if let Some(line) = self.player.as_ref().and_then(|p| bans(&p.ban_history)) {
            extras.push(line.into());
        }
        if self.subject != self.me {
            if let Some(p) = &self.player {
                let past: Vec<String> = p
                    .past_names
                    .iter()
                    .filter(|n| n.name != p.current_name)
                    .take(5)
                    .map(|n| {
                        let year = |t: &Option<prost_types::Timestamp>| {
                            t.as_ref().and_then(|t| chrono::DateTime::<Utc>::from_timestamp(t.seconds, 0)).map(|d| d.format("%Y").to_string())
                        };
                        match (year(&n.first_seen), year(&n.last_seen)) {
                            (Some(a), Some(b)) if a != b => format!("{} ({a}–{b})", n.name),
                            (Some(a), _) => format!("{} ({a})", n.name),
                            _ => n.name.clone(),
                        }
                    })
                    .collect();
                if !past.is_empty() {
                    extras.push(text(format!("Also known as {}", past.join(", "))).size(14).color(style::MUTED).into());
                }
            }
            if let Some(h) = &self.head_to_head {
                extras.push(text(you_and_them(h)).size(14).into());
            }
            extras.push(button(crate::icons::after("Steam profile", Icon::External, 14.0, style::SOFT)).on_press(Msg::SteamProfile).padding(0).style(style::link).into());
        }
        extras
    }

    fn filter_row(&self) -> Element<'_, Msg> {
        let f = &self.filter;
        let maps = (!f.maps.is_empty()).then(|| short_list(f.maps.iter().map(|m| format::map_name(m))));
        let modes = (!f.modes.is_empty()).then(|| short_list(f.modes.iter().map(|&m| format::mode_name(m).to_string())));
        let sources = (!f.sources.is_empty()).then(|| short_list(f.sources.iter().map(|&s| format::source_name(s).to_string())));
        let demos = demo_label(f.demos).map(str::to_string);
        // The players themselves follow each chip as badges; the chip counts them.
        let count = |teammate: bool| f.with.iter().filter(|w| w.teammate == teammate).count();
        let players = |n: usize| if n == 1 { "1 player".to_string() } else { format!("{n} players") };
        let with = (count(true) > 0 || f.solo).then(|| {
            let mut parts: Vec<String> = Vec::new();
            if f.solo {
                parts.push("Solo queue".into());
            }
            if count(true) > 0 {
                parts.push(players(count(true)));
            }
            parts.join(", ")
        });
        let against = (count(false) > 0).then(|| players(count(false)));
        // The filters wrap on a narrow window instead of being squeezed.
        let tab = |label: &'static str, t: Tab| {
            style::tab(label, 15.0, self.tab == t, Msg::Tab(t))
        };
        let mut tabs = row![
            tab("Matches", Tab::Matches),
            tab("Maps", Tab::Maps),
            tab("Weapons", Tab::Weapons),
            tab("Teammates", Tab::Teammates),
            tab("Activity", Tab::Activity)
        ]
        .spacing(22);
        // Compare on every profile (on your own too).
        tabs = tabs.push(tab("Compare", Tab::Compare));
        if self.subject == self.me {
            tabs = tabs.push(tab("Banned", Tab::Banned));
        }
        // What's shown on its own line, over what it's filtered by.
        let line = container(iced::widget::Space::new().width(Length::Fill).height(1)).style(|_| container::Style::default().background(style::LINE));
        let tabs = column![tabs, line];
        let gap = || iced::widget::Space::new().width(4);
        let mut r = row![].spacing(8).align_y(Alignment::Center);
        if let Some(g) = self.game_toggle() {
            r = r.push(g);
        }
        let r = r.push(self.period_button());
        let mut r = row![
            r,
            gap(),
            self.dropdown(Dropdown::Map, "Map", maps),
            self.dropdown(Dropdown::Mode, "Mode", modes),
            self.dropdown(Dropdown::Source, "Source", sources),
            self.dropdown(Dropdown::Demo, "Demo", demos),
        ]
        .spacing(8)
        .align_y(Alignment::Center);
        // Each picked player as a badge after their filter, removed with its ✕.
        for (d, name, value, teammate) in [(Dropdown::With, "Played with", with, true), (Dropdown::Against, "Played against", against, false)] {
            r = r.push(self.dropdown(d, name, value));
            for w in f.with.iter().filter(|w| w.teammate == teammate) {
                r = r.push(self.with_badge(w));
            }
        }
        // The banned-players notice opens the Banned tab, which the period and filters apply to.
        if let Some(stat) = self.banned_stat() {
            r = r.push(stat);
        }
        if let Some(toggle) = self.unbanned_toggle() {
            r = r.push(toggle);
        }
        if f.any() {
            r = r.push(button(text("Clear all").size(14)).on_press(Msg::ClearAll).padding(0).style(style::link));
        }
        column![tabs, r.wrap().vertical_spacing(8)].spacing(10).into()
    }

    /// CS2 | CS:GO: which game's matches everything shows, never both; hidden for a player
    /// with matches in one game only. The tips count each game's matches.
    fn game_toggle(&self) -> Option<Element<'_, Msg>> {
        let games = &self.options.as_ref()?.games;
        let count = |g: pb::Game| games.iter().find(|x| x.game() == g).map_or(0, |x| x.matches);
        if count(pb::Game::Cs2) == 0 || count(pb::Game::Csgo) == 0 {
            return None;
        }
        let choice = |g: pb::Game, label: &'static str| -> Element<'_, Msg> {
            let on = self.filter.game == g;
            let b = button(text(label).size(14)).on_press(Msg::Game(g)).padding([6, 12]).style(style::toggle(on));
            let tip = format!("{} matches in {label}. Stats never mix the two games.", format::thousands(count(g)));
            iced::widget::tooltip(b, container(text(tip).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Bottom).into()
        };
        Some(row![choice(pb::Game::Cs2, "CS2"), choice(pb::Game::Csgo, "CS:GO")].spacing(2).into())
    }

    /// The Activity tab's "Both games | CS2 only", when the player has matches in both.
    fn activity_toggle(&self) -> Option<Element<'_, Msg>> {
        let game = self.filter.game as i32;
        if !self.activity_matches.iter().any(|m| m.game != game) || !self.activity_matches.iter().any(|m| m.game == game) {
            return None;
        }
        let only = if self.filter.game == pb::Game::Csgo { "CS:GO only" } else { "CS2 only" };
        let choice = |both: bool, label: &'static str| {
            button(text(label).size(14))
                .on_press(Msg::ActivityBoth(both))
                .padding([6, 12])
                .style(style::toggle(self.activity_both == both))
        };
        Some(row![choice(true, "Both games"), choice(false, only)].spacing(2).into())
    }

    /// The calendar's matches: both games, or the filter's game only.
    fn rebuild_activity(&mut self) {
        let game = self.filter.game as i32;
        let both = self.activity_both;
        let matches: Vec<pb::ActivityMatch> = self.activity_matches.iter().filter(|m| both || m.game == game).cloned().collect();
        self.activity = crate::calendar::Activity::new(&matches);
    }

    /// The Banned tab's "Show unbanned", beside the count: off, the tab has current bans only.
    fn unbanned_toggle(&self) -> Option<Element<'_, Msg>> {
        if self.tab != Tab::Banned || self.banned.is_none() {
            return None;
        }
        let on = self.ban_lifted;
        let toggle = button(text("Show unbanned").size(14)).on_press(Msg::ShowUnbanned(!on)).padding([6, 12]).style(style::toggle(on));
        let tip = match self.unbanned.len() {
            0 => "Nobody banned after these demos has been unbanned since.".to_string(),
            1 => "1 player banned after these demos has been unbanned since.".to_string(),
            n => format!("{n} players banned after these demos have been unbanned since."),
        };
        Some(iced::widget::tooltip(toggle, container(text(tip).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Bottom).into())
    }

    /// "⚠ 4 banned players", on the own profile only: the rows of the
    /// Banned tab, which clicking it opens. Hidden when there are none.
    fn banned_stat(&self) -> Option<Element<'_, Msg>> {
        if self.subject != self.me {
            return None;
        }
        let n = self.banned.as_ref().map_or(0, Vec::len);
        if n == 0 {
            return None;
        }
        let label = if n == 1 { "1 banned player".to_string() } else { format!("{n} banned players") };
        let on = self.tab == Tab::Banned;
        let stat = button(crate::icons::before(Icon::Warning, label, 14.0, style::LOSS_RED))
            .on_press(Msg::Tab(Tab::Banned))
            .padding([6, 10])
            .style(style::toggle(on));
        let tip = "Players banned after a demo they're in, for this period and these filters. Click to list them.";
        Some(
            iced::widget::tooltip(stat, container(text(tip).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Bottom)
                .into(),
        )
    }

    /// A filter dropdown: its name when unset; highlighted with its values and an ✕ when set.
    fn dropdown<'a>(&'a self, d: Dropdown, name: &'a str, value: Option<String>) -> Element<'a, Msg> {
        let open = self.open == Some(d);
        let button: Element<'a, Msg> = match value {
            None => button(row![text(name).size(14), crate::icons::arrow(open)].spacing(6).align_y(Alignment::Center))
                .on_press(Msg::Open(d))
                .padding([6, 12])
                .style(style::toggle(open))
                .into(),
            Some(v) => {
                let v = if v.chars().count() > 40 { format!("{}…", v.chars().take(39).collect::<String>()) } else { v };
                // "Without demo" says it by itself.
                let label = if d == Dropdown::Demo { v } else { format!("{name}: {v}") };
                container(
                    row![
                        button(row![text(label).size(14), crate::icons::arrow(open)].spacing(6).align_y(Alignment::Center)).on_press(Msg::Open(d)).padding([6, 4]).style(chip_button),
                        button(icon(Icon::Close, 13.0, style::MUTED)).on_press(Msg::Clear(d)).padding([6, 6]).style(chip_button),
                    ]
                    .align_y(Alignment::Center),
                )
                .padding([0, 6])
                .style(chip)
                .into()
            }
        };
        self.with_menu(d, button)
    }

    /// `button` with its menu floating under it while open.
    fn with_menu<'a>(&'a self, d: Dropdown, button: impl Into<Element<'a, Msg>>) -> Element<'a, Msg> {
        crate::dropdown::dropdown(button, (self.open == Some(d)).then(|| self.menu(d)), Msg::Dismiss).into()
    }

    fn menu(&self, d: Dropdown) -> Element<'_, Msg> {
        let o = self.options.as_ref();
        let content: Element<'_, Msg> = match d {
            Dropdown::Map => checks(o.map(|o| {
                o.maps
                    .iter()
                    .map(|m| {
                        let on = self.filter.maps.contains(&m.map);
                        let map = m.map.clone();
                        (format::map_name(&m.map).to_string(), m.matches, on, Msg::Map(map, !on))
                    })
                    .collect()
            })),
            Dropdown::Mode => checks(o.map(|o| {
                o.modes
                    .iter()
                    .map(|m| {
                        let mode = m.mode();
                        let on = self.filter.modes.contains(&mode);
                        (format::mode_name(mode).to_string(), m.matches, on, Msg::Mode(mode, !on))
                    })
                    .collect()
            })),
            Dropdown::Source => checks(o.map(|o| {
                o.sources
                    .iter()
                    .map(|s| {
                        let src = s.source();
                        let on = self.filter.sources.contains(&src);
                        (format::source_name(src).to_string(), s.matches, on, Msg::Source(src, !on))
                    })
                    .collect()
            })),
            Dropdown::Demo => {
                // `part`: one of the reasons a demo is missing, indented under "Without demo".
                let item = |d: pb::DemoFilter, part: bool, note: &'static str| {
                    let on = self.filter.demos == d;
                    let mut c = column![text(demo_label(d).unwrap_or("All")).size(14)].spacing(2);
                    if !note.is_empty() {
                        c = c.push(text(note).size(12).color(style::MUTED));
                    }
                    let left = if part { 28.0 } else { 10.0 };
                    button(c).on_press(Msg::Demos(d)).padding(iced::Padding { top: 7.0, right: 10.0, bottom: 7.0, left }).width(Length::Fill).style(style::menu_item(on))
                };
                column![
                    item(pb::DemoFilter::Unspecified, false, ""),
                    item(pb::DemoFilter::Available, false, ""),
                    item(pb::DemoFilter::Unavailable, false, "For any of these reasons:"),
                    item(pb::DemoFilter::DownloadFailed, true, "Valve may still have it: TopFrag Stats tries again."),
                    item(pb::DemoFilter::Expired, true, "Valve no longer had it."),
                    item(pb::DemoFilter::HistoryOnly, true, "Imported in Settings, Steam. TopFrag Stats never had the demo."),
                    container(
                        text("Without the demo only the scoreboard is known: those matches count in the results, on every tab, but not in K/D, ADR and the other stats.")
                            .size(12)
                            .color(style::MUTED)
                    )
                    .padding([6, 10]),
                ]
                .spacing(2)
                .into()
            }
            Dropdown::With => self.with_panel(true),
            Dropdown::Against => self.with_panel(false),
            Dropdown::Period => self.period_panel(),
            Dropdown::Sort => {
                let rated = self.maps.iter().flatten().any(|m| m.rating_changes > 0);
                column(SORTS.iter().filter(|(c, _)| rated || *c != MapColumn::Mmr).map(|&(c, label)| {
                    let on = self.map_sort.0 == c;
                    // Its order is the button beside the dropdown: picking it again changes nothing.
                    let msg = if on { Msg::Dismiss } else { Msg::SortMaps(c) };
                    button(text(label).size(14)).on_press(msg).padding([7, 10]).width(Length::Fill).style(style::menu_item(on)).into()
                }))
                .spacing(2)
                .into()
            }
        };
        let (width, padding) = match d {
            Dropdown::Map | Dropdown::Mode | Dropdown::Source => (240, 6),
            Dropdown::Demo => (320, 6),
            Dropdown::Sort => (180, 6),
            Dropdown::Period => (420, 14),
            Dropdown::With | Dropdown::Against => (440, 14),
        };
        container(content).padding(padding).width(width).into()
    }

    /// The current Premier season's number, once the filter options are in.
    fn current_season(&self) -> Option<i32> {
        self.options.as_ref().and_then(|o| o.premier_seasons.last()).map(|s| s.number)
    }

    /// What the Period button says: "Season 5", "This month", or a custom range's dates.
    fn period_label(&self) -> String {
        let f = &self.filter;
        if let Some((from, to)) = f.dates {
            return date_range(from, to);
        }
        match (f.season, f.period) {
            (Some(n), _) => format!("Season {n}"),
            (None, Some(Period::ThisPremierSeason)) => match self.current_season() {
                Some(n) => format!("Season {n}"),
                None => "This season".into(),
            },
            (None, Some(p)) => PERIODS.iter().find(|(q, _)| *q == p).map_or("All time", |(_, l)| l).to_string(),
            (None, None) => "All time".into(),
        }
    }

    /// The Period button (replacing a row of period buttons, the Season menu and the From/To
    /// fields): what's selected and its dates, opening the menu of every choice.
    fn period_button(&self) -> Element<'_, Msg> {
        let open = self.open == Some(Dropdown::Period);
        let mut label = row![text(self.period_label()).size(14)].spacing(6).align_y(Alignment::Center);
        // The selection's dates (from the stats), unless the label already is the dates.
        if self.filter.dates.is_none() && !self.dates_typed {
            if let (Some(from), Some(to)) = (typed_date(&self.date_from), typed_date(&self.date_to)) {
                label = label.push(text(date_range(from, to)).size(13).color(style::MUTED));
            }
        }
        label = label.push(crate::icons::arrow(open));
        self.with_menu(Dropdown::Period, button(label).on_press(Msg::Open(Dropdown::Period)).padding([6, 12]).style(style::toggle(open)))
    }

    /// The Period menu: the Premier seasons begun so far (newest first, with their dates), the quick
    /// periods, and custom dates.
    fn period_panel(&self) -> Element<'_, Msg> {
        let f = &self.filter;
        let heading = |s: &'static str| text(s).size(12).color(style::MUTED);
        let day = |t: &prost_types::Timestamp, back: i64| {
            chrono::DateTime::from_timestamp(t.seconds - back, 0).map(|t| t.with_timezone(&Local).format("%b %-d, %Y").to_string()).unwrap_or_default()
        };
        let current = self.current_season();
        let seasons: Element<'_, Msg> = match self.options.as_ref() {
            _ if f.game != pb::Game::Cs2 => text("Premier seasons are CS2's.").size(14).color(style::MUTED).into(),
            None => text("Loading…").size(14).color(style::MUTED).into(),
            Some(o) if o.premier_seasons.is_empty() => text("No Premier season has begun.").size(14).color(style::MUTED).into(),
            Some(o) => column(o.premier_seasons.iter().rev().map(|s| {
                let dates = match (&s.start, &s.end) {
                    (Some(a), Some(b)) => format!("{} – {}", day(a, 0), day(b, 1)),
                    (Some(a), None) => format!("since {}", day(a, 0)),
                    _ => String::new(),
                };
                let on = f.dates.is_none()
                    && (f.season == Some(s.number) || (f.season.is_none() && f.period == Some(Period::ThisPremierSeason) && current == Some(s.number)));
                let name = if current == Some(s.number) { format!("Season {} · current", s.number) } else { format!("Season {}", s.number) };
                button(row![text(name).size(14).width(Length::Fill), text(dates).size(13).color(style::MUTED)].align_y(Alignment::Center))
                    .on_press(Msg::Season(s.number))
                    .padding([7, 10])
                    .width(Length::Fill)
                    .style(style::menu_item(on))
                    .into()
            }))
            .spacing(2)
            .into(),
        };
        let quick = row(PERIODS.iter().map(|&(p, label)| {
            let on = f.dates.is_none() && f.season.is_none() && f.period == Some(p);
            button(text(label).size(14)).on_press(Msg::Period(p)).padding([6, 12]).style(style::toggle(on)).into()
        }))
        .spacing(6)
        .wrap();
        let field = |value: &str, msg: fn(String) -> Msg| {
            text_input("YYYY-MM-DD", value).style(style::input).on_input(msg).on_submit(Msg::ApplyDates).padding([5, 8]).size(14).width(116)
        };
        let mut custom = row![
            text("From").size(14).color(style::MUTED),
            field(&self.date_from, Msg::DateFrom),
            text("to").size(14).color(style::MUTED),
            field(&self.date_to, Msg::DateTo),
            button(text("Apply").size(14)).on_press(Msg::ApplyDates).padding([6, 12]).style(style::toggle(f.dates.is_some())),
        ]
        .spacing(6)
        .align_y(Alignment::Center);
        if let Some(e) = &self.date_error {
            custom = custom.push(text(e).size(13).color(style::LOSS_RED));
        }
        column![
            heading("PREMIER SEASONS"),
            seasons,
            heading("PERIODS"),
            quick,
            heading("CUSTOM DATES"),
            custom,
        ]
        .spacing(8)
        .into()
    }

    /// A player picked in "Played with" as a badge: their avatar (ringed in their color in the side
    /// panel), name and an ✕ that removes them. Their filter (with or against) says the side.
    fn with_badge<'a>(&'a self, w: &'a With) -> Element<'a, Msg> {
        let avatar = crate::avatars::view(w.id, 20.0);
        let avatar = match self.panel.mate_color(w.id) {
            Some(c) => crate::summary::ringed(avatar, c),
            None => avatar,
        };
        let body = row![avatar, text(&w.name).size(14)].spacing(6).align_y(Alignment::Center);
        let remove = button(icon(Icon::Close, 12.0, style::MUTED))
            .on_press(Msg::RemoveWith(w.id))
            .padding([2, 6])
            .style(chip_button);
        container(row![body, remove].spacing(4).align_y(Alignment::Center))
            .padding(iced::Padding { top: 3.0, bottom: 3.0, left: 4.0, right: 2.0 })
            .style(|_| container::Style {
                background: Some(style::SURFACE_HIGH.into()),
                border: iced::Border { color: style::LINE, width: 1.0, radius: 16.0.into() },
                ..Default::default()
            })
            .into()
    }

    /// The Played with (teammates) or Played against (opponents) panel: the picked players'
    /// badges, suggestions for teammates, and a search.
    fn with_panel(&self, teammate: bool) -> Element<'_, Msg> {
        let mut c = if teammate {
            column![
                checkbox(self.filter.solo).style(style::check).label("Solo queue").on_toggle(Msg::Solo).size(16).text_size(14).spacing(10),
                text("None of your regular teammates (the Teammates tab lists them) on the team.").size(12).color(style::MUTED),
            ]
        } else {
            column![text("Matches with these players on the other team.").size(13).color(style::MUTED)]
        }
        .spacing(8);
        let picked: Vec<&With> = self.filter.with.iter().filter(|w| w.teammate == teammate).collect();
        if !picked.is_empty() {
            let mut badges = iced::widget::Row::new().spacing(6);
            for w in picked {
                badges = badges.push(self.with_badge(w));
            }
            c = c.push(badges.wrap().vertical_spacing(6));
        }
        // A few suggestions, while not searching: who they've played with most lately.
        let suggested: Vec<(&pb::PlayerSummary, i32)> = self
            .suggested
            .iter()
            .filter_map(|t| t.teammate.as_ref().map(|p| (p, t.matches)))
            .filter(|(p, _)| p.steam_id != self.subject && !self.filter.with.iter().any(|w| w.id == p.steam_id))
            .take(SUGGEST_COUNT)
            .collect();
        if teammate && self.with_query.trim().is_empty() && !suggested.is_empty() {
            c = c.push(text(format!("SUGGESTED: MOST DEMOS TOGETHER, LAST {SUGGEST_DAYS} DAYS")).size(12).color(style::MUTED));
            let mut chips = iced::widget::Row::new().spacing(6);
            for (p, n) in suggested {
                let label = row![
                    crate::avatars::view(p.steam_id, 20.0),
                    text(p.current_name.clone()).size(13),
                    text(n.to_string()).size(12).color(style::MUTED)
                ]
                .spacing(6)
                .align_y(Alignment::Center);
                chips = chips.push(button(label).on_press(Msg::AddWith(p.clone(), true)).padding([4, 10]).style(style::secondary));
            }
            c = c.push(chips.wrap());
        }
        c = c.push(
            text_input("Find a player by name, SteamID or profile link", &self.with_query).style(style::input)
                .on_input(Msg::WithQuery)
                .padding(8),
        );
        for p in &self.with_found {
            let add = button(
                row![
                    crate::avatars::view(p.steam_id, 20.0),
                    text(&p.current_name).width(Length::Fill),
                    text(if p.match_count == 1 { "1 match".to_string() } else { format!("{} matches", p.match_count) }).size(13).color(style::MUTED)
                ]
                .spacing(8)
                .align_y(Alignment::Center),
            )
            .on_press(Msg::AddWith(p.clone(), teammate))
            .padding([6, 10])
            .width(Length::Fill)
            .style(style::choice(false));
            c = c.push(add);
        }
        c.into()
    }

    fn list(&self) -> Element<'_, Msg> {
        let header = row![
            self.sort_head("Map", SortField::Map, 3),
            self.sort_head("When", SortField::Date, 4),
            head("Score", 2),
            self.sort_head("K / D / A", SortField::Kills, 2),
            self.sort_head("K/D", SortField::KdRatio, 1),
            self.sort_head("HS %", SortField::HsPct, 1),
            self.sort_head("ADR", SortField::Adr, 1),
            self.sort_head("Rank", SortField::Rank, 2),
            head("Avg rank", 2),
        ]
        .spacing(8)
        .padding(iced::Padding { left: ROW_LEFT, right: 12.0, ..Default::default() });

        let body: Element<'_, Msg> = if self.rows.is_empty() {
            let msg = if !self.loaded {
                "Loading matches…"
            } else if self.filter.any() || self.filter.period != Some(Period::AllTime) {
                "No matches for this period and these filters."
            } else {
                "No matches yet. They appear here as your demos are parsed."
            };
            container(text(msg).color(style::MUTED)).padding(12).into()
        } else {
            // As many rows as fit, measured at layout; the page controls take the bottom.
            iced::widget::responsive(move |size| {
                let fit = fit_rows(size.height);
                self.fit.set(fit);
                let now = Utc::now();
                let end = (self.first + fit).min(self.total);
                let from = self.first.saturating_sub(self.cache_start);
                let to = end.saturating_sub(self.cache_start).min(self.rows.len());
                let shown = if self.first >= self.cache_start && from < to { &self.rows[from..to] } else { &[][..] };
                let rows: Element<'_, Msg> = if shown.is_empty() {
                    container(text("Loading matches…").color(style::MUTED)).padding(12).into()
                } else {
                    column(shown.iter().map(|m| match_row(m, now, self.retrying.get(&m.id), self.checked.contains(&m.id)))).spacing(ROW_GAP).into()
                };
                column![container(rows).height(Length::Fill), pager(self.first, self.total, fit, Msg::GoTo)].spacing(ROW_GAP).into()
            })
            .into()
        };
        column![header, body].spacing(6).height(Length::Fill).into()
    }

    /// The Maps tab: one row per map over the selected matches; clicking one filters the matches to
    /// that map and shows them.
    fn maps_view<'a>(&'a self) -> Element<'a, Msg> {
        let Some(maps) = &self.maps else { return text("Loading maps…").color(style::MUTED).into() };
        if maps.is_empty() {
            return container(text("No maps for this period and these filters.").color(style::MUTED)).padding(12).into();
        }
        let mut sorted: Vec<&pb::MapStats> = maps.iter().collect();
        let key = |m: &pb::MapStats| -> (i64, String) {
            let pct = |v: Option<f64>| (v.unwrap_or(-1.0) * 100.0) as i64;
            match self.map_sort.0 {
                MapColumn::Map => (0, format::map_name(&m.map)),
                MapColumn::Matches => (m.matches as i64, String::new()),
                MapColumn::WinPct => (pct(m.win_pct), String::new()),
                MapColumn::CtPct => (pct(m.ct_round_win_pct), String::new()),
                MapColumn::TPct => (pct(m.t_round_win_pct), String::new()),
                MapColumn::Kd => (pct(m.kd_ratio), String::new()),
                MapColumn::Adr => (pct(m.adr), String::new()),
                MapColumn::Hs => (pct(m.hs_pct), String::new()),
                MapColumn::Kast => (pct(m.kast_pct), String::new()),
                // Can be negative; maps without it last.
                MapColumn::Swing => (m.swing_pct.map(|v| (v * 100.0) as i64).unwrap_or(i64::MIN), String::new()),
                MapColumn::Mmr => (m.rating_change.map_or(i64::MIN, i64::from), String::new()),
            }
        };
        sorted.sort_by(|a, b| {
            let o = key(a).cmp(&key(b)).then(b.matches.cmp(&a.matches));
            if self.map_sort.1 { o.reverse() } else { o }
        });
        // No MMR row when none of the maps has a rated match (CS:GO).
        let rated = maps.iter().any(|m| m.rating_changes > 0);
        // The order: the cards have no column headers.
        let open = self.open == Some(Dropdown::Sort);
        let by = SORTS.iter().find(|(c, _)| *c == self.map_sort.0).map_or("Matches", |(_, l)| l);
        let by = button(row![text(format!("Sort by: {by}")).size(14), crate::icons::arrow(open)].spacing(6).align_y(Alignment::Center))
            .on_press(Msg::Open(Dropdown::Sort))
            .padding([6, 12])
            .style(style::toggle(open));
        let order = match (self.map_sort.0, self.map_sort.1) {
            (MapColumn::Map, false) => "A to Z",
            (MapColumn::Map, true) => "Z to A",
            (_, true) => "Highest first",
            (_, false) => "Lowest first",
        };
        let flip = button(text(order).size(14)).on_press(Msg::SortMaps(self.map_sort.0)).padding([6, 12]).style(style::secondary);
        let sort_bar = row![self.with_menu(Dropdown::Sort, by), flip].spacing(4).align_y(Alignment::Center);
        const NOTE: &str = "Bars: matches won (W–L–T), then rounds won on each side, counting only recorded, non-restored rounds; the tick is 50%. K/D, ADR, HS and KAST are this player's averages on the map. MMR: the Premier rating won or lost there, over the matches whose demo has the change. Matches without a demo count only in the matches won. Click a map to see its matches.";
        let grid = iced::widget::responsive(move |size| {
            let cols = (((size.width + CARD_GAP) / (CARD_MIN + CARD_GAP)).floor() as usize).max(1);
            let width = ((size.width - CARD_GAP * (cols - 1) as f32) / cols as f32).floor();
            let mut grid = column![].spacing(CARD_GAP);
            for chunk in sorted.chunks(cols) {
                let mut line = row![].spacing(CARD_GAP);
                for m in chunk {
                    line = line.push(map_card(m, width, rated));
                }
                grid = grid.push(line);
            }
            iced::widget::scrollable(column![grid, text(NOTE).size(12).color(style::MUTED)].spacing(12).padding(iced::Padding { right: 12.0, ..Default::default() })).direction(style::thin()).style(style::scroll)
                .height(Length::Fill)
                .into()
        });
        column![sort_bar, grid].spacing(8).height(Length::Fill).into()
    }

    /// The Teammates tab: the solo matches, then each regular teammate, over the selected matches;
    /// clicking a row filters the matches to it. Hide removes a stranger from the group.
    /// The Banned tab: every player in the library banned after a demo
    /// they're in, newest ban first, with "Show unbanned" also those unbanned since. A row opens the match
    /// when there's one demo of them, else their profile.
    fn banned_view<'a>(&'a self) -> Element<'a, Msg> {
        let Some(list) = &self.banned else { return text("Loading banned players…").color(style::MUTED).into() };
        let status = self.ban_sync.as_ref().map(ban_sync_line);
        let mut sorted: Vec<&pb::BannedPlayer> = list.iter().chain(self.unbanned.iter().filter(|_| self.ban_lifted)).collect();
        if sorted.is_empty() {
            let empty = container(text("Nobody in these demos was banned after them.").color(style::MUTED)).padding(12);
            return column![empty].push(status).spacing(6).into();
        }
        let secs = |t: &Option<prost_types::Timestamp>| t.as_ref().map_or(0, |t| t.seconds);
        let name = |b: &pb::BannedPlayer| b.player.as_ref().map(|p| p.current_name.to_lowercase()).unwrap_or_default();
        sorted.sort_by(|a, b| {
            let o = match self.ban_sort.0 {
                BanColumn::BannedOn => secs(&a.banned_at).cmp(&secs(&b.banned_at)),
                BanColumn::Player => name(a).cmp(&name(b)),
                BanColumn::Ban => (a.unbanned_at.is_none(), a.vac).cmp(&(b.unbanned_at.is_none(), b.vac)),
                BanColumn::LastSeen => secs(&a.last_seen).cmp(&secs(&b.last_seen)),
                BanColumn::TimeToBan => (secs(&a.banned_at) - secs(&a.last_seen)).cmp(&(secs(&b.banned_at) - secs(&b.last_seen))),
                BanColumn::Matches => a.matches.cmp(&b.matches),
            }
            .then(secs(&a.banned_at).cmp(&secs(&b.banned_at)));
            if self.ban_sort.1 { o.reverse() } else { o }
        });
        let head = |label: &'static str, c: BanColumn, w: u16| {
            let sorted = (self.ban_sort.0 == c).then_some(if self.ban_sort.1 { Icon::Down } else { Icon::Up });
            button(crate::icons::head(label, sorted))
                .on_press(Msg::SortBanned(c))
                .padding(0)
                .style(style::link)
                .width(Length::FillPortion(w))
        };
        let header = row![
            head("Banned on", BanColumn::BannedOn, 2),
            head("Player", BanColumn::Player, 4),
            head("Ban", BanColumn::Ban, 2),
            head("Last seen", BanColumn::LastSeen, 2),
            head("Time to ban", BanColumn::TimeToBan, 2),
            head("Matches", BanColumn::Matches, 1),
        ]
        .spacing(8)
        .padding([0, 12]);
        let ban_row = move |b: &'a pb::BannedPlayer| -> Element<'a, Msg> {
            let p = b.player.clone().unwrap_or_default();
            let lifted = b.unbanned_at.is_some();
            let badge = if lifted { style::unbanned_badge(b.vac, local_day(&b.unbanned_at)) } else { style::ban_badge(b.vac) };
            let cell = |t: String, w: u16| text(t).width(Length::FillPortion(w));
            let who = row![crate::avatars::view(p.steam_id, 24.0), text(p.current_name.clone())].spacing(10).align_y(Alignment::Center);
            let open = if b.only_match_id.is_empty() { Msg::OpenBannedPlayer(p.steam_id) } else { Msg::OpenMatch(b.only_match_id.clone()) };
            button(
                row![
                    cell(local_day(&b.banned_at), 2),
                    container(who).width(Length::FillPortion(4)),
                    container(badge).width(Length::FillPortion(2)),
                    cell(local_day(&b.last_seen), 2),
                    cell(time_to_ban(secs(&b.banned_at) - secs(&b.last_seen)), 2),
                    cell(b.matches.to_string(), 1),
                ]
                .spacing(8)
                .height(Length::Fill)
                .align_y(Alignment::Center),
            )
            .on_press(open)
            .padding([4, 12])
            .width(Length::Fill)
            .height(ROW_H)
            .style(move |_, status| {
                let bg = if matches!(status, button::Status::Hovered | button::Status::Pressed) { style::SURFACE_HIGH } else { style::SURFACE };
                button::Style {
                    background: Some(bg.into()),
                    text_color: if lifted { style::MUTED } else { style::TEXT },
                    border: iced::Border { radius: style::RADIUS.into(), ..Default::default() },
                    ..button::Style::default()
                }
            })
            .into()
        };
        let note = "Last seen is their last demo in your library before the ban. Bans are dated when TopFrag Stats noticed them: players not seen in the last 14 days are checked daily, so up to a day late.";
        let note = text(note).size(12).color(style::MUTED);
        column![].push(status).spacing(6).height(Length::Fill).push(header).push(paged(sorted, self.ban_first, ban_row, Msg::BannedGoTo)).push(note).into()
    }

    fn teammates_view<'a>(&'a self) -> Element<'a, Msg> {
        let Some(t) = &self.teammates else { return text("Loading teammates…").color(style::MUTED).into() };
        let source = match (t.source(), t.friends_list_private) {
            (pb::get_teammates_response::Source::SteamFriends, _) => "Regular teammates: Steam friends who've been on the team.".to_string(),
            (_, true) => "Regular teammates: anyone on the team in 5 or more matches (the Steam friends list is private).".to_string(),
            _ => "Regular teammates: anyone on the team in 5 or more matches.".to_string(),
        };
        let header = row![
            text("Teammate").size(13).color(style::MUTED).width(Length::FillPortion(4)),
            text("Matches").size(13).color(style::MUTED).width(Length::FillPortion(1)),
            text("W–L–T").size(13).color(style::MUTED).width(Length::FillPortion(2)),
            text("Win %").size(13).color(style::MUTED).width(Length::FillPortion(1)),
            text("Round win %").size(13).color(style::MUTED).width(Length::FillPortion(2)),
            text("Your K/D").size(13).color(style::MUTED).width(Length::FillPortion(1)),
            text("Your ADR").size(13).color(style::MUTED).width(Length::FillPortion(1)),
            text("").width(Length::FillPortion(1)),
        ]
        .spacing(8)
        .padding([0, 12]);
        let pct_color = |v: Option<f64>| match v {
            Some(v) if v > 50.0 => style::WIN_GREEN,
            Some(v) if v < 50.0 => style::LOSS_RED,
            _ => style::MUTED,
        };
        let line = move |who: Element<'static, Msg>, s: &pb::TeammateStats, hide: Option<u64>, open: Option<pb::PlayerSummary>, is_solo: bool| -> Element<'static, Msg> {
            let cell = |t: String, w: u16| text(t).width(Length::FillPortion(w));
            let hide: Element<'static, Msg> = match hide {
                Some(id) => button(text("Hide").size(13)).on_press(Msg::HideTeammate(id, true)).padding(0).style(style::link).into(),
                None => text("").into(),
            };
            let enabled = s.matches > 0;
            button(
                row![
                    container(who).width(Length::FillPortion(4)),
                    cell(s.matches.to_string(), 1),
                    cell(format!("{}–{}–{}", s.wins, s.losses, s.ties), 2),
                    text(format::pct(s.win_pct)).color(pct_color(s.win_pct)).width(Length::FillPortion(1)),
                    text(format::pct(s.round_win_pct)).color(pct_color(s.round_win_pct)).width(Length::FillPortion(2)),
                    cell(format::ratio(s.kd_ratio), 1),
                    cell(format::whole(s.adr), 1),
                    container(hide).width(Length::FillPortion(1)),
                ]
                .spacing(8)
                .height(Length::Fill)
                .align_y(Alignment::Center),
            )
            .on_press_maybe(enabled.then(|| Msg::OpenTeammate(open.clone())).filter(|_| is_solo || open.is_some()))
            .padding([4, 12])
            .width(Length::Fill)
            .height(ROW_H)
            .style(|_, status| {
                let bg = if matches!(status, button::Status::Hovered | button::Status::Pressed) { style::SURFACE_HIGH } else { style::SURFACE };
                button::Style {
                    background: Some(bg.into()),
                    text_color: style::TEXT,
                    border: iced::Border { radius: style::RADIUS.into(), ..Default::default() },
                    ..button::Style::default()
                }
            })
            .into()
        };
        // The solo matches first, then each teammate (None is the solo row).
        let items: Vec<Option<&pb::TeammateStats>> = std::iter::once(None).chain(t.teammates.iter().filter(|m| m.teammate.is_some()).map(Some)).collect();
        let solo = t.solo.clone().unwrap_or_default();
        let mate_row = move |item: Option<&pb::TeammateStats>| match item {
            None => line(column![text("Solo queue"), text("none of them on the team").size(12).color(style::MUTED)].into(), &solo, None, None, true),
            Some(m) => {
                let p = m.teammate.clone().unwrap_or_default();
                let mut who = row![crate::avatars::view(p.steam_id, 24.0), text(p.current_name.clone())].spacing(10).align_y(Alignment::Center);
                if p.banned {
                    who = who.push(style::ban_badge(p.vac_banned));
                }
                line(who.into(), m, Some(p.steam_id), Some(p), false)
            }
        };
        let mut foot = column![].spacing(4);
        if t.teammates.is_empty() {
            foot = foot.push(text("No regular teammates in these matches.").color(style::MUTED));
        }
        foot = foot.push(text(source).size(12).color(style::MUTED));
        if !t.hidden.is_empty() {
            let mut hidden = row![text("Hidden:").size(12).color(style::MUTED)].spacing(8).align_y(Alignment::Center);
            for p in &t.hidden {
                hidden = hidden.push(
                    button(text(format!("{} (show)", p.current_name)).size(12)).on_press(Msg::HideTeammate(p.steam_id, false)).padding(0).style(style::link),
                );
            }
            foot = foot.push(hidden.wrap());
        }
        column![header, paged(items, self.mate_first, mate_row, Msg::MatesGoTo), foot]
            .spacing(6)
            .height(Length::Fill)
            .into()
    }

    fn sort_head<'a>(&self, label: &'a str, field: SortField, portion: u16) -> Element<'a, Msg> {
        let sorted = (self.sort.0 == field).then_some(if self.sort.1 { Icon::Up } else { Icon::Down });
        button(crate::icons::head(label, sorted))
            .on_press(Msg::Sort(field))
            .padding(0)
            .style(style::link)
            .width(Length::FillPortion(portion))
            .into()
    }
}

/// "51–75 of 2,041" and the page buttons: ‹ Previous, 1 … 4 5 6 … 82, Next ›.
fn pager<'a>(first: usize, total: usize, fit: usize, go: fn(usize) -> Msg) -> Element<'a, Msg> {
    let th = |n: usize| format::thousands(n.min(i32::MAX as usize) as i32);
    let pages = total.div_ceil(fit).max(1);
    // The page the first row on screen is on (a resize can leave it mid-page).
    let current = (first / fit).min(pages - 1);
    let end = (first + fit).min(total);
    let shown = text(format!("{}–{} of {}", th(first + 1), th(end), th(total)))
        .size(13)
        .color(style::MUTED);
    if pages == 1 {
        return row![shown].height(PAGER_H).align_y(Alignment::Center).into();
    }
    let nav = |label: String, to: Option<usize>, on: bool| {
        button(text(label).size(13))
            .on_press_maybe(to.map(|p| go(p * fit)))
            .padding([6, 10])
            .style(style::toggle(on))
    };
    let mut buttons = row![nav("Previous".into(), current.checked_sub(1), false)].spacing(4).align_y(Alignment::Center);
    for p in page_numbers(current, pages) {
        buttons = buttons.push(match p {
            // The current page stays clickable: after a resize it lines the rows up with it again.
            Some(p) => Element::from(nav(th(p + 1), Some(p), p == current)),
            None => text("…").color(style::MUTED).into(),
        });
    }
    buttons = buttons.push(nav("Next".into(), (current + 1 < pages).then_some(current + 1), false));
    row![shown, iced::widget::space::horizontal(), buttons].height(PAGER_H).align_y(Alignment::Center).into()
}

/// How many rows fit a list this tall, with the page controls under them.
fn fit_rows(height: f32) -> usize {
    (((height - PAGER_H) / (ROW_H + ROW_GAP)).floor() as usize).max(1)
}

/// The Maps tab's cards: at least this wide, as many to a row as fit.
const CARD_MIN: f32 = 250.0;
const CARD_GAP: f32 = 12.0;

/// A map's card in the Maps tab: its loading screenshot from CS2 as the
/// header with the badge in the corner, then bars for the matches won and the rounds won on each
/// side, then the player's averages there. Clicking it filters the matches to the map.
fn map_card<'a>(m: &'a pb::MapStats, width: f32, rated_here: bool) -> Element<'a, Msg> {
    use iced::widget::{Space, image, stack};
    let header_h = (width * 0.42).round();
    let top = iced::border::Radius { top_left: 8.0, top_right: 8.0, bottom_left: 0.0, bottom_right: 0.0 };
    let picture: Element<'a, Msg> = match crate::mapicons::screenshot(&m.map) {
        Some(h) => image(h).width(width).height(header_h).content_fit(iced::ContentFit::Cover).border_radius(top).into(),
        None => container(Space::new()).width(width).height(header_h).style(move |_| container::Style {
            background: Some(style::SURFACE_HIGH.into()),
            border: iced::Border { radius: top, ..Default::default() },
            ..Default::default()
        })
        .into(),
    };
    // Darkened toward the bottom so the name reads on any screenshot.
    let shade = container(Space::new()).width(width).height(header_h).style(move |_| container::Style {
        background: Some(
            iced::gradient::Linear::new(iced::Radians(std::f32::consts::PI))
                .add_stop(0.0, Color { a: 0.15, ..Color::BLACK })
                .add_stop(0.5, Color { a: 0.0, ..Color::BLACK })
                .add_stop(1.0, Color { a: 0.8, ..Color::BLACK })
                .into(),
        ),
        border: iced::Border { radius: top, ..Default::default() },
        ..Default::default()
    });
    let badge: Element<'a, Msg> = match crate::mapicons::handle(&m.map) {
        Some(h) => iced::widget::svg(h).width(34).height(34).into(),
        None => Space::new().into(),
    };
    let count = if m.matches == 1 { "1 match".to_string() } else { format!("{} matches", m.matches) };
    let chip = container(text(count).size(12).color(Color::WHITE)).padding([2, 8]).style(|_| container::Style {
        background: Some(Color { a: 0.55, ..Color::BLACK }.into()),
        border: iced::Border { radius: 10.0.into(), ..Default::default() },
        ..Default::default()
    });
    let over = column![
        row![badge, iced::widget::space::horizontal(), chip].align_y(Alignment::Start),
        iced::widget::space::vertical(),
        text(format::map_name(&m.map)).font(style::BARLOW).size(26).color(Color::WHITE),
    ]
    .padding([8, 12])
    .width(width)
    .height(header_h);
    let header = stack![picture, shade, over];

    let pct_color = |v: Option<f64>| match v {
        Some(v) if v > 50.0 => style::WIN_GREEN,
        Some(v) if v < 50.0 => style::LOSS_RED,
        _ => style::MUTED,
    };
    let label = |name: &'static str, pct: Option<f64>, detail: String| {
        row![
            text(name).size(13).color(style::MUTED),
            iced::widget::space::horizontal(),
            text(detail).size(12).color(style::MUTED),
            text(format::pct(pct)).size(14).color(pct_color(pct)),
        ]
        .spacing(8)
        .align_y(Alignment::Center)
    };
    let part = |n: i32, c: Color| -> Element<'a, Msg> {
        container(Space::new()).height(6).width(Length::FillPortion(n.max(0) as u16)).style(move |_| container::Style {
            background: Some(c.into()),
            ..Default::default()
        })
        .into()
    };
    // Matches won: wins, losses and ties side by side.
    let mut results = row![].spacing(2);
    for (n, c) in [(m.wins, style::WIN_GREEN), (m.losses, style::LOSS_RED), (m.ties, style::MUTED)] {
        if n > 0 {
            results = results.push(part(n, c));
        }
    }
    // Rounds won on a side: filled in the side's color, a tick at 50%.
    let side_bar = |won: i32, lost: i32, c: Color| -> Element<'a, Msg> {
        let track = if won + lost == 0 {
            row![part(1, style::LINE)]
        } else {
            row![part(won, c), part(lost, style::LINE)]
        };
        let tick = row![
            iced::widget::space::horizontal(),
            container(Space::new()).width(1).height(10).style(|_| container::Style {
                background: Some(Color { a: 0.6, ..style::TEXT }.into()),
                ..Default::default()
            }),
            iced::widget::space::horizontal(),
        ];
        stack![container(track).height(10).align_y(iced::alignment::Vertical::Center), tick].into()
    };
    let mut averages = row![
        average(format::ratio(m.kd_ratio), "K/D", match m.kd_ratio {
            Some(v) if v >= 1.0 => style::WIN_GREEN,
            Some(_) => style::LOSS_RED,
            None => style::MUTED,
        }),
        iced::widget::space::horizontal(),
        average(format::whole(m.adr), "ADR", style::TEXT),
        iced::widget::space::horizontal(),
        average(format::pct(m.hs_pct), "HS", style::TEXT),
        iced::widget::space::horizontal(),
        average(format::pct(m.kast_pct), "KAST", style::TEXT),
        iced::widget::space::horizontal(),
        average(format::swing(m.swing_pct), "Swing", format::swing_color(m.swing_pct)),
    ];
    // The Premier rating won or lost here (in the same row).
    if rated_here {
        let color = match m.rating_change {
            Some(d) if d > 0 => style::WIN_GREEN,
            Some(d) if d < 0 => style::LOSS_RED,
            _ => style::MUTED,
        };
        let tip = match m.rating_changes {
            0 => "No rated Premier matches here.".to_string(),
            1 => "Premier rating won or lost here, over 1 rated match.".into(),
            n => format!("Premier rating won or lost here, over {n} rated matches."),
        };
        let mmr = average(m.rating_change.map_or("–".into(), crate::ratingline::signed), "MMR", color);
        averages = averages.push(iced::widget::space::horizontal()).push(iced::widget::tooltip(
            mmr,
            container(text(tip).size(13)).padding(8).style(style::menu),
            iced::widget::tooltip::Position::Top,
        ));
    }
    let won = column![label("Matches won", m.win_pct, format!("{}–{}–{}", m.wins, m.losses, m.ties)), results].spacing(5);
    let body = column![
        won,
        column![label("CT rounds", m.ct_round_win_pct, format!("{}–{}", m.ct_rounds_won, m.ct_rounds_lost)), side_bar(m.ct_rounds_won, m.ct_rounds_lost, style::CT_BLUE)].spacing(3),
        column![label("T rounds", m.t_round_win_pct, format!("{}–{}", m.t_rounds_won, m.t_rounds_lost)), side_bar(m.t_rounds_won, m.t_rounds_lost, style::T_GOLD)].spacing(3),
        container(Space::new()).width(Length::Fill).height(1).style(|_| container::Style { background: Some(style::LINE.into()), ..Default::default() }),
        averages,
    ]
    .spacing(10)
    .padding([12, 14]);
    button(column![header, body])
        .on_press(Msg::OpenMap(m.map.clone()))
        .padding(0)
        .width(width)
        .style(|_, status| {
            let hover = matches!(status, button::Status::Hovered | button::Status::Pressed);
            button::Style {
                background: Some(if hover { style::SURFACE_HIGH } else { style::SURFACE }.into()),
                text_color: style::TEXT,
                border: iced::Border { color: if hover { style::LINE } else { Color::TRANSPARENT }, width: 1.0, radius: style::RADIUS.into() },
                ..button::Style::default()
            }
        })
        .into()
}

/// One of a map card's averages: the value over its name, as wide as they are:
/// six fit the narrowest card.
fn average<'a>(value: String, name: &'a str, color: Color) -> Element<'a, Msg> {
    column![text(value).font(style::BARLOW).size(19).color(color), text(name).size(12).color(style::MUTED)]
        .spacing(0)
        .align_x(Alignment::Center)
        .into()
}

/// A list in pages (no scrolling): from row `first`, as many rows as fit, with the page controls.
fn paged<'a, T: Copy + 'a>(items: Vec<T>, first: usize, view: impl Fn(T) -> Element<'a, Msg> + 'a, go: fn(usize) -> Msg) -> Element<'a, Msg> {
    let total = items.len();
    iced::widget::responsive(move |size| {
        let fit = fit_rows(size.height);
        // A shorter list (another period, a hidden teammate) keeps a page that still exists.
        let first = first.min(total.saturating_sub(1));
        let end = (first + fit).min(total);
        let rows = column(items[first..end].iter().map(|&t| view(t))).spacing(ROW_GAP);
        column![container(rows).height(Length::Fill), pager(first, total, fit, go)].spacing(ROW_GAP).into()
    })
    .into()
}

/// A timestamp's local date, e.g. "2026-11-12".
fn local_day(t: &Option<prost_types::Timestamp>) -> String {
    t.as_ref()
        .and_then(|t| chrono::DateTime::from_timestamp(t.seconds, 0))
        .map(|t| t.with_timezone(&Local).format("%Y-%m-%d").to_string())
        .unwrap_or_default()
}

/// How long from the last demo to the ban: "same day", "13 days", "5 months", "2 years".
fn time_to_ban(secs: i64) -> String {
    let days = secs.max(0) / 86_400;
    match days {
        0 => "same day".into(),
        1 => "1 day".into(),
        2..=59 => format!("{days} days"),
        60..=729 => format!("{} months", days / 30),
        _ => format!("{} years", days / 365),
    }
}

fn head<'a>(label: &'a str, portion: u16) -> Element<'a, Msg> {
    text(label).size(13).color(style::MUTED).width(Length::FillPortion(portion)).into()
}

/// The page numbers to show around the current one: the first, the last, and two on each side,
/// with None for the gaps ("…"). A gap of one page shows its number instead.
fn page_numbers(current: usize, pages: usize) -> Vec<Option<usize>> {
    let shown = |p: usize| p == 0 || p + 1 == pages || p.abs_diff(current) <= 2;
    let mut out = Vec::new();
    for p in 0..pages {
        let lone_gap = p > 0 && shown(p - 1) && p + 1 < pages && shown(p + 1);
        if shown(p) || lone_gap {
            out.push(Some(p));
        } else if out.last() != Some(&None) {
            out.push(None);
        }
    }
    out
}

/// Played with's suggestions: how many, and over how many days.
const SUGGEST_COUNT: usize = 5;
const SUGGEST_DAYS: i64 = 90;

/// The teammates with the most matches with their demo together over the last SUGGEST_DAYS days
/// (regular teammates, as the Teammates tab counts them), for Played with's suggestions.
/// The Banned tab's status line: whether the ban checks run, and when the last one was.
/// Orange when no checks run, or none for over two hours (players
/// seen in the last two weeks are checked hourly).
fn ban_sync_line<'a>(s: &pb::BanSyncStatus) -> Element<'a, Msg> {
    use pb::ban_sync_status::Stopped;
    let now = Utc::now();
    let last = s.last_check.as_ref().map(|t| {
        if now.timestamp() - t.seconds < 60 { "just now".to_string() } else { format::ago(t, now) }
    });
    let stale = s.last_check.as_ref().is_none_or(|t| now.timestamp() - t.seconds > 2 * 3600);
    let mut line = match s.stopped() {
        Stopped::NoKey => "Ban checks are off: no Steam API key (add one in Settings).".to_string(),
        Stopped::Offline => "Ban checks are off: offline mode is on.".to_string(),
        Stopped::KeyRefused => "Ban checks are off: Steam refused the API key (change it in Settings).".to_string(),
        Stopped::Unreachable => "Ban checks: Steam is unreachable, trying again every minute.".to_string(),
        Stopped::Unspecified if s.last_check.is_none() => "Ban checks: starting…".to_string(),
        Stopped::Unspecified => format!("Ban checks: {} of {} players checked.", format::thousands(s.checked), format::thousands(s.players)),
    };
    if let Some(last) = last {
        line += &format!(" Last check {last}.");
    }
    let warn = s.stopped() != Stopped::Unspecified || (stale && s.last_check.is_some());
    text(line).size(12).color(if warn { style::BRAND_ORANGE } else { style::MUTED }).into()
}

/// Every dated match of the player, for the activity tracker.
fn activity(subject: u64) -> Task<Msg> {
    Task::perform(
        async move { Ok(client::players().get_activity(pb::GetActivityRequest { steam_id: subject }).await?.into_inner()) },
        Msg::Activity,
    )
}

fn suggest(subject: u64) -> Task<Msg> {
    let now = chrono::Utc::now();
    let ts = |t: chrono::DateTime<Utc>| prost_types::Timestamp { seconds: t.timestamp(), nanos: 0 };
    let filter = pb::MatchFilter {
        range: Some(pb::match_filter::Range::DateRange(pb::DateRange {
            start: Some(ts(now - chrono::Duration::days(SUGGEST_DAYS))),
            end: Some(ts(now + chrono::Duration::days(1))),
        })),
        demos: pb::DemoFilter::Available as i32,
        time_zone: iana_time_zone::get_timezone().unwrap_or_default(),
        ..Default::default()
    };
    Task::perform(
        async move { Ok(client::players().get_teammates(pb::GetTeammatesRequest { steam_id: subject, filter: Some(filter) }).await?.into_inner()) },
        Msg::Suggested,
    )
}

/// The mode's badge in a row, and the room for the widest (FACEIT's).
const MODE_ICON: f32 = 24.0;
const MODE_W: f32 = 36.0;

/// A row of the list; `retrying` is its "Try again" or "Check again" state (see Profile::retrying),
/// `checked` whether it was checked again and is still expired.
fn match_row<'a>(m: &'a pb::MatchSummary, now: chrono::DateTime<Utc>, retrying: Option<&Option<String>>, checked: bool) -> Element<'a, Msg> {
    let cell = |content: Element<'a, Msg>, portion: u16| container(content).width(Length::FillPortion(portion));
    let s = m.perspective_stats.as_ref();
    let missing = m.demo_unavailable();
    let parsing = m.parse_state() == pb::ParseState::Parsing;

    let when = m.start_time.as_ref().map(|t| format::ago(t, now)).unwrap_or_default();
    let mut when = column![text(when)].spacing(1);
    let mut tags: Vec<String> = Vec::new();
    match missing {
        // Checked again, the answer takes its place: two lines are all a row has room for.
        pb::DemoUnavailable::Expired if m.can_check_again && (checked || matches!(retrying, Some(Some(_)))) => {}
        pb::DemoUnavailable::Expired => tags.push("Demo expired".into()),
        pb::DemoUnavailable::DownloadFailed => tags.push("Download failed".into()),
        pb::DemoUnavailable::HistoryOnly => tags.push("Steam history".into()),
        pb::DemoUnavailable::Unspecified => {}
    }
    if parsing {
        tags.push("parsing…".into());
    }
    if m.partial {
        tags.push(format!("rounds {}–{} recorded", m.first_recorded_round, m.last_recorded_round));
    }
    let badge = crate::modebadge::icon(m.source(), m.mode(), MODE_ICON);
    // Without its badge, a mode that isn't the usual is said.
    if badge.is_none() && m.mode() != pb::GameMode::Premier && m.mode() != pb::GameMode::Competitive && m.mode() != pb::GameMode::Unspecified {
        tags.push(format::mode_name(m.mode()).into());
    }
    // A banned player's badge leads the tags line.
    let mut tag_line = row![].spacing(6).align_y(Alignment::Center);
    if m.has_banned_player {
        tag_line = tag_line.push(style::ban_badge(m.has_vac_banned_player));
    }
    if !tags.is_empty() {
        tag_line = tag_line.push(text(tags.join(" · ")).size(12).color(style::MUTED));
    }
    // A failed download is tried again automatically; this tries it now.
    if missing == pb::DemoUnavailable::DownloadFailed {
        tag_line = tag_line.push(match retrying {
            None => button(text("Try again").size(12)).on_press(Msg::TryAgain(m.id.clone())).padding(0).style(style::link).into(),
            Some(None) => Element::from(text("trying…").size(12).color(style::MUTED)),
            Some(Some(why)) => text(format!("Try again: {why}")).size(12).color(style::LOSS_RED).into(),
        });
    }
    // An expired demo with its link: Valve may have published it since.
    if missing == pb::DemoUnavailable::Expired && m.can_check_again {
        tag_line = tag_line.push(match retrying {
            None if checked => row![
                text("Not yet ·").size(12).color(style::MUTED),
                button(text("Check again").size(12)).on_press(Msg::TryAgain(m.id.clone())).padding(0).style(style::link)
            ]
            .spacing(4)
            .into(),
            None => button(text("Check again").size(12)).on_press(Msg::TryAgain(m.id.clone())).padding(0).style(style::link).into(),
            Some(None) => Element::from(text("checking…").size(12).color(style::MUTED)),
            Some(Some(why)) => text(format!("Check again: {why}")).size(12).color(style::LOSS_RED).into(),
        });
    }
    if m.has_banned_player || !tags.is_empty() || missing != pb::DemoUnavailable::Unspecified {
        when = when.push(tag_line);
    }

    // What was played, before the date: the same width in every row, so the dates line up.
    let badge: Element<'a, Msg> = match badge {
        Some(b) => {
            let (name, more) = crate::modebadge::name(m.source(), m.mode());
            let name = [Some(name), more].into_iter().flatten().collect::<Vec<_>>().join(" · ");
            iced::widget::tooltip(b, container(text(name).size(13)).padding(8).style(style::menu), iced::widget::tooltip::Position::Top).into()
        }
        None => iced::widget::Space::new().into(),
    };
    let when = row![container(badge).width(MODE_W), when].spacing(10).align_y(Alignment::Center);

    let kda = s.map(|s| format!("{} / {} / {}", s.kills, s.deaths, s.assists)).unwrap_or_default();
    let kd = s.and_then(|s| s.kd_ratio);
    let kd_color = match kd {
        Some(v) if v >= 1.0 => style::WIN_GREEN,
        Some(_) => style::LOSS_RED,
        None => style::MUTED,
    };
    let rank = |r: Option<&pb::Rank>, with_change: bool| -> Element<'static, Msg> {
        let Some(r) = r else { return text("").into() };
        let Some(icon) = crate::rankicons::view(r, 22.0, true) else { return text("").into() };
        let mut rr = row![icon].spacing(6).align_y(Alignment::Center);
        if with_change {
            if let Some((ch, cc)) = format::rank_change(r) {
                rr = rr.push(text(ch).size(13).color(cc));
            }
        }
        rr.into()
    };
    let r = row![
        cell(map_name(&m.map), 3),
        cell(when.into(), 4),
        cell(format::score(m.own_score, m.opponent_score, m.result(), 21.0, Some(style::BARLOW)), 2),
        cell(text(kda).into(), 2),
        cell(text(format::ratio(kd)).color(kd_color).into(), 1),
        cell(text(format::pct(s.and_then(|s| s.hs_pct))).into(), 1),
        cell(text(format::whole(s.and_then(|s| s.adr))).into(), 1),
        cell(rank(m.perspective_rank.as_ref(), true), 2),
        cell(rank(m.average_rank.as_ref(), false), 2),
    ]
    .spacing(8)
    .align_y(Alignment::Center);
    // Without the demo there's only a scoreboard to open.
    let dim = missing != pb::DemoUnavailable::Unspecified;
    let banned = m.has_banned_player;
    // Development only: a map whose rows look hovered (TFPARSER_UI_HOVER=de_nuke).
    let forced = cfg!(debug_assertions) && std::env::var("TFPARSER_UI_HOVER").is_ok_and(|map| m.map == map);
    // Won, lost or tied at a glance.
    let edge = match m.result() {
        pb::MatchResult::Win => style::WIN_GREEN,
        pb::MatchResult::Loss => style::LOSS_RED,
        _ => style::MUTED,
    };
    let edge = if dim { Color { a: 0.5, ..edge } } else { edge };
    let edge = container(iced::widget::Space::new().width(4).height(Length::Fill)).style(move |_| container::Style {
        background: Some(edge.into()),
        border: iced::Border { radius: 2.0.into(), ..Default::default() },
        ..Default::default()
    });
    let r = container(r).height(Length::Fill).align_y(iced::alignment::Vertical::Center);
    let line = row![container(edge).padding([8, 0]), r].spacing(ROW_LEFT - 10.0);
    let line = container(line).padding(iced::Padding { left: 6.0, right: 12.0, ..Default::default() });
    // The map's picture behind the start of the row, faded into whatever color the row has.
    let content: Element<'a, Msg> = match crate::mapicons::banner(&m.map) {
        Some(h) => {
            let (w, high) = crate::mapicons::BANNER;
            let picture = iced::widget::image(h).width(w).height(high).border_radius(style::RADIUS - 1.0).opacity(if dim { 0.5_f32 } else { 1.0 });
            iced::widget::stack![picture, line].width(Length::Fill).height(Length::Fill).into()
        }
        None => line.into(),
    };
    button(content)
        .on_press(Msg::OpenMatch(m.id.clone()))
        .padding(1)
        .width(Length::Fill)
        .height(ROW_H)
        .style(move |_, status| {
            let bg = match status {
                button::Status::Hovered | button::Status::Pressed if !dim => style::SURFACE_HIGH,
                _ if forced => style::SURFACE_HIGH,
                _ => style::SURFACE,
            };
            let hovered = !dim && (forced || matches!(status, button::Status::Hovered | button::Status::Pressed));
            // A banned player in the match tints the row red.
            let bg = if banned { style::mix(bg, style::LOSS_RED, style::BANNED_TINT) } else { bg };
            let bg = if dim { Color { a: 0.5, ..bg } } else { bg };
            button::Style {
                background: Some(bg.into()),
                text_color: style::TEXT,
                border: iced::Border { color: if hovered { style::MUTED } else { Color::TRANSPARENT }, width: 1.0, radius: style::RADIUS.into() },
                ..button::Style::default()
            }
        })
        .into()
}

/// A match row's left inset: the result's edge, then the first column.
const ROW_LEFT: f32 = 24.0;
/// The Map column: the map's badge and its name, over the row's picture.
fn map_name<'a>(map: &str) -> Element<'a, Msg> {
    if map.is_empty() {
        return text("Unknown map").size(14).color(style::MUTED).into();
    }
    let badge = crate::mapicons::handle(map).map(|h| iced::widget::svg(h).width(30).height(30));
    let name = text(format::map_name(map)).font(style::BARLOW).size(20).wrapping(iced::widget::text::Wrapping::None);
    row![badge, name].spacing(10).align_y(Alignment::Center).into()
}

/// Ban status and history: "VAC banned · VAC ban Oct 3, 2026", or the past bans
/// of an unbanned player.
fn bans(history: &[pb::BanChange]) -> Option<Element<'static, Msg>> {
    let last = history.last()?;
    let date = |c: &pb::BanChange| {
        c.noticed_at
            .as_ref()
            .and_then(|t| chrono::DateTime::<Utc>::from_timestamp(t.seconds, 0))
            .map(|t| t.with_timezone(&Local).format("%b %-d, %Y").to_string())
            .unwrap_or_default()
    };
    let kind = |c: &pb::BanChange| match c.kind() {
        pb::ban_change::Kind::VacBanned => "VAC ban",
        pb::ban_change::Kind::GameBanned => "game ban",
        pb::ban_change::Kind::Unbanned => "unbanned",
        pb::ban_change::Kind::Unspecified => "",
    };
    let events = history.iter().map(|c| format!("{} {}", kind(c), date(c))).collect::<Vec<_>>().join(" · ");
    let status: Element<'static, Msg> = match last.kind() {
        pb::ban_change::Kind::Unbanned => text("Not banned now").size(14).color(style::MUTED).into(),
        _ => {
            // A VAC ban comes first, also when a game ban followed it.
            let now = history.iter().rev().take_while(|c| c.kind() != pb::ban_change::Kind::Unbanned);
            style::ban_badge(now.into_iter().any(|c| c.kind() == pb::ban_change::Kind::VacBanned))
        }
    };
    Some(row![status, text(events).size(14).color(style::MUTED)].spacing(10).align_y(Alignment::Center).into())
}

/// "12 matches together: 8 as teammates (5 won), 4 as opponents (1 won)", from your side.
fn you_and_them(h: &pb::GetHeadToHeadResponse) -> String {
    let total = h.matches_as_teammates + h.matches_as_opponents;
    if total == 0 {
        return "You haven't played together in these matches.".into();
    }
    let matches = |n: i32| if n == 1 { "1 match".to_string() } else { format!("{n} matches") };
    let mut parts = Vec::new();
    if h.matches_as_teammates > 0 {
        parts.push(format!("{} as teammates (you won {})", h.matches_as_teammates, h.wins_as_teammates));
    }
    if h.matches_as_opponents > 0 {
        parts.push(format!("{} as opponents (you won {})", h.matches_as_opponents, h.wins_as_opponents));
    }
    format!("You and them: {} together, {}", matches(total), parts.join(", "))
}

/// A full date typed as YYYY-MM-DD; None while it's partial or invalid.
/// "Jul 8 – Dec 2, 2026", with both years when they differ.
fn date_range(from: NaiveDate, to: NaiveDate) -> String {
    if from.year() == to.year() {
        format!("{} – {}", from.format("%b %-d"), to.format("%b %-d, %Y"))
    } else {
        format!("{} – {}", from.format("%b %-d, %Y"), to.format("%b %-d, %Y"))
    }
}

fn typed_date(s: &str) -> Option<NaiveDate> {
    let s = s.trim();
    (s.len() == 10).then(|| NaiveDate::parse_from_str(s, "%Y-%m-%d").ok()).flatten()
}

/// The Demo filter's name for a choice; None for All, the unset filter.
fn demo_label(d: pb::DemoFilter) -> Option<&'static str> {
    match d {
        pb::DemoFilter::Unspecified => None,
        pb::DemoFilter::Available => Some("With demo"),
        pb::DemoFilter::Unavailable => Some("Without demo"),
        pb::DemoFilter::DownloadFailed => Some("Download failed"),
        pb::DemoFilter::Expired => Some("Demo expired"),
        pb::DemoFilter::HistoryOnly => Some("From Steam history"),
    }
}

/// A menu's checkable lines, each with how many matches it has. The menu stays open, for several.
fn checks(items: Option<Vec<(String, i32, bool, Msg)>>) -> Element<'static, Msg> {
    let note = |s: &'static str| container(text(s).size(14).color(style::MUTED)).padding([7, 10]).into();
    let Some(items) = items else { return note("Loading…") };
    if items.is_empty() {
        return note("Nothing to filter by yet.");
    }
    column(items.into_iter().map(|(label, n, on, msg)| {
        let mark = container(on.then(|| icon(Icon::Check, 12.0, style::BACKGROUND))).center(16).style(move |_| container::Style {
            background: on.then_some(style::ACCENT.into()),
            border: iced::Border { color: if on { style::ACCENT } else { style::MUTED }, width: 1.0, radius: 4.0.into() },
            ..Default::default()
        });
        let line = row![mark, text(label).size(14).width(Length::Fill), text(format::thousands(n)).size(13).color(style::MUTED)]
            .spacing(10)
            .align_y(Alignment::Center);
        button(line).on_press(msg).padding([7, 10]).width(Length::Fill).style(style::menu_item(false)).into()
    }))
    .spacing(2)
    .into()
}

/// A filter button's picks, kept short so ticking more doesn't push the other buttons around:
/// "Mirage", "Mirage +2".
fn short_list(mut names: impl Iterator<Item = String>) -> String {
    let first = names.next().unwrap_or_default();
    match names.count() {
        0 => first,
        n => format!("{first} +{n}"),
    }
}

fn toggle<T: PartialEq>(list: &mut Vec<T>, v: T, on: bool) {
    if on {
        if !list.contains(&v) {
            list.push(v);
        }
    } else {
        list.retain(|x| *x != v);
    }
}

fn h_options(me: u64, game: pb::Game) -> Task<Msg> {
    Task::perform(
        async move {
            Ok(client::matches()
                .list_filter_options(pb::ListFilterOptionsRequest { perspective_steam_id: me, game: game as i32 })
                .await?
                .into_inner())
        },
        move |r| Msg::Options(game, r),
    )
}

fn load_error(e: &client::Error) -> String {
    if e.unreachable() {
        "Can't reach TopFrag Stats' background service. Retrying when it's back.".into()
    } else if e.code == tonic::Code::Unimplemented {
        "This period isn't available yet.".into()
    } else {
        "Couldn't load your matches.".into()
    }
}

/// A set filter: highlighted, so it reads as a chip.
fn chip(_: &iced::Theme) -> container::Style {
    container::Style::default()
        .background(style::SURFACE_HIGH)
        .border(iced::Border { color: style::ACCENT, width: 1.0, radius: style::RADIUS.into() })
}

fn chip_button(_: &iced::Theme, status: button::Status) -> button::Style {
    let text_color = if matches!(status, button::Status::Hovered | button::Status::Pressed) { style::TEXT } else { style::SOFT };
    button::Style { text_color, ..button::Style::default() }
}

#[cfg(test)]
mod tests {
    use super::{page_numbers, time_to_ban};

    #[test]
    fn ban_delays() {
        let day = 86_400;
        assert_eq!(time_to_ban(3_600), "same day");
        assert_eq!(time_to_ban(day + 5), "1 day");
        assert_eq!(time_to_ban(13 * day), "13 days");
        assert_eq!(time_to_ban(150 * day), "5 months");
        assert_eq!(time_to_ban(800 * day), "2 years");
        assert_eq!(time_to_ban(-day), "same day"); // a clock oddity, not a negative delay
    }

    #[test]
    fn pages_around_current() {
        let n = |c, p| page_numbers(c, p).into_iter().map(|x| x.map_or("…".to_string(), |x| (x + 1).to_string())).collect::<Vec<_>>().join(" ");
        assert_eq!(n(0, 1), "1");
        assert_eq!(n(0, 5), "1 2 3 4 5");
        assert_eq!(n(0, 82), "1 2 3 … 82");
        assert_eq!(n(40, 82), "1 … 39 40 41 42 43 … 82");
        assert_eq!(n(4, 82), "1 2 3 4 5 6 7 … 82");
        assert_eq!(n(81, 82), "1 … 80 81 82");
    }
}
