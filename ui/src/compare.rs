//! The profile's Compare tab: players' stats side by side, one
//! column or bar per player, over the profile's period and filters. You come first (removable, and
//! back from the add menu); on another player's profile they follow and stay, on your own you start
//! alone against the Premier tier your rating is in. Players are added from suggestions (the
//! profile's player's most frequent teammates in recent demos, as in Played with) or a search, and
//! removed with their ✕.
//!
//! Sections: the Overview's cards of numbers, then the fundamentals' graphs (fundamentals.rs) with the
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
const LABEL_W: f32 = 170.0;
/// A stat's line in a card, and the rule over it.
const LINE_H: f32 = 35.0;
const RULE_H: f32 = 1.0;
/// The add menu's width.
const MENU_W: f32 = 380.0;
/// The add menu's search field.
const SEARCH: &str = "compare-search";
/// From this width the Overview's cards go two by two.
const WIDE: f32 = 1100.0;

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
    /// Open or close the menu that adds a player.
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
    /// The add menu is open; a click outside or Esc closes it.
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
                self.found_open = false;
                return Task::batch([self.load(id), crate::avatars::fetch([id], Msg::Redraw)]);
            }
            Msg::ShowFound(on) => {
                self.found_open = on;
                self.query.clear();
                self.found = None;
                if on {
                    return iced::widget::operation::focus(SEARCH);
                }
            }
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

    /// The menu that adds a player: a search, and until something's typed you (once removed) and the
    /// suggestions.
    fn add_menu<'a>(&'a self, suggested: Vec<(&'a pb::PlayerSummary, i32)>, suggest_days: i64) -> Element<'a, Msg> {
        let line = |id: u64, name: String, note: String, msg: Msg| {
            let l = row![crate::avatars::view(id, 22.0), text(name).size(14).width(Length::Fill), text(note).size(12).color(style::MUTED)]
                .spacing(8)
                .align_y(Alignment::Center);
            button(l).on_press(msg).padding([6, 10]).width(Length::Fill).style(style::menu_item(false))
        };
        let matches = |n: i32| if n == 1 { "1 match".to_string() } else { format!("{n} matches") };
        let field = text_input("Name, SteamID or profile link", &self.query).id(SEARCH).style(style::input).on_input(Msg::Query).padding(8);
        let mut c = column![container(field).padding(iced::Padding::ZERO.bottom(6))].spacing(2);
        if self.query.trim().is_empty() {
            if !self.has(self.me) {
                c = c.push(line(self.me, "You".into(), String::new(), Msg::AddMe));
            }
            let mut suggested = suggested.into_iter().filter(|(p, _)| !self.has(p.steam_id)).take(6).peekable();
            if suggested.peek().is_some() {
                c = c.push(container(text(format!("Most played with, last {suggest_days} days")).size(12).color(style::MUTED)).padding([6, 10]));
            }
            for (p, n) in suggested {
                c = c.push(line(p.steam_id, p.current_name.clone(), matches(n), Msg::Add(p.steam_id, p.current_name.clone())));
            }
        } else if let Some(found) = &self.found {
            let mut any = false;
            for p in found.iter().filter(|p| !self.has(p.steam_id)) {
                any = true;
                c = c.push(line(p.steam_id, p.current_name.clone(), matches(p.match_count), Msg::Add(p.steam_id, p.current_name.clone())));
            }
            if !any {
                c = c.push(container(text("No other player found.").size(14).color(style::MUTED)).padding(8));
            }
        }
        container(c).padding(8).width(MENU_W).into()
    }

    /// Who's compared: each player's name, rank and record, ✕ but for another player on their own
    /// profile, and a button to add more.
    fn who<'a>(&'a self, suggested: Vec<(&'a pb::PlayerSummary, i32)>, suggest_days: i64) -> Element<'a, Msg> {
        let mut who = row![].spacing(8).align_y(Alignment::Center);
        for p in &self.players {
            let mut name = row![text(&p.name).font(style::BARLOW).size(18).wrapping(text::Wrapping::None)].spacing(8).align_y(Alignment::Center);
            if let Some(r) = self.stats(p).and_then(|s| s.latest_rank.as_ref()).and_then(|r| crate::rankicons::view(r, 14.0, true)) {
                name = name.push(r);
            }
            let about = match &p.stats {
                None => "…".to_string(),
                Some(Err(_)) => "couldn't load".to_string(),
                Some(Ok(s)) => record(s),
            };
            let mut card = row![
                crate::summary::ringed(crate::avatars::view(p.id, 32.0), p.color()),
                column![name, text(about).size(12).color(style::MUTED)].spacing(1)
            ]
            .spacing(10)
            .align_y(Alignment::Center);
            if self.removable(p.id) {
                card = card.push(button(icon(Icon::Close, 12.0, style::MUTED)).on_press(Msg::Remove(p.id)).padding(4).style(style::link));
            }
            who = who.push(container(card).padding([7, 12]).style(style::card));
        }
        if self.players.len() < MAX_PLAYERS {
            let add = button(text("+ Add a player").size(14)).on_press(Msg::ShowFound(!self.found_open)).padding([8, 14]).style(style::secondary);
            let menu = self.found_open.then(|| self.add_menu(suggested, suggest_days));
            who = who.push(crate::dropdown::dropdown(add, menu, Msg::ShowFound(false)));
        } else {
            who = who.push(text(format!("Up to {MAX_PLAYERS} players")).size(12).color(style::MUTED));
        }
        who.wrap().vertical_spacing(8).into()
    }

    /// The tab: who's compared, the sections, then the picked one. `suggested` are the profile's
    /// Played with suggestions (player, matches together).
    pub fn view<'a>(&'a self, suggested: Vec<(&'a pb::PlayerSummary, i32)>, suggest_days: i64) -> Element<'a, Msg> {
        let top = self.who(suggested, suggest_days);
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
            let wide = size.width >= WIDE;
            let body: Element<'_, Msg> = if self.section == Section::Overview { self.overview(wide) } else { self.graphs(wide) };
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

    /// A card per group of stats, two by two when there's room: the one with fewer stats filled
    /// up to the other's height.
    fn overview(&self, wide: bool) -> Element<'_, Msg> {
        let mut cards = groups().into_iter().map(|(title, stats)| self.card(title, stats));
        let alone = |card| container(card).style(style::card).width(Length::Fill);
        let mut page = column![].spacing(12);
        while let Some((a, a_lines)) = cards.next() {
            match cards.next() {
                Some((b, b_lines)) if wide => {
                    // Not Length::Fill: a row takes its height from the children before it only.
                    let fill = |lines: usize| space::vertical().height((a_lines.max(b_lines) - lines) as f32 * (LINE_H + RULE_H));
                    let whole = |card, lines| container(column![card, fill(lines)]).style(style::card).width(Length::Fill);
                    page = page.push(row![whole(a, a_lines), whole(b, b_lines)].spacing(12));
                }
                Some((b, _)) => page = page.push(alone(a)).push(alone(b)),
                None => page = page.push(alone(a)),
            }
        }
        page.into()
    }

    /// A group's card: its title and the players' names over their columns, then a line per stat.
    /// Stats nobody has a value for (aim over CS:GO matches) are left out once everyone loaded. With
    /// how many stats it shows.
    fn card(&self, title: &'static str, stats: Vec<Stat>) -> (Element<'_, Msg>, usize) {
        let mut head = row![container(text(title).font(style::BARLOW).size(18)).width(LABEL_W)].spacing(8).align_y(Alignment::Center);
        for p in &self.players {
            let name = text(&p.name).size(13).color(p.color()).wrapping(text::Wrapping::None);
            head = head.push(container(name).width(Length::Fill).align_x(Alignment::End).clip(true));
        }
        let mut c = column![container(head).padding(iced::Padding::ZERO.bottom(6))];
        let mut lines = 0;
        let loaded = self.players.iter().all(|p| p.stats.is_some() && p.fundamentals.is_some());
        for s in stats {
            let values: Vec<Option<f64>> = self.players.iter().map(|p| self.data(p).and_then(|d| (s.value)(&d))).collect();
            if loaded && values.iter().all(Option::is_none) {
                continue;
            }
            c = c.push(container(space::horizontal().height(RULE_H)).width(Length::Fill).style(|_| container::Style::default().background(style::LINE)));
            c = c.push(self.stat_row(&s, &values));
            lines += 1;
        }
        (container(c).padding([14, 18]).into(), lines)
    }

    /// Both of a player's answers, once they have matches.
    fn data<'a>(&'a self, p: &'a Player) -> Option<Data<'a>> {
        let stats = self.stats(p).filter(|s| s.matches > 0)?;
        Some(Data { stats, counts: p.fundamentals.as_ref()?.as_ref().ok()? })
    }

    fn stats<'a>(&'a self, p: &'a Player) -> Option<&'a pb::GetPlayerStatsResponse> {
        p.stats.as_ref().and_then(|r| r.as_ref().ok())
    }

    /// One stat across the players, the best and the worst colored.
    fn stat_row(&self, s: &Stat, values: &[Option<f64>]) -> Element<'_, Msg> {
        let mut label = row![text(s.label).size(14).color(style::MUTED)].spacing(6).align_y(Alignment::Center);
        if let Some(t) = s.tip {
            label = label.push(style::info(t));
        }
        let mut r = row![container(label).width(LABEL_W)].spacing(8).align_y(Alignment::Center);
        let shown: Vec<Option<String>> = values.iter().map(|v| v.map(s.show)).collect();
        let marks = if s.neutral { vec![Mark::None; values.len()] } else { marks(values, &shown, s.lower) };
        for ((p, v), mark) in self.players.iter().zip(shown).zip(marks) {
            let failed = matches!(p.stats, Some(Err(_))) || matches!(p.fundamentals, Some(Err(_)));
            let cell: Element<'_, Msg> = match v {
                Some(v) => text(v)
                    .size(16)
                    .color(match mark {
                        Mark::Best => style::WIN_GREEN,
                        Mark::Worst => style::LOSS_RED,
                        Mark::None => style::TEXT,
                    })
                    .into(),
                None if failed => text("error").size(13).color(style::LOSS_RED).into(),
                None if p.stats.is_none() || p.fundamentals.is_none() => text("…").color(style::MUTED).into(),
                None => text("–").color(style::MUTED).into(),
            };
            let cell = match s.about.and_then(|about| about(&self.data(p)?)) {
                Some(about) => iced::widget::tooltip(
                    cell,
                    container(text(about).size(13)).max_width(380).padding(8).style(style::menu),
                    iced::widget::tooltip::Position::Bottom,
                )
                .into(),
                None => cell,
            };
            r = r.push(container(cell).width(Length::Fill).align_x(Alignment::End));
        }
        container(r).center_y(LINE_H).into()
    }
}

/// "318 matches · 164–129–25".
fn record(s: &pb::GetPlayerStatsResponse) -> String {
    match s.matches {
        0 => return "no matches here".into(),
        1 => return "1 match".into(),
        _ => {}
    }
    let ties = if s.ties > 0 { format!("–{}", s.ties) } else { String::new() };
    format!("{} matches · {}–{}{ties}", s.matches, s.wins, s.losses)
}

#[derive(Debug, Clone, Copy, PartialEq)]
enum Mark {
    Best,
    Worst,
    None,
}

/// The best value, and the worst when three or more have one: of two, the other is plain enough.
/// Values that read the same count as the same, so nobody wins by a hidden decimal, and one that
/// more than half share isn't marked.
fn marks(values: &[Option<f64>], shown: &[Option<String>], lower: bool) -> Vec<Mark> {
    let present: Vec<usize> = (0..values.len()).filter(|&i| values[i].is_some()).collect();
    let key = |i: usize| values[i].map_or(0.0, |v| if lower { -v } else { v });
    let best = present.iter().copied().max_by(|&a, &b| key(a).total_cmp(&key(b)));
    let worst = present.iter().copied().min_by(|&a, &b| key(a).total_cmp(&key(b)));
    let (Some(best), Some(worst)) = (best, worst) else { return vec![Mark::None; values.len()] };
    if shown[best] == shown[worst] {
        return vec![Mark::None; values.len()];
    }
    let common = |v: &Option<String>| 2 * shown.iter().filter(|x| *x == v).count() > present.len();
    shown
        .iter()
        .map(|v| match v {
            None => Mark::None,
            v if common(v) => Mark::None,
            v if *v == shown[best] => Mark::Best,
            v if *v == shown[worst] && present.len() > 2 => Mark::Worst,
            _ => Mark::None,
        })
        .collect()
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

/// What a player's stats are read from.
struct Data<'a> {
    stats: &'a pb::GetPlayerStatsResponse,
    counts: &'a pb::Fundamentals,
}

struct Stat {
    label: &'static str,
    tip: Option<&'static str>,
    value: fn(&Data) -> Option<f64>,
    show: fn(f64) -> String,
    /// Lower is better.
    lower: bool,
    /// A way of playing, neither better nor worse: not colored.
    neutral: bool,
    /// What a player's number covers, for its own tooltip.
    about: Option<fn(&Data) -> Option<String>>,
}

fn pct(v: f64) -> String {
    format!("{v:.0}%")
}
fn one(v: f64) -> String {
    format!("{v:.1}")
}
/// `n` out of `of`, times `scale`.
fn rate(n: i32, of: i32, scale: f64) -> Option<f64> {
    (of > 0).then(|| scale * n as f64 / of as f64)
}
fn openings(f: &pb::Fundamentals) -> (i32, i32) {
    let (ct, t) = (f.ct.unwrap_or_default(), f.t.unwrap_or_default());
    (ct.opening_kills + t.opening_kills, ct.opening_deaths + t.opening_deaths)
}
/// The average of `n` times that add up to `ms`.
fn seconds(ms: i64, n: i32) -> Option<f64> {
    (n > 0).then(|| ms as f64 / 1000.0 / n as f64)
}
fn deaths(f: &pb::Fundamentals) -> i32 {
    f.ct.unwrap_or_default().deaths + f.t.unwrap_or_default().deaths
}

/// The Overview: how they do overall, then the few numbers that sum up the other sections. The
/// rest is in those.
fn groups() -> Vec<(&'static str, Vec<Stat>)> {
    let st = |label, tip, value, show| Stat { label, tip, value, show, lower: false, neutral: false, about: None };
    let low = |label, tip, value, show| Stat { label, tip, value, show, lower: true, neutral: false, about: None };
    let style_of = |label, tip, value, show| Stat { label, tip, value, show, lower: false, neutral: true, about: None };
    vec![
        (
            "Overall",
            vec![
                st("Win rate", None, |d| d.stats.win_pct, pct),
                Stat {
                    about: Some(|d| d.stats.rating_change.as_ref().map(crate::summary::rating_tip)),
                    ..st(
                        "MMR Delta",
                        Some("How the Premier rating moved, over the matches in your library. Point at a number for what it covers."),
                        |d| d.stats.rating_change.as_ref().map(|c| f64::from(c.change)),
                        |v| crate::ratingline::signed(v as i32),
                    )
                },
                st("K/D", None, |d| d.stats.kd_ratio, |v| format!("{v:.2}")),
                st("ADR", None, |d| d.stats.adr, |v| format!("{v:.0}")),
                low("DPR", Some("Deaths per round."), |d| rate(deaths(d.counts), d.counts.rounds, 1.0), |v| format!("{v:.2}")),
                st("KAST", None, |d| d.stats.kast_pct, pct),
                st("Swing", Some(style::SWING_TIP), |d| d.stats.swing_pct, |v| format::swing(Some(v))),
            ],
        ),
        (
            "Impact",
            vec![
                st("Multi-kill rounds", Some("Rounds with 2 or more kills, per 100 rounds."), |d| {
                    rate(d.counts.multi_kills.iter().sum(), d.counts.rounds, 100.0)
                }, one),
                style_of(
                    "Time to first kill",
                    Some("How far into the round they get their own first kill, on average, over the rounds where they get one. It says how they play, not how well."),
                    |d| seconds(d.counts.first_kill_ms, d.counts.first_kill_rounds),
                    |v| format!("{v:.1} s"),
                ),
                style_of(
                    "Time to death",
                    Some("How far into the round they die, on average, over the rounds where they die. It says how they play, not how well."),
                    |d| seconds(d.counts.death_ms, d.counts.timed_deaths),
                    |v| format!("{v:.1} s"),
                ),
                st("Opening duels won", Some("Opening kills out of opening duels: the round's first kill, theirs or on them."), |d| {
                    let (k, l) = openings(d.counts);
                    rate(k, k + l, 100.0)
                }, pct),
                st("Trade success", Some("Trade kills out of trade chances (trade kills and missed trades)."), |d| {
                    rate(d.counts.trade_kills, d.counts.trade_kills + d.counts.missed_trades, 100.0)
                }, pct),
                st("Clutches won", Some("Rounds won as the last alive, against 1 to 5 enemies."), |d| {
                    rate(d.counts.clutches_won.iter().sum(), d.counts.clutches.iter().sum(), 100.0)
                }, pct),
            ],
        ),
        (
            "Aim",
            vec![
                st("Headshots", Some("The share of kills that were headshots."), |d| d.stats.hs_pct, pct),
                st("Counter-strafing", Some(style::COUNTER_STRAFING_TIP), |d| d.stats.counter_strafing_pct, pct),
                low("Crosshair placement", Some(style::PLACEMENT_TIP), |d| d.stats.aim.and_then(|a| a.placement), |v| format!("{v:.1}°")),
                low("Time to damage", Some(style::TIME_TO_DAMAGE_TIP), |d| d.stats.aim.and_then(|a| a.time_to_damage_ms), |v| format!("{v:.0} ms")),
            ],
        ),
        (
            "Utility",
            vec![
                st("Enemies flashed", Some("Per 100 rounds."), |d| rate(d.counts.enemies_flashed, d.counts.rounds, 100.0), one),
                st("Utility assists", Some(style::UTILITY_ASSISTS_TIP), |d| rate(d.counts.utility_assists, d.counts.utility_rounds, 100.0), one),
                st("Utility damage", Some("HE and fire damage per round."), |d| {
                    rate(d.counts.he_damage + d.counts.fire_damage, d.counts.utility_rounds, 1.0)
                }, one),
                low("Nades unused", Some(style::UNUSED_UTILITY_TIP), |d| rate(d.counts.unused_utility, d.counts.trade_deaths, 1.0), |v| format!("{v:.2}")),
            ],
        ),
    ]
}

#[cfg(test)]
mod tests {
    use super::*;

    fn marked(values: &[Option<f64>], lower: bool) -> Vec<Mark> {
        let shown: Vec<_> = values.iter().map(|v| v.map(pct)).collect();
        marks(values, &shown, lower)
    }

    #[test]
    fn best_and_worst() {
        use Mark::{Best, None as Plain, Worst};
        assert_eq!(marked(&[Some(52.0), Some(49.0)], false), [Best, Plain]);
        assert_eq!(marked(&[Some(52.0), Some(49.0)], true), [Plain, Best]);
        assert_eq!(marked(&[Some(52.0), Some(49.0), Some(50.0)], false), [Best, Worst, Plain]);
        // They read the same: 52%.
        assert_eq!(marked(&[Some(52.1), Some(51.9)], false), [Plain, Plain]);
        assert_eq!(marked(&[Some(52.0), Some(52.0), Some(45.0), Some(40.0)], false), [Best, Best, Plain, Worst]);
        // Most share the worst.
        assert_eq!(marked(&[Some(52.0), Some(40.0), Some(40.0)], false), [Best, Plain, Plain]);
        assert_eq!(marked(&[Some(52.0), None], false), [Plain, Plain]);
        assert_eq!(marked(&[None, None], false), [Plain, Plain]);
    }
}
