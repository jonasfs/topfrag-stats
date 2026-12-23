//! The profile's Compare tab: players' stats side by side, one
//! column or bar per player, over the profile's period and filters. You come first (removable, and
//! back with "+ You"); on another player's profile they follow and stay, on your own you start
//! alone against the Premier tier your rating is in. Players are added from suggestions (the
//! profile's player's most frequent teammates in recent demos, as in Played with) or a search, and
//! removed with their ✕.
//!
//! Sections: the Overview table, then the fundamentals' graphs (fundamentals.rs) with the
//! Premier tiers' averages as dots, the tiers picked here.

use iced::widget::{button, column, container, row, scrollable, space, text, text_input};
use iced::{Alignment, Color, Element, Length, Task};

use crate::client;
use crate::format;
use crate::fundamentals::{self, Section, TIER_NAMES};
use crate::rpc::pb;
use crate::icons::{Icon, icon};
use crate::style;

/// The most players side by side: more don't fit a 1,000 px window.
pub const MAX_PLAYERS: usize = 6;
/// The stat names' column.
const LABEL_W: f32 = 190.0;

#[derive(Debug, Clone)]
pub enum Msg {
    Query(String),
    Found(String, client::Result<Vec<pb::PlayerSummary>>),
    Add(u64, String),
    Remove(u64),
    /// A player's stats over the filter: generation, player.
    Stats(u64, u64, client::Result<pb::GetPlayerStatsResponse>),
    Named(u64, client::Result<pb::GetPlayerResponse>),
    /// A player's fundamentals over the filter: generation, player.
    Fundamentals(u64, u64, client::Result<pb::Fundamentals>),
    Tiers(client::Result<Vec<pb::TierFundamentals>>),
    Section(Section),
    /// Show or hide a Premier tier's dots.
    Tier(usize),
    /// Your most recent Premier rating, for the default tier on your own profile.
    MyRank(client::Result<pb::GetPlayerStatsResponse>),
    /// Add yourself back, first.
    AddMe,
    /// Avatars or rank icons came in.
    Redraw,
    /// Show or hide the search results.
    ShowFound(bool),
}

/// The players' colors, in the order they're added: the profile's player first (the summary's
/// chart color), then as the summary gives out picked players' colors.
const COLORS: [Color; 6] = [
    Color::from_rgb8(0x5b, 0xa8, 0xff),
    Color::from_rgb8(0xf2, 0xc9, 0x4c),
    Color::from_rgb8(0xb8, 0x8c, 0xff),
    Color::from_rgb8(0x6f, 0xd0, 0x8c),
    Color::from_rgb8(0xff, 0x9a, 0x4d),
    Color::from_rgb8(0xff, 0x7e, 0xb6),
];

struct Player {
    id: u64,
    name: String,
    /// Into COLORS; kept while they stay.
    color: usize,
    stats: Option<client::Result<pb::GetPlayerStatsResponse>>,
    fundamentals: Option<client::Result<pb::Fundamentals>>,
}

impl Player {
    fn new(id: u64, name: String, color: usize) -> Self {
        Player { id, name, color, stats: None, fundamentals: None }
    }

    fn color(&self) -> Color {
        COLORS[self.color % COLORS.len()]
    }
}

/// What the tab is showing, for back and forward: who's compared (id, name, color), the section and
/// the tiers.
#[derive(Debug, Clone, PartialEq)]
pub struct View {
    players: Vec<(u64, String, usize)>,
    section: Section,
    shown: [bool; 6],
}

pub struct Compare {
    subject: u64,
    me: u64,
    /// Your name, kept to add you back.
    my_name: String,
    /// The tier chips were clicked: the default tier no longer applies.
    tiers_touched: bool,
    players: Vec<Player>,
    /// The profile's filter without its Played with / against; None until the tab is first opened.
    filter: Option<pb::MatchFilter>,
    generation: u64,
    query: String,
    /// The answer to the search as typed; None until it comes.
    found: Option<Vec<pb::PlayerSummary>>,
    /// The results show; a click outside or Esc hides them, a click on the field brings them back.
    found_open: bool,
    section: Section,
    tiers: Option<Vec<pb::TierFundamentals>>,
    /// The tiers whose dots are shown, by TIER_NAMES index.
    shown: [bool; 6],
}

impl Compare {
    /// You, then the profile's player if it's someone else (you always first).
    pub fn new(subject: u64, me: u64) -> Self {
        let mut players = vec![Player::new(me, String::new(), 0)];
        if subject != me {
            players.push(Player::new(subject, String::new(), 1));
        }
        // No tier until, on your own profile, your rating's tier is known.
        let shown = [false; 6];
        Compare {
            subject,
            me,
            my_name: String::new(),
            tiers_touched: false,
            players,
            filter: None,
            generation: 0,
            query: String::new(),
            found: None,
            found_open: false,
            // Development only: TFPARSER_UI_COMPARE=0…8, the section.
            section: std::env::var("TFPARSER_UI_COMPARE")
                .ok()
                .filter(|_| cfg!(debug_assertions))
                .and_then(|v| v.parse::<usize>().ok())
                .and_then(|i| Section::ALL.get(i).copied())
                .unwrap_or(Section::Overview),
            tiers: None,
            shown,
        }
    }

    /// The profile's filter changed (or the tab opened): everyone's stats again. Before the tab is
    /// first opened (`opened` false) nothing is loaded.
    pub fn set_filter(&mut self, filter: &pb::MatchFilter, opened: bool) -> Task<Msg> {
        if self.filter.is_none() && !opened {
            return Task::none();
        }
        let mut f = filter.clone();
        f.played_with.clear();
        f.played_against.clear();
        f.solo_queue = false;
        let first = self.filter.is_none();
        if !first && self.filter.as_ref() == Some(&f) {
            return Task::none();
        }
        self.filter = Some(f);
        self.generation += 1;
        let mut tasks: Vec<Task<Msg>> = Vec::new();
        for p in &mut self.players {
            (p.stats, p.fundamentals) = (None, None);
        }
        for p in &self.players {
            tasks.push(self.load(p.id));
            if first && p.name.is_empty() {
                tasks.push(name(p.id));
            }
        }
        if let Some(q) = std::env::var("TFPARSER_UI_COMPARE_SEARCH").ok().filter(|_| first && cfg!(debug_assertions)) {
            tasks.push(Task::done(Msg::Query(q)));
        }
        if first {
            tasks.push(Task::perform(
                async { Ok(client::players().get_tier_fundamentals(pb::GetTierFundamentalsRequest {}).await?.into_inner().tiers) },
                Msg::Tiers,
            ));
            // On your own profile the comparison starts with the tier you're closest to: your most
            // recent Premier rating's.
            if self.subject == self.me {
                let (me, tz) = (self.me, self.filter.as_ref().map(|f| f.time_zone.clone()).unwrap_or_default());
                tasks.push(Task::perform(
                    async move {
                        let filter = pb::MatchFilter {
                            range: Some(pb::match_filter::Range::Period(pb::Period::AllTime as i32)),
                            modes: vec![pb::GameMode::Premier as i32],
                            time_zone: tz,
                            ..Default::default()
                        };
                        Ok(client::players().get_player_stats(pb::GetPlayerStatsRequest { steam_id: me, filter: Some(filter) }).await?.into_inner())
                    },
                    Msg::MyRank,
                ));
            }
            tasks.push(crate::avatars::fetch(self.players.iter().map(|p| p.id).collect::<Vec<_>>(), Msg::Redraw));
        }
        Task::batch(tasks)
    }

    fn load(&self, id: u64) -> Task<Msg> {
        let Some(filter) = self.filter.clone() else { return Task::none() };
        let generation = self.generation;
        let stats = {
            let filter = filter.clone();
            Task::perform(
                async move { Ok(client::players().get_player_stats(pb::GetPlayerStatsRequest { steam_id: id, filter: Some(filter) }).await?.into_inner()) },
                move |r| Msg::Stats(generation, id, r),
            )
        };
        let fundamentals = Task::perform(
            async move {
                let r = client::players().get_player_fundamentals(pb::GetPlayerFundamentalsRequest { steam_id: id, filter: Some(filter) }).await?;
                Ok(r.into_inner().fundamentals.unwrap_or_default())
            },
            move |r| Msg::Fundamentals(generation, id, r),
        );
        Task::batch([stats, fundamentals])
    }

    /// Anyone but another player on their own profile.
    fn removable(&self, id: u64) -> bool {
        id == self.me || id != self.subject
    }

    pub fn seen(&self) -> View {
        View { players: self.players.iter().map(|p| (p.id, p.name.clone(), p.color)).collect(), section: self.section, shown: self.shown }
    }

    /// Shows `v` again; players no longer here are loaded again.
    pub fn restore(&mut self, v: View) -> Task<Msg> {
        let mut had = std::mem::take(&mut self.players);
        let mut tasks = Vec::new();
        for (id, name_then, color) in v.players {
            if let Some(i) = had.iter().position(|p| p.id == id) {
                self.players.push(Player { color, ..had.swap_remove(i) });
                continue;
            }
            if name_then.is_empty() {
                tasks.push(name(id));
            }
            self.players.push(Player::new(id, name_then, color));
            tasks.push(self.load(id));
        }
        self.section = v.section;
        self.shown = v.shown;
        self.query.clear();
        self.found = None;
        Task::batch(tasks)
    }

    pub fn has(&self, id: u64) -> bool {
        self.players.iter().any(|p| p.id == id)
    }

    pub fn update(&mut self, msg: Msg) -> Task<Msg> {
        match msg {
            Msg::Query(q) => {
                self.query = q.clone();
                self.found_open = true;
                if q.trim().is_empty() {
                    self.found = None;
                    return Task::none();
                }
                return Task::perform(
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
                );
            }
            Msg::Found(q, r) => {
                if q == self.query {
                    let found = r.unwrap_or_default();
                    let ids: Vec<u64> = found.iter().map(|p| p.steam_id).collect();
                    self.found = Some(found);
                    return crate::avatars::fetch(ids, Msg::Redraw);
                }
            }
            Msg::Add(id, name) => {
                if self.has(id) || self.players.len() >= MAX_PLAYERS {
                    return Task::none();
                }
                let color = (0..).find(|c| !self.players.iter().any(|p| p.color == *c)).unwrap_or(0);
                // You go first.
                let at = if id == self.me { 0 } else { self.players.len() };
                self.players.insert(at, Player::new(id, name, color));
                self.query.clear();
                self.found = None;
                return Task::batch([self.load(id), crate::avatars::fetch([id], Msg::Redraw)]);
            }
            Msg::ShowFound(on) => self.found_open = on,
            Msg::Remove(id) => {
                if self.removable(id) {
                    self.players.retain(|p| p.id != id);
                }
            }
            Msg::AddMe => {
                let name = self.my_name.clone();
                let named = if name.is_empty() { name_of(self.me) } else { Task::none() };
                return Task::batch([self.update(Msg::Add(self.me, name)), named]);
            }
            Msg::MyRank(Ok(s)) => {
                let rating = match s.latest_rank.and_then(|r| r.kind) {
                    Some(pb::rank::Kind::Premier(p)) => Some(p.rating),
                    _ => None,
                };
                if let (Some(r), false) = (rating, self.tiers_touched) {
                    let i = [5_000, 10_000, 15_000, 20_000, 25_000].iter().filter(|&&min| r >= min).count();
                    self.shown = [false; 6];
                    self.shown[i] = true;
                }
            }
            Msg::MyRank(Err(_)) => {}
            Msg::Stats(g, id, r) if g == self.generation => {
                let rank = r.as_ref().ok().map(|s| crate::rankicons::fetch(s.latest_rank.as_ref(), Msg::Redraw)).unwrap_or_else(Task::none);
                if let Some(p) = self.players.iter_mut().find(|p| p.id == id) {
                    p.stats = Some(r);
                }
                return rank;
            }
            Msg::Stats(..) => {}
            Msg::Fundamentals(g, id, r) if g == self.generation => {
                if let Some(p) = self.players.iter_mut().find(|p| p.id == id) {
                    p.fundamentals = Some(r);
                }
            }
            Msg::Fundamentals(..) => {}
            Msg::Tiers(r) => self.tiers = r.ok(),
            Msg::Section(s) => self.section = s,
            Msg::Tier(i) => {
                self.tiers_touched = true;
                if let Some(on) = self.shown.get_mut(i) {
                    *on = !*on;
                }
            }
            Msg::Named(id, Ok(r)) => {
                if id == self.me {
                    self.my_name = r.current_name.clone();
                }
                if let Some(p) = self.players.iter_mut().find(|p| p.id == id) {
                    p.name = r.current_name;
                }
            }
            Msg::Named(_, Err(_)) | Msg::Redraw => {}
        }
        Task::none()
    }

    /// The search's floating menu: the players found that aren't compared yet.
    fn results<'a>(&self, found: &'a [pb::PlayerSummary]) -> Element<'a, Msg> {
        let mut c = column![].spacing(2);
        let mut any = false;
        for p in found.iter().filter(|p| !self.has(p.steam_id)) {
            any = true;
            let add = row![
                crate::avatars::view(p.steam_id, 20.0),
                text(&p.current_name).size(14).width(Length::Fill),
                text(if p.match_count == 1 { "1 match".to_string() } else { format!("{} matches", p.match_count) }).size(13).color(style::MUTED)
            ]
            .spacing(8)
            .align_y(Alignment::Center);
            c = c.push(button(add).on_press(Msg::Add(p.steam_id, p.current_name.clone())).padding([6, 10]).width(Length::Fill).style(style::menu_item(false)));
        }
        if !any {
            c = c.push(container(text("No other player found.").size(14).color(style::MUTED)).padding(8));
        }
        container(c).padding(6).width(420).into()
    }

    /// The tab: who's compared and how to add more, then the table. `suggested` are the profile's
    /// Played with suggestions (player, matches together).
    pub fn view<'a>(&'a self, suggested: Vec<(&'a pb::PlayerSummary, i32)>, suggest_days: i64) -> Element<'a, Msg> {
        // Who's compared: a chip each in their color, ✕ but for another player on their own profile.
        let mut who = row![text("Comparing").size(12).color(style::MUTED)].spacing(6).align_y(Alignment::Center);
        for p in &self.players {
            let mut chip = row![crate::summary::ringed(crate::avatars::view(p.id, 20.0), p.color()), text(p.name.clone()).size(13)]
                .spacing(6)
                .align_y(Alignment::Center);
            if self.removable(p.id) {
                chip = chip.push(button(icon(Icon::Close, 11.0, style::MUTED)).on_press(Msg::Remove(p.id)).padding([0, 4]).style(style::link));
            }
            who = who.push(container(chip).padding([3, 8]).style(style::raised));
        }
        let mut top = column![who.wrap().vertical_spacing(4)].spacing(8);
        let full = self.players.len() >= MAX_PLAYERS;
        if full {
            top = top.push(text(format!("Up to {MAX_PLAYERS} players: remove one to add another.")).size(13).color(style::MUTED));
        } else {
            // You, once removed, back first.
            if !self.has(self.me) {
                let you = row![text("+").size(14).color(style::MUTED), crate::avatars::view(self.me, 20.0), text("You").size(13)]
                    .spacing(6)
                    .align_y(Alignment::Center);
                top = top.push(button(you).on_press(Msg::AddMe).padding([4, 10]).style(style::secondary));
            }
            let suggested: Vec<_> = suggested.into_iter().filter(|(p, _)| !self.has(p.steam_id)).take(6).collect();
            if self.query.trim().is_empty() && !suggested.is_empty() {
                let mut chips = row![text(format!("Most demos together, last {suggest_days} days")).size(12).color(style::MUTED)]
                    .spacing(6)
                    .align_y(Alignment::Center);
                for (p, n) in suggested {
                    let label = row![
                        text("+").size(14).color(style::MUTED),
                        crate::avatars::view(p.steam_id, 20.0),
                        text(p.current_name.clone()).size(13),
                        text(n.to_string()).size(12).color(style::MUTED)
                    ]
                    .spacing(6)
                    .align_y(Alignment::Center);
                    chips = chips.push(button(label).on_press(Msg::Add(p.steam_id, p.current_name.clone())).padding([4, 10]).style(style::secondary));
                }
                top = top.push(chips.wrap().vertical_spacing(6));
            }
            let field = text_input("Add a player: name, SteamID or profile link", &self.query).style(style::input).on_input(Msg::Query).padding(8).width(420);
            let results = self.found.as_ref().filter(|_| self.found_open).map(|f| self.results(f));
            top = top.push(crate::dropdown::dropdown(field, results, Msg::ShowFound(false)).on_press(Msg::ShowFound(true)));
        }
        // The sections, and for the graphs the tiers to show.
        let mut bar = row![].spacing(4).align_y(Alignment::Center);
        // Aim is CS2's only.
        for s in Section::ALL.into_iter().filter(|&s| s != Section::Aim || !self.csgo()) {
            bar = bar.push(button(text(s.name()).size(13)).on_press(Msg::Section(s)).padding([4, 10]).style(style::toggle(s == self.section)));
        }
        let mut page = column![top, bar.wrap().vertical_spacing(4)].spacing(12);
        if self.section != Section::Overview {
            page = page.push(self.tier_picker());
        }
        page.push(iced::widget::responsive(|size| {
            // CT vs T's cards go two by two when there's room.
            let body: Element<'_, Msg> = if self.section == Section::Overview { self.table() } else { self.graphs(size.width >= 1100.0) };
            scrollable(container(body).padding(iced::Padding { right: 12.0, ..Default::default() })).direction(style::thin()).style(style::scroll).height(Length::Fill).into()
        }))
        .into()
    }

    /// "Premier tiers": a chip per tier in its rating color, on when its dots are shown.
    fn tier_picker(&self) -> Element<'_, Msg> {
        if self.csgo() {
            return text("Premier tier averages are CS2's: none over CS:GO matches.").size(12).color(style::MUTED).into();
        }
        let mut r = row![text("Premier tier averages").size(12).color(style::MUTED)].spacing(6).align_y(Alignment::Center);
        for (i, name) in TIER_NAMES.iter().enumerate() {
            let color = fundamentals::tier_color(i);
            let few = self.tiers.as_ref().and_then(|t| t.get(i)).and_then(|t| t.fundamentals.as_ref()).map_or(true, |f| f.rounds < fundamentals::FEW_TIER_ROUNDS);
            let on = self.shown[i];
            let label = row![fundamentals::swatch(if on { color } else { Color { a: 0.35, ..color } }, 10.0), text(*name).size(13)]
                .spacing(6)
                .align_y(Alignment::Center);
            let chip = button(label).on_press(Msg::Tier(i)).padding([3, 10]).style(style::toggle(on));
            r = r.push(if few {
                iced::widget::tooltip(
                    chip,
                    container(text("Few rounds at this rating in your library: a rough average.").size(13)).padding(8).style(style::menu),
                    iced::widget::tooltip::Position::Top,
                )
                .into()
            } else {
                Element::from(chip)
            });
        }
        match &self.tiers {
            None => r = r.push(text("Loading…").size(12).color(style::MUTED)),
            Some(_) => {}
        }
        r.wrap().vertical_spacing(4).into()
    }

    /// The filter is on CS:GO: Premier's tiers don't apply.
    fn csgo(&self) -> bool {
        self.filter.as_ref().is_some_and(|f| f.game == pb::Game::Csgo as i32)
    }

    fn graphs(&self, wide: bool) -> Element<'_, Msg> {
        let rows: Vec<fundamentals::Row<'_>> = self
            .players
            .iter()
            .map(|p| fundamentals::Row { name: &p.name, color: p.color(), counts: p.fundamentals.as_ref().and_then(|r| r.as_ref().ok()) })
            .collect();
        let tiers: Vec<fundamentals::TierRow<'_>> = match &self.tiers {
            _ if self.csgo() => Vec::new(),
            Some(t) => t.iter().enumerate().filter(|(i, _)| self.shown.get(*i).copied().unwrap_or(false)).map(|(index, tier)| fundamentals::TierRow { index, tier }).collect(),
            None => Vec::new(),
        };
        let section = if self.section == Section::Aim && self.csgo() { Section::Overview } else { self.section };
        if section == Section::Sides {
            return fundamentals::sides(&rows, &tiers, wide);
        }
        fundamentals::view(section, &rows, &tiers)
    }

    fn table(&self) -> Element<'_, Msg> {
        // The players' heads: avatar, name, rank, and ✕ but for the profile's player.
        let mut head = row![space::horizontal().width(LABEL_W)].spacing(8).align_y(Alignment::End);
        for p in &self.players {
            let mut c = column![crate::summary::ringed(crate::avatars::view(p.id, 40.0), p.color()), text(p.name.clone()).font(style::BARLOW).size(18)]
                .spacing(4)
                .align_x(Alignment::Center);
            if let Some(r) = self.stats(p).and_then(|s| s.latest_rank.as_ref()).and_then(|r| crate::rankicons::view(r, 16.0, true)) {
                c = c.push(r);
            }
            head = head.push(container(c).width(Length::FillPortion(1)).center_x(Length::FillPortion(1)));
        }

        let mut rows = column![head].spacing(0);
        for (title, group) in groups() {
            rows = rows.push(container(text(title).size(13).color(style::TEXT)).padding(iced::Padding { top: 14.0, bottom: 6.0, left: 8.0, right: 0.0 }));
            for (i, s) in group.into_iter().enumerate() {
                rows = rows.push(self.stat_row(s, i % 2 == 0));
            }
        }
        container(rows).padding([0, 4]).into()
    }

    fn stats<'a>(&'a self, p: &'a Player) -> Option<&'a pb::GetPlayerStatsResponse> {
        p.stats.as_ref().and_then(|r| r.as_ref().ok())
    }

    /// One stat across the players: of two or more values, the best in green and the worst in red.
    fn stat_row(&self, s: Stat, shaded: bool) -> Element<'_, Msg> {
        let values: Vec<Option<f64>> = self.players.iter().map(|p| self.stats(p).filter(|x| x.matches > 0).and_then(|x| (s.value)(x))).collect();
        let present: Vec<f64> = values.iter().flatten().copied().collect();
        let lo = present.iter().copied().fold(f64::INFINITY, f64::min);
        let hi = present.iter().copied().fold(f64::NEG_INFINITY, f64::max);
        // All the same, or fewer than two: neither.
        let (best, worst) = match s.better {
            _ if present.len() < 2 || hi - lo <= 1e-9 => (None, None),
            Better::Higher => (Some(hi), Some(lo)),
            Better::Lower => (Some(lo), Some(hi)),
            _ => (None, None),
        };
        let mut label = row![text(s.label).size(14).color(style::MUTED)].spacing(6).align_y(Alignment::Center);
        if let Some(t) = s.tip {
            label = label.push(style::info(t));
        }
        let mut r = row![container(label).width(LABEL_W)].spacing(8).align_y(Alignment::Center);
        for (p, v) in self.players.iter().zip(&values) {
            let cell: Element<'_, Msg> = match (&p.stats, v) {
                (None, _) => text("…").color(style::MUTED).into(),
                (Some(Err(_)), _) => text("error").size(13).color(style::LOSS_RED).into(),
                (Some(Ok(st)), Some(v)) if st.matches > 0 => {
                    let is = |x: Option<f64>| x.is_some_and(|x| (v - x).abs() <= 1e-9);
                    let color = if is(best) {
                        style::WIN_GREEN
                    } else if is(worst) {
                        style::LOSS_RED
                    } else {
                        style::TEXT
                    };
                    text((s.show)(st, *v)).size(15).color(color).into()
                }
                _ => text("–").color(style::MUTED).into(),
            };
            r = r.push(container(cell).width(Length::FillPortion(1)).center_x(Length::FillPortion(1)));
        }
        container(r)
            .padding([5, 8])
            .style(move |_| container::Style {
                background: shaded.then(|| iced::Background::Color(Color { a: 0.5, ..style::SURFACE })),
                border: iced::Border { radius: style::RADIUS.into(), ..iced::Border::default() },
                ..Default::default()
            })
            .into()
    }
}

fn name_of(id: u64) -> Task<Msg> {
    name(id)
}

fn name(id: u64) -> Task<Msg> {
    Task::perform(
        async move { Ok(client::players().get_player(pb::GetPlayerRequest { steam_id: id }).await?.into_inner()) },
        move |r| Msg::Named(id, r),
    )
}

/// Which way is better, for the green: Neither for counts and shares that aren't good or bad.
#[derive(Clone, Copy)]
enum Better {
    Higher,
    Lower,
    Neither,
}

struct Stat {
    label: &'static str,
    tip: Option<&'static str>,
    value: fn(&pb::GetPlayerStatsResponse) -> Option<f64>,
    /// The value as shown; the stats too, for W–L.
    show: fn(&pb::GetPlayerStatsResponse, f64) -> String,
    better: Better,
}

fn st(
    label: &'static str,
    tip: Option<&'static str>,
    value: fn(&pb::GetPlayerStatsResponse) -> Option<f64>,
    show: fn(&pb::GetPlayerStatsResponse, f64) -> String,
    better: Better,
) -> Stat {
    Stat { label, tip, value, show, better }
}

fn pct(_: &pb::GetPlayerStatsResponse, v: f64) -> String {
    format!("{v:.0}%")
}
fn one(_: &pb::GetPlayerStatsResponse, v: f64) -> String {
    format!("{v:.1}")
}
fn whole(_: &pb::GetPlayerStatsResponse, v: f64) -> String {
    format!("{v:.0}")
}

/// Trades & utility as on the summary: per 100 rounds, shares of deaths, per round.
fn tu(s: &pb::GetPlayerStatsResponse) -> Option<&pb::TradeUtilityStats> {
    s.trade_utility.as_ref().filter(|u| u.rounds > 0)
}
fn per100(s: &pb::GetPlayerStatsResponse, n: fn(&pb::TradeUtilityStats) -> i32) -> Option<f64> {
    tu(s).map(|u| 100.0 * n(u) as f64 / u.rounds as f64)
}
fn of_deaths(s: &pb::GetPlayerStatsResponse, n: fn(&pb::TradeUtilityStats) -> i32) -> Option<f64> {
    tu(s).filter(|u| u.deaths > 0).map(|u| 100.0 * n(u) as f64 / u.deaths as f64)
}

fn groups() -> Vec<(&'static str, Vec<Stat>)> {
    use Better::*;
    vec![
        (
            "Results",
            vec![
                st("Matches", None, |s| Some(s.matches as f64), whole, Neither),
                st(
                    "W–L",
                    None,
                    |s| Some(s.wins as f64),
                    |s, _| if s.ties > 0 { format!("{}–{}–{}", s.wins, s.losses, s.ties) } else { format!("{}–{}", s.wins, s.losses) },
                    Neither,
                ),
                st("Win rate", None, |s| s.win_pct, pct, Higher),
            ],
        ),
        (
            "Aim & impact",
            vec![
                st("K/D", None, |s| s.kd_ratio, |_, v| format!("{v:.2}"), Higher),
                st("ADR", None, |s| s.adr, whole, Higher),
                st("HS", None, |s| s.hs_pct, pct, Higher),
                st("KAST", None, |s| s.kast_pct, pct, Higher),
                st("Swing", Some(style::SWING_TIP), |s| s.swing_pct, |_, v| format::swing(Some(v)), Higher),
                st("Counter-strafing", Some(style::COUNTER_STRAFING_TIP), |s| s.counter_strafing_pct, pct, Higher),
                st("HS deaths", Some(style::HS_DEATHS_TIP), |s| s.hs_deaths_pct, pct, Lower),
                st("Crosshair placement", Some(style::PLACEMENT_TIP), |s| s.aim.and_then(|a| a.placement), |_, v| format!("{v:.1}°"), Lower),
                st("Crosshair height", Some(style::HEIGHT_TIP), |s| s.aim.and_then(|a| a.height), |_, v| format!("{v:.2}°"), Lower),
                st("Time to damage", Some(style::TIME_TO_DAMAGE_TIP), |s| s.aim.and_then(|a| a.time_to_damage_ms), |_, v| format!("{v:.0} ms"), Lower),
            ],
        ),
        (
            "Trades & utility",
            vec![
                st("Trade kills /100 rounds", None, |s| per100(s, |u| u.trade_kills), one, Higher),
                st("Deaths traded", None, |s| of_deaths(s, |u| u.traded_deaths), pct, Higher),
                st("Missed trades /100 rounds", Some(style::MISSED_TRADES_TIP), |s| per100(s, |u| u.missed_trades), one, Lower),
                st("Untradeable deaths", Some(style::NO_TRADE_SHARE_TIP), |s| of_deaths(s, |u| u.untradeable_deaths), pct, Lower),
                st("Team-flashed deaths /100", None, |s| per100(s, |u| u.team_flash_deaths), one, Lower),
                st("HE damage /round", None, |s| tu(s).map(|u| u.he_damage as f64 / u.rounds as f64), one, Higher),
                st("Fire damage /round", None, |s| tu(s).map(|u| u.fire_damage as f64 / u.rounds as f64), one, Higher),
                st("Utility assists /100 rounds", Some(style::UTILITY_ASSISTS_TIP), |s| per100(s, |u| u.utility_assists()), one, Higher),
                st(
                    "Nades unused /death",
                    Some(style::UNUSED_UTILITY_TIP),
                    |s| tu(s).filter(|u| u.deaths > 0).map(|u| u.unused_utility as f64 / u.deaths as f64),
                    |_, v| format!("{v:.2}"),
                    Lower,
                ),
            ],
        ),
    ]
}
