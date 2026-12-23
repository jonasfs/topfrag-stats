//! The profile's summary at the top of the match list: the player's identity on a top line (with the record and the Fold / Open button), their stats as tiles that
//! stretch to the width, colored when they stand out against the player's Premier tier, the
//! Premier rating's line over the season, and CS2's Premier map chart beside them. Folded, it's the top line and the
//! tiles. Folded or not is a setting, so it stays as left.
//!
//! The stats, the rating line and the map chart always follow the match list's filters.

use std::f32::consts::PI;
use std::sync::atomic::{AtomicBool, Ordering};

use iced::widget::canvas::{self, Frame, Geometry};
use iced::widget::{button, column, container, mouse_area, row, space, text};
use iced::{Alignment, Background, Border, Color, Element, Length, Point, Rectangle, Renderer, Task, Theme, mouse};

use crate::client;
use crate::format;
use crate::rpc::pb;
use crate::style;

/// Folded to one line, as last chosen: read from the settings at start, saved on each change.
static FOLDED: AtomicBool = AtomicBool::new(false);

/// The setting as read from the daemon.
pub fn set_folded(folded: bool) {
    FOLDED.store(folded, Ordering::Relaxed);
}


#[derive(Debug, Clone)]
pub enum Msg {
    /// Fold the summary to one line, or open it.
    Fold(bool),
    /// The setting was saved (or not: it's kept for this run anyway).
    Saved,
    /// Premier this season, for the rank beside the name.
    SeasonStats(client::Result<pb::GetPlayerStatsResponse>),
    /// Rank or map icons came in: draw them.
    Redraw,
    /// The chart was clicked: the profile opens its Maps tab.
    OpenMaps,
    /// A match on the rating line was clicked: the profile opens it.
    OpenMatch(String),
    /// A picked player's last Premier rank.
    MateRank(u64, client::Result<pb::GetPlayerStatsResponse>),
    /// A player's maps over the list's filters without the picked players: generation, player.
    Filtered(u64, u64, client::Result<pb::GetMapStatsResponse>),
    /// The mouse is over a player's row (their id; TOGETHER for the together row), or left it.
    HoverRow(Option<u64>),
    /// The Premier tiers' averages, to tell which stats stand out.
    Tiers(client::Result<Vec<pb::TierFundamentals>>),
}

/// A player picked in the list's "Played with": a row in the panel with
/// their avatar ringed in their color, and their own polygon on the map chart in it.
struct Mate {
    id: u64,
    name: String,
    teammate: bool,
    /// Into MATE_COLORS; kept while they stay picked.
    color: usize,
    rank: Option<pb::Rank>,
    filtered_maps: Option<Vec<pb::MapStats>>,
}

impl Mate {
    fn color(&self) -> Color {
        MATE_COLORS[self.color % MATE_COLORS.len()]
    }
}

/// The picked players' colors, in the order they're given out; the profile's player keeps
/// CHART_COLOR and the matches with all of them together TOGETHER_COLOR, a neutral.
const MATE_COLORS: [Color; 6] = [
    Color::from_rgb8(0xf2, 0xc9, 0x4c),
    Color::from_rgb8(0xb8, 0x8c, 0xff),
    Color::from_rgb8(0x6f, 0xd0, 0x8c),
    Color::from_rgb8(0xff, 0x9a, 0x4d),
    Color::from_rgb8(0xff, 0x7e, 0xb6),
    Color::from_rgb8(0x4f, 0xd1, 0xc5),
];
const TOGETHER_COLOR: Color = Color::from_rgb8(0xe6, 0xe9, 0xed);
/// The together row's and polygon's key for hovering (no player has id 0).
const TOGETHER: u64 = 0;

pub struct Panel {
    subject: u64,
    folded: bool,
    /// The filter is on CS:GO: no Premier tiers to compare with.
    csgo: bool,
    season: Option<pb::GetPlayerStatsResponse>,
    /// The players picked in the list's "Played with", in the order picked.
    mates: Vec<Mate>,
    /// With players picked: the profile's player's maps over the list's filters without them.
    own_maps: Option<Vec<pb::MapStats>>,
    /// The list's filter without the picked players, and the players (with, against), as last
    /// asked for; answers for an older generation are dropped.
    base: pb::MatchFilter,
    together: (Vec<u64>, Vec<u64>),
    generation: u64,
    /// The row under the mouse: its player's polygon stands out.
    hover_row: Option<u64>,
    /// The Premier tiers' averages (lowest first), loaded once: the stats are colored against the
    /// player's tier.
    tiers: Option<Vec<pb::TierFundamentals>>,
}

impl Panel {
    pub fn new(subject: u64) -> (Self, Task<Msg>) {
        let mut p = Panel {
            subject,
            // Development only: TFPARSER_UI_SUMMARY=folded or open, for screenshots.
            folded: match std::env::var("TFPARSER_UI_SUMMARY").ok().filter(|_| cfg!(debug_assertions)).as_deref() {
                Some("folded") => true,
                Some("open") => false,
                _ => FOLDED.load(Ordering::Relaxed),
            },
            csgo: false,
            season: None,
            mates: Vec::new(),
            own_maps: None,
            base: pb::MatchFilter::default(),
            together: Default::default(),
            generation: 0,
            // Development only: TFPARSER_UI_HOVER_ROW=id (0: together), for screenshots.
            hover_row: std::env::var("TFPARSER_UI_HOVER_ROW").ok().filter(|_| cfg!(debug_assertions)).and_then(|v| v.parse().ok()),
            tiers: None,
        };
        let tiers = Task::perform(
            async { Ok(client::players().get_tier_fundamentals(pb::GetTierFundamentalsRequest {}).await?.into_inner().tiers) },
            Msg::Tiers,
        );
        let task = Task::batch([p.load(), tiers]);
        (p, task)
    }

    /// The rank this season and the picked players' maps, again after new matches.
    pub fn load(&mut self) -> Task<Msg> {
        let id = self.subject;
        let season = Task::perform(
            async move {
                Ok(client::players().get_player_stats(pb::GetPlayerStatsRequest { steam_id: id, filter: Some(season_filter()) }).await?.into_inner())
            },
            Msg::SeasonStats,
        );
        let mates: Vec<Task<Msg>> = self.mates.iter().map(|m| mate_load(m.id)).collect();
        Task::batch([season, Task::batch(mates), self.filtered_load()])
    }

    /// The match list's filter changed: the players picked in its "Played with" (id, name,
    /// teammate) and the filter itself.
    pub fn set_filter(&mut self, with: Vec<(u64, String, bool)>, filter: &pb::MatchFilter) -> Task<Msg> {
        let mut tasks = Vec::new();
        self.mates.retain(|m| with.iter().any(|w| w.0 == m.id));
        for (id, name, teammate) in with {
            if let Some(m) = self.mates.iter_mut().find(|m| m.id == id) {
                (m.name, m.teammate) = (name, teammate);
                continue;
            }
            let color = (0..).find(|c| !self.mates.iter().any(|m| m.color == *c)).unwrap_or(0);
            self.mates.push(Mate { id, name, teammate, color, rank: None, filtered_maps: None });
            tasks.push(mate_load(id));
        }
        if self.hover_row.is_some_and(|h| h != self.subject && h != TOGETHER && !self.mates.iter().any(|m| m.id == h)) {
            self.hover_row = None;
        }
        self.csgo = filter.game == pb::Game::Csgo as i32;
        let mut base = filter.clone();
        base.played_with.clear();
        base.played_against.clear();
        base.solo_queue = false;
        let together = (filter.played_with.clone(), filter.played_against.clone());
        if base != self.base || together != self.together {
            (self.base, self.together) = (base, together);
            tasks.push(self.filtered_load());
        }
        Task::batch(tasks)
    }

    /// With players picked: everyone's maps over the list's filters without them.
    fn filtered_load(&mut self) -> Task<Msg> {
        self.generation += 1;
        if self.mates.is_empty() {
            self.own_maps = None;
            return Task::none();
        }
        let generation = self.generation;
        let tasks: Vec<Task<Msg>> = std::iter::once(self.subject)
            .chain(self.mates.iter().map(|m| m.id))
            .map(|id| {
                let filter = self.base.clone();
                Task::perform(
                    async move {
                        Ok(client::players().get_map_stats(pb::GetMapStatsRequest { steam_id: id, filter: Some(filter) }).await?.into_inner())
                    },
                    move |r| Msg::Filtered(generation, id, r),
                )
            })
            .collect();
        Task::batch(tasks)
    }

    pub fn update(&mut self, msg: Msg) -> Task<Msg> {
        match msg {
            Msg::Fold(folded) => {
                self.folded = folded;
                FOLDED.store(folded, Ordering::Relaxed);
                let s = pb::Settings { profile_summary_collapsed: folded, ..Default::default() };
                return Task::perform(crate::wizard::folders::update_settings(s, "profile_summary_collapsed"), |_| Msg::Saved);
            }
            Msg::Saved => {}
            Msg::SeasonStats(Ok(s)) => {
                let rank = crate::rankicons::fetch(s.latest_rank.as_ref(), Msg::Redraw);
                self.season = Some(s);
                return rank;
            }
            Msg::OpenMaps | Msg::OpenMatch(_) => {} // the profile opens them
            Msg::MateRank(id, Ok(s)) => {
                let rank = crate::rankicons::fetch(s.latest_rank.as_ref(), Msg::Redraw);
                if let Some(m) = self.mate_mut(id) {
                    m.rank = s.latest_rank;
                }
                return rank;
            }
            Msg::Filtered(g, id, Ok(r)) if g == self.generation => {
                let icons = crate::mapicons::fetch(r.maps.iter().map(|m| m.map.as_str()), Msg::Redraw);
                if id == self.subject {
                    self.own_maps = Some(r.maps);
                } else if let Some(m) = self.mate_mut(id) {
                    m.filtered_maps = Some(r.maps);
                }
                return icons;
            }
            Msg::HoverRow(h) => self.hover_row = h,
            Msg::Tiers(Ok(t)) => self.tiers = Some(t),
            Msg::SeasonStats(Err(_))
            | Msg::Tiers(Err(_))
            | Msg::Redraw
            | Msg::MateRank(..)
            | Msg::Filtered(..) => {}
        }
        Task::none()
    }

    fn mate_mut(&mut self, id: u64) -> Option<&mut Mate> {
        self.mates.iter_mut().find(|m| m.id == id)
    }

    /// The color of a player picked in "Played with", for their badge in the list's filters.
    pub fn mate_color(&self, id: u64) -> Option<Color> {
        self.mates.iter().find(|m| m.id == id).map(Mate::color)
    }

    /// The profile's player's avatar, ringed in their color once others are picked.
    fn avatar<'a, M: 'a>(&self, size: f32) -> Element<'a, M> {
        let a = crate::avatars::view(self.subject, size);
        if self.mates.is_empty() { a } else { ringed(a, CHART_COLOR) }
    }

    /// The picked players' rows: avatar ringed in their color, name, last Premier rank; then the
    /// together row for the chart's neutral polygon. Hovering one highlights it and its polygon.
    fn mates_view(&self) -> Element<'_, Msg> {
        let hoverable = |key: u64, content: Element<'static, Msg>| -> Element<'static, Msg> {
            let lit = self.hover_row == Some(key);
            let c = container(content).padding([3, 6]).width(Length::Fill).style(move |_| container::Style {
                background: lit.then(|| Background::Color(style::SURFACE_HIGH)),
                border: Border { radius: style::RADIUS.into(), ..Border::default() },
                ..Default::default()
            });
            mouse_area(c).on_enter(Msg::HoverRow(Some(key))).on_exit(Msg::HoverRow(None)).into()
        };
        let mut col = column![].spacing(2);
        for m in &self.mates {
            let mut r = row![ringed(crate::avatars::view(m.id, 22.0), m.color()), text(m.name.clone()).size(14).width(Length::Fill)]
                .spacing(10)
                .align_y(Alignment::Center);
            if !m.teammate {
                r = r.push(text("opponent").size(11).color(style::MUTED));
            }
            if let Some(b) = m.rank.as_ref().and_then(|r| crate::rankicons::view(r, 18.0, true)) {
                r = r.push(b);
            }
            col = col.push(hoverable(m.id, r.into()));
        }
        let swatch = container(space::horizontal()).width(22).height(22).style(|_| container::Style {
            background: Some(Background::Color(Color { a: 0.2, ..TOGETHER_COLOR })),
            border: Border { color: TOGETHER_COLOR, width: 2.0, radius: 13.0.into() },
            ..Default::default()
        });
        let label = if self.mates.iter().all(|m| m.teammate) { "Together" } else { "In these matches" };
        let r = row![container(swatch).padding(2), text(label).size(14).color(style::MUTED)].spacing(10).align_y(Alignment::Center);
        col = col.push(hoverable(TOGETHER, r.into()));
        col.into()
    }

    /// The rank shown with the avatar: the season's latest, so a Premier rating when there is one.
    fn rank(&self) -> Option<&pb::Rank> {
        self.season.as_ref().and_then(|s| s.latest_rank.as_ref())
    }

    /// The summary: the header line, the same folded or open (the button, the player and their
    /// main stats stay in place), and open, the rest under it. `filtered` and
    /// `filtered_maps` are the match list's stats and its Maps tab's rows; `extras` are the
    /// profile's lines about the player (bans, past names, you and them, Steam profile), in the
    /// profile's messages. `recent` is every match of the player in the filter's game, oldest first,
    /// for the graph without a Premier rating.
    #[allow(clippy::too_many_arguments)]
    pub fn view<'a, M: Clone + 'a>(
        &'a self,
        name: String,
        filtered: Option<&'a pb::GetPlayerStatsResponse>,
        filtered_maps: Option<&'a [pb::MapStats]>,
        extras: Vec<Element<'a, M>>,
        recent: Vec<pb::ActivityMatch>,
        me: bool,
        wrap: fn(Msg) -> M,
    ) -> Element<'a, M> {
        let stats = filtered;
        let rank = self.rank().or(filtered.and_then(|s| s.latest_rank.as_ref()));
        // The top line: only the player and the button; the stats in tiles
        // under it, folded or open.
        let (top, toggle) = self.header(name.clone(), rank, stats);
        let (top, toggle): (Element<'a, M>, Element<'a, M>) = (top.map(wrap), toggle.map(wrap));
        let tiles: Element<'a, M> = self.tiles(rank, stats).map(wrap);
        let card = |content: Element<'a, M>| container(content).padding([10, 16]).width(Length::Fill).style(style::card).into();
        // Folded: the top line only, without the stats.
        // The top line and the button in a band of fixed height, folded or open, so the button
        // stays in the same place.
        let band = |e: Element<'a, M>| -> Element<'a, M> { container(e).height(TOP_H).align_y(Alignment::Center).into() };
        let (top, toggle) = (band(top), band(toggle));
        if self.folded {
            return card(row![top, space::horizontal(), toggle].spacing(16).into());
        }

        // On the left the top line, the stats, the lines about the player and the picked players,
        // then the rating line in the height left; on the right the button over the map
        // chart, whose height sets the card's (no wasted space at the bottom).
        let mut who = column![top, tiles].spacing(12);
        if !extras.is_empty() {
            who = who.push(column(extras).spacing(4));
        }
        if !self.mates.is_empty() {
            who = who.push(self.mates_view().map(wrap));
        }
        let season_end = stats
            .and_then(|s| s.rating_change.as_ref())
            .filter(|c| c.basis() == pb::rating_change::Basis::SeasonEnd)
            .map(|c| (c.from_season, c.from));
        // Nothing while the stats load, so the bars don't flash before the line.
        let recent = if stats.is_some() { recent } else { Vec::new() };
        let graph = crate::ratingline::view(stats.map_or(&[][..], |s| &s.ratings), season_end, recent, Msg::OpenMatch).map(wrap);
        // A fixed height, so the graph fills what's left of it without the card growing into
        // the match list (Fill would ask for the page's height).
        let who = who.push(container(graph).height(Length::Fill)).height(TOP_H + 4.0 + CHART_BOX_H);
        // The map chart in a box of its own inside the card.
        let chart = container(self.chart_view(&name, me, filtered_maps).map(wrap)).width(Length::Fill).height(CHART_BOX_H).padding(CHART_PAD).style(style::plot);
        let right = column![container(toggle).width(Length::Fill).align_x(Alignment::End), chart].spacing(4);
        card(row![who.width(Length::Fill), container(right).width(CHART_W + 2.0 * (CHART_PAD + 1.0))].spacing(28).into())
    }

    /// The top line, folded or open:
    /// avatar, name and rank, the picked players, the record with
    /// its win rate over a bar, and the Fold / Open button at the right end.
    /// The player's end and the button, apart: open, the button tops the chart's column.
    fn header<'a>(&'a self, name: String, rank: Option<&'a pb::Rank>, stats: Option<&'a pb::GetPlayerStatsResponse>) -> (Element<'a, Msg>, Element<'a, Msg>) {
        let mut who = row![self.avatar(36.0), text(name).font(style::BARLOW).size(22)].spacing(12).align_y(Alignment::Center);
        // 26 px tall: inside the 44-px band, under
        // the 36-px avatar, so the top line keeps its height.
        if let Some(r) = rank.and_then(|r| crate::rankicons::view(r, 26.0, true)) {
            who = who.push(r);
        }
        // With players picked, hovering the profile's player highlights their polygon as well.
        let who: Element<'a, Msg> = if self.mates.is_empty() {
            who.into()
        } else {
            let lit = self.hover_row == Some(self.subject);
            let who = container(who).padding([2, 6]).style(move |_| container::Style {
                background: lit.then(|| Background::Color(style::SURFACE_HIGH)),
                border: Border { radius: style::RADIUS.into(), ..Border::default() },
                ..Default::default()
            });
            mouse_area(who).on_enter(Msg::HoverRow(Some(self.subject))).on_exit(Msg::HoverRow(None)).into()
        };
        let mut line = row![who].spacing(16).align_y(Alignment::Center);
        for m in &self.mates {
            line = line.push(ringed(crate::avatars::view(m.id, 24.0), m.color()));
        }
        if let Some(r) = stats.and_then(record) {
            line = line.push(space::horizontal().width(8)).push(r);
            if let Some(from) = stats.and_then(stats_from) {
                line = line.push(from);
            }
        }
        // Same width either way, so the button doesn't move.
        let label = |s: &'static str, open: bool| row![text(s).size(13).wrapping(iced::widget::text::Wrapping::None), crate::icons::arrow(open)].spacing(4).align_y(Alignment::Center);
        let toggle = if self.folded { button(label("Open", false)).on_press(Msg::Fold(false)) } else { button(label("Fold", true)).on_press(Msg::Fold(true)) };
        let toggle = container(toggle.padding([2, 8]).style(style::secondary)).width(72).align_x(Alignment::End);
        (line.into(), toggle.into())
    }

    /// The stats as tiles that wrap to the width: swing, K/D, ADR, HS %,
    /// KAST, deaths per round, clutches won, opening duels won and the
    /// rating's change. A stat that stands out is green
    /// (better) or red (worse): against the player's Premier tier where the tiers have it, else by
    /// fixed bounds (`Standing`).
    fn tiles<'a>(&'a self, rank: Option<&'a pb::Rank>, stats: Option<&'a pb::GetPlayerStatsResponse>) -> Element<'a, Msg> {
        // One row, or as many even rows as TILE_MIN-wide tiles need when
        // too narrow; each tile stretched to its share of the width, the last row's gaps left
        // empty so they line up.
        iced::widget::responsive(move |size| {
            let items = self.tile_items(rank, stats);
            let n = items.len().max(1);
            let fit = (((size.width + TILE_GAP) / (TILE_MIN + TILE_GAP)).floor() as usize).clamp(1, n);
            let per_row = n.div_ceil(n.div_ceil(fit));
            let mut rows = column![].spacing(TILE_GAP);
            let mut items = items.into_iter().peekable();
            while items.peek().is_some() {
                let mut line = row![].spacing(TILE_GAP).width(Length::Fill);
                for i in 0..per_row {
                    line = match items.next() {
                        Some(el) => line.push(container(el).width(Length::Fill)),
                        None if i > 0 => line.push(space::horizontal()),
                        None => break,
                    };
                }
                rows = rows.push(line);
            }
            rows.into()
        })
        .height(Length::Shrink)
        .into()
    }

    /// The tiles, in order.
    fn tile_items<'a>(&'a self, rank: Option<&'a pb::Rank>, stats: Option<&'a pb::GetPlayerStatsResponse>) -> Vec<Element<'a, Msg>> {
        let tip = |el: Element<'a, Msg>, tip: String| -> Element<'a, Msg> {
            iced::widget::tooltip(el, container(text(tip).size(13)).max_width(380).padding(8).style(style::menu), iced::widget::tooltip::Position::Bottom)
                .into()
        };
        // A tile: the value over its name, the name with an info icon when it has one. No box, only
        // space between them.
        let tile = |value: String, label: Element<'a, Msg>, color: Color| -> Element<'a, Msg> {
            container(column![text(value).font(style::BARLOW).size(34).color(color), label].spacing(0).align_x(Alignment::Center))
                .width(Length::Fill)
                .align_x(Alignment::Center)
                .padding([6, 4])
                .into()
        };
        let name = |s: String| -> Element<'a, Msg> { text(s).size(12).color(style::MUTED).wrapping(iced::widget::text::Wrapping::None).into() };
        // On CS:GO there are no tiers to compare with.
        let mut items: Vec<Element<'a, Msg>> = Vec::new();
        let tier = if self.csgo { None } else { self.tier(rank) };
        match stats {
            None => items.push(text("Loading…").size(13).color(style::MUTED).into()),
            Some(s) if s.matches == 0 => items.push(text("No matches").size(13).color(style::MUTED).into()),
            Some(s) => {
                // Against the tier: its average and what it says, for the tooltips.
                let judged = |v: Option<f64>, of: fn(&pb::Fundamentals) -> Option<f64>, higher: bool, show: &dyn Fn(f64) -> String| -> (Color, String) {
                    let Some(v) = v else { return (style::TEXT, String::new()) };
                    match tier.and_then(|(i, tiers)| standing(v, tiers, i, of, higher)) {
                        Some((st, avg, name)) => (st.color(), format!("\n\n{} the {name} tier's average ({}).", st.words(), show(avg))),
                        None => (style::TEXT, String::new()),
                    }
                };
                // The user's set and order: swing, K/D, ADR, KAST, DPR, clutch success,
                // opening success, MMR delta, HS % (its place is ours).
                if s.swing_pct.is_some() {
                    let (color, note) = fixed(s.swing_pct, SWING_OUT, -SWING_OUT, true);
                    let label = row![name("Swing".into()), style::info(style::SWING_TIP)].spacing(4).align_y(Alignment::Center);
                    let el = tile(format::swing(s.swing_pct), label.into(), color);
                    items.push(if note.is_empty() { el } else { tip(el, note.trim_start().to_string()) });
                }
                let (kd_color, kd_note) = match tier {
                    Some(_) => judged(s.kd_ratio, tier_kd, true, &|v| format!("{v:.2}")),
                    None => fixed(s.kd_ratio, 1.1, 0.9, true),
                };
                items.push(tip(tile(format::ratio(s.kd_ratio), name("K/D".into()), kd_color), format!("Kills per death.{kd_note}")));
                let (adr_color, adr_note) = judged(s.adr, tier_adr, true, &|v| format!("{v:.0}"));
                items.push(tip(tile(format::whole(s.adr), name("ADR".into()), adr_color), format!("Damage per round.{adr_note}")));
                // White whatever it is: it says how they aim, not how well.
                items.push(tip(tile(format::pct(s.hs_pct), name("HS %".into()), style::TEXT), "The share of kills that were headshots.".into()));
                let (kast_color, kast_note) = judged(s.kast_pct, tier_kast, true, &|v| format!("{v:.0}%"));
                items.push(tip(
                    tile(format::pct(s.kast_pct), name("KAST".into()), kast_color),
                    format!("Rounds with a kill, an assist, survived or traded.{kast_note}"),
                ));
                let dpr = (s.rounds_played > 0).then(|| s.deaths as f64 / s.rounds_played as f64);
                let (dpr_color, dpr_note) = judged(dpr, tier_dpr, false, &|v| format!("{v:.2}"));
                items.push(tip(
                    tile(dpr.map_or("–".into(), |v| format!("{v:.2}")), name("DPR".into()), dpr_color),
                    format!("Deaths per round: lower is better.{dpr_note}"),
                ));
                if s.clutches > 0 {
                    let won = 100.0 * s.clutches_won as f64 / s.clutches as f64;
                    let (color, note) = judged(Some(won), tier_clutch_won, true, &|v| format!("{v:.0}%"));
                    items.push(tip(
                        tile(format!("{won:.0}%"), name("Clutch Success".into()), color),
                        format!(
                            "Won {} of {} clutches: rounds where they were the last one alive against 1 to 5 enemies.{note}",
                            s.clutches_won, s.clutches
                        ),
                    ));
                }
                let duels = s.opening_kills + s.opening_deaths;
                if duels > 0 {
                    let won = 100.0 * s.opening_kills as f64 / duels as f64;
                    let (color, note) = judged(Some(won), tier_opening_won, true, &|v| format!("{v:.0}%"));
                    items.push(tip(
                        tile(format!("{won:.0}%"), name("Opening Success".into()), color),
                        format!("Won {} of {duels} opening duels: they made or suffered the round's first kill.{note}", s.opening_kills),
                    ));
                }
                if let Some(c) = &s.rating_change {
                    let d = c.change;
                    let color = match d {
                        0 => style::TEXT,
                        d if d > 0 => style::WIN_GREEN,
                        _ => style::LOSS_RED,
                    };
                    let about = rating_tip(c);
                    items.push(tip(tile(crate::ratingline::signed(d), name("MMR Delta".into()), color), about));
                }
            }
        }
        items
    }

    /// The player's Premier tier (index, the tiers) from their latest rating; none without one.
    fn tier<'a>(&'a self, rank: Option<&pb::Rank>) -> Option<(usize, &'a [pb::TierFundamentals])> {
        let tiers = self.tiers.as_deref()?;
        let Some(pb::rank::Kind::Premier(p)) = rank.and_then(|r| r.kind.as_ref()) else { return None };
        let i = tiers.iter().position(|t| p.rating >= t.min_rating && (t.max_rating == 0 || p.rating < t.max_rating))?;
        Some((i, tiers))
    }

    /// The win rate per map over the match list's filters, on its 7 most played maps; clicking it
    /// opens the Maps tab. With players picked in the list's "Played with", each gets a polygon in
    /// their color, and the matches with all of them together one in a neutral color.
    fn chart_view<'a>(&'a self, name: &str, me: bool, filtered_maps: Option<&'a [pb::MapStats]>) -> Element<'a, Msg> {
        let head = |title: String, sub: String| -> Element<'a, Msg> {
            column![text(title).font(style::BARLOW).size(20), text(sub).size(12).color(style::MUTED)].spacing(0).into()
        };
        let note = |s: &'static str| -> Element<'a, Msg> { text(s).size(13).color(style::MUTED).into() };
        let Some(stats) = filtered_maps else {
            return column![head("Win rate per map".into(), String::new()), note("Loading the map chart…")].spacing(8).into();
        };
        // The most played maps of the selection, in name order.
        let mut top: Vec<&pb::MapStats> = stats.iter().collect();
        top.sort_by(|a, b| b.matches.cmp(&a.matches).then(a.map.cmp(&b.map)));
        top.truncate(7);
        top.sort_by(|a, b| a.map.cmp(&b.map));
        let maps: Vec<String> = top.iter().map(|s| s.map.clone()).collect();
        let solo = self.mates.is_empty();
        let title = if solo { matches_title(stats) } else { "Win rate per map".into() };
        if maps.len() < 3 {
            return column![head(title, String::new()), note("The chart needs matches on at least 3 maps with their demo in the match list's selection.")]
                .spacing(8)
                .into();
        }
        // A series of win rates over these per-map stats, on the chart's maps.
        let rates = |key: u64, name: String, color: Color, stats: &[pb::MapStats]| Series {
            key,
            name,
            color,
            spokes: maps
                .iter()
                .map(|m| {
                    let s = stats.iter().find(|s| &s.map == m);
                    Spoke { wins: s.map_or(0, |s| s.wins), matches: s.map_or(0, |s| s.matches) }
                })
                .collect(),
        };
        let own = if me { "You".to_string() } else { name.to_string() };
        let series = if solo {
            vec![rates(self.subject, own, CHART_COLOR, stats)]
        } else {
            // Everyone over the same filters without the picked players; the list's matches are the
            // ones together.
            let mut all = Vec::new();
            if let Some(s) = &self.own_maps {
                all.push(rates(self.subject, own, CHART_COLOR, s));
            }
            for m in &self.mates {
                if let Some(s) = &m.filtered_maps {
                    all.push(rates(m.id, m.name.clone(), m.color(), s));
                }
            }
            let together = if self.mates.iter().all(|m| m.teammate) { "Together" } else { "In these matches" };
            all.push(rates(TOGETHER, together.into(), TOGETHER_COLOR, stats));
            all
        };
        let chart = Chart { maps, series, hover: self.hover_row };
        let (lo, hi, _) = chart.scale();
        let body = mouse_area(chart.element()).on_press(Msg::OpenMaps).interaction(mouse::Interaction::Pointer);
        column![head(title, format!("Center {lo}% · edge {hi}%")), body].spacing(4).into()
    }
}

/// What the MMR Delta tile counts, for its tooltip: where it starts, and which matches.
pub fn rating_tip(c: &pb::RatingChange) -> String {
    use pb::rating_change::Basis;
    let date = |t: &Option<prost_types::Timestamp>| {
        let t = t.as_ref().and_then(|t| chrono::DateTime::from_timestamp(t.seconds, 0));
        t.map(|t| t.with_timezone(&chrono::Local).format("%b %-d, %Y").to_string()).unwrap_or_default()
    };
    let matches = if c.matches == 1 { "1 rated match".to_string() } else { format!("{} rated matches", c.matches) };
    let (since, until) = (date(&c.since), date(&c.until));
    let when = if since == until { format!("on {since}") } else { format!("from {since} to {until}") };
    let (from, to) = (format::thousands(c.from), format::thousands(c.to));
    match c.basis() {
        Basis::AddedUp => format!(
            "Premier rating won and lost in the selected matches, added up: {matches} {when}.\n\nThe filters leave out other rated matches in between; theirs don't count."
        ),
        Basis::SeasonEnd => {
            format!("Premier rating {from} at the end of season {} ({}) → {to}, over {matches} {when}.", c.from_season, date(&c.from_at))
        }
        Basis::FirstMatch => {
            format!("Premier rating {from} after the first rated match in your library ({since}) → {to}, over {matches} since, up to {until}.")
        }
        _ => format!("Premier rating {from} before these matches → {to} after them, over {matches} {when}."),
    }
}

/// The current Premier season's Premier matches.
fn season_filter() -> pb::MatchFilter {
    pb::MatchFilter {
        range: Some(pb::match_filter::Range::Period(pb::Period::ThisPremierSeason as i32)),
        modes: vec![pb::GameMode::Premier as i32],
        time_zone: iana_time_zone::get_timezone().unwrap_or_default(),
        ..Default::default()
    }
}

/// A picked player's last Premier rank (over all their Premier matches) and avatar.
fn mate_load(id: u64) -> Task<Msg> {
    let premier = pb::MatchFilter {
        modes: vec![pb::GameMode::Premier as i32],
        time_zone: iana_time_zone::get_timezone().unwrap_or_default(),
        ..Default::default()
    };
    let rank = Task::perform(
        async move {
            Ok(client::players().get_player_stats(pb::GetPlayerStatsRequest { steam_id: id, filter: Some(premier) }).await?.into_inner())
        },
        move |r| Msg::MateRank(id, r),
    );
    Task::batch([rank, crate::avatars::fetch([id], Msg::Redraw)])
}

/// An avatar in a ring of a player's chart color.
pub fn ringed<'a, M: 'a>(avatar: Element<'a, M>, color: Color) -> Element<'a, M> {
    container(avatar)
        .padding(2)
        .style(move |_| container::Style { border: Border { color, width: 2.0, radius: 100.0.into() }, ..Default::default() })
        .into()
}

/// "Win rate in 49 matches".
fn matches_title(stats: &[pb::MapStats]) -> String {
    match stats.iter().map(|s| s.matches).sum::<i32>() {
        1 => "Win rate in 1 match".into(),
        n => format!("Win rate in {} matches", crate::format::thousands(n)),
    }
}

/// The top line's record:
/// the win rate, large and colored when it stands out, beside W–L–T over a bar of the results; the
/// matches in its tooltip. None without matches (the tiles say so).
fn record<'a>(s: &pb::GetPlayerStatsResponse) -> Option<Element<'a, Msg>> {
    const W: f32 = 220.0;
    if s.matches == 0 {
        return None;
    }
    let matches = if s.matches == 1 { "1 match".to_string() } else { format!("{} matches", s.matches) };
    let label = if s.ties > 0 { format!("{}W {}L {}T", s.wins, s.losses, s.ties) } else { format!("{}W {}L", s.wins, s.losses) };
    let part = |n: i32, c: Color| -> Element<'a, Msg> {
        container(space::horizontal()).height(8).width(Length::FillPortion(n.max(0) as u16)).style(move |_| container::Style {
            background: Some(c.into()),
            border: Border { radius: 2.0.into(), ..Border::default() },
            ..Default::default()
        })
        .into()
    };
    let mut bar = row![].spacing(2).width(W);
    for (n, c) in [(s.wins, style::WIN_GREEN), (s.losses, style::LOSS_RED), (s.ties, style::MUTED)] {
        if n > 0 {
            bar = bar.push(part(n, c));
        }
    }
    // Stands out from WIN_OUT points off even, over WIN_MIN matches or more.
    let color = match s.win_pct {
        Some(w) if s.matches >= WIN_MIN && w >= 50.0 + WIN_OUT => style::WIN_GREEN,
        Some(w) if s.matches >= WIN_MIN && w <= 50.0 - WIN_OUT => style::LOSS_RED,
        _ => style::TEXT,
    };
    let rate = row![text(format::pct(s.win_pct)).font(style::BARLOW).size(24).color(color), text("wins").size(12).color(style::MUTED)]
        .spacing(5)
        .align_y(Alignment::Center);
    let body = column![text(label).size(12).color(style::MUTED).wrapping(iced::widget::text::Wrapping::None), bar].spacing(4).width(W);
    let body = row![rate, body].spacing(12).align_y(Alignment::Center);
    let ties = if s.ties > 0 { format!(", {} tied", s.ties) } else { String::new() };
    let tip = container(text(format!("{matches}: {} won, {} lost{ties}", s.wins, s.losses)).size(13)).padding(8).style(style::menu);
    Some(iced::widget::tooltip(body, tip, iced::widget::tooltip::Position::Bottom).into())
}

/// What the stats are from, when some of the matches lack their demo.
fn stats_from<'a>(s: &pb::GetPlayerStatsResponse) -> Option<Element<'a, Msg>> {
    if s.matches_without_demo == 0 {
        return None;
    }
    let n = |n: i32| crate::format::thousands(n);
    let words = |t: String| text(t).size(12).line_height(1.25).color(style::MUTED).wrapping(iced::widget::text::Wrapping::None);
    let hint = column![words(format!("Stats from {}", n(s.matches - s.matches_without_demo))), words(format!("of {} matches", n(s.matches)))];
    let tip = format!(
        "{} without a demo: counted in the matches and win rates, not in the stats, which need the demo.",
        if s.matches_without_demo == 1 { "1 match is".to_string() } else { format!("{} matches are", n(s.matches_without_demo)) }
    );
    let tip = container(text(tip).size(13)).max_width(320).padding(8).style(style::menu);
    Some(iced::widget::tooltip(hint, tip, iced::widget::tooltip::Position::Bottom).into())
}

/// The top line's height, folded or open: the Fold / Open button is centered in it.
const TOP_H: f32 = 44.0;
/// A stat tile's narrowest (fits), and the gap between tiles.
const TILE_MIN: f32 = 104.0;
const TILE_GAP: f32 = 8.0;
/// The win rate stands out this many points off 50%, over this many matches or more.
const WIN_OUT: f64 = 5.0;
const WIN_MIN: i32 = 10;
/// Swing per round (in %) stands out from this far off 0; the tiers don't have it.
const SWING_OUT: f64 = 1.5;

/// How a stat compares: better or worse by more than the usual gap between neighboring
/// Premier tiers, or within it.
#[derive(Clone, Copy, PartialEq, Debug)]
enum Standing {
    Better,
    Usual,
    Worse,
}

impl Standing {
    fn color(self) -> Color {
        match self {
            Standing::Better => style::WIN_GREEN,
            Standing::Usual => style::TEXT,
            Standing::Worse => style::LOSS_RED,
        }
    }
    fn words(self) -> &'static str {
        match self {
            Standing::Better => "Better than",
            Standing::Usual => "About",
            Standing::Worse => "Worse than",
        }
    }
}

/// `v` against tier `i`'s average of the stat `of`: Better or Worse when off it by more than the
/// mean gap between neighboring tiers (at least 3% of the average), in the direction `higher`
/// says is better. With the average and the tier's name; none without the tier's value or a gap.
fn standing(v: f64, tiers: &[pb::TierFundamentals], i: usize, of: fn(&pb::Fundamentals) -> Option<f64>, higher: bool) -> Option<(Standing, f64, &'static str)> {
    let values: Vec<Option<f64>> = tiers.iter().map(|t| t.fundamentals.as_ref().and_then(of)).collect();
    let own = values.get(i).copied().flatten()?;
    let gaps: Vec<f64> = values.windows(2).filter_map(|w| Some((w[1]? - w[0]?).abs())).collect();
    if gaps.is_empty() {
        return None;
    }
    let step = (gaps.iter().sum::<f64>() / gaps.len() as f64).max(own.abs() * 0.03);
    let ahead = if higher { v - own } else { own - v };
    let st = if ahead > step {
        Standing::Better
    } else if ahead < -step {
        Standing::Worse
    } else {
        Standing::Usual
    };
    let name = crate::fundamentals::TIER_NAMES.get(i).copied().unwrap_or("Premier");
    Some((st, own, name))
}

/// A stat by fixed bounds, for those the tiers don't have (or without a tier): green from `good`,
/// red from `bad`, with a note for the tooltip.
fn fixed(v: Option<f64>, good: f64, bad: f64, higher: bool) -> (Color, String) {
    let Some(v) = v else { return (style::TEXT, String::new()) };
    let (better, worse) = if higher { (v >= good, v <= bad) } else { (v <= good, v >= bad) };
    if better {
        (style::WIN_GREEN, "\n\nStands out: better than most.".into())
    } else if worse {
        (style::LOSS_RED, "\n\nStands out: worse than most.".into())
    } else {
        (style::TEXT, String::new())
    }
}

/// The tiers' K/D, ADR and clutch win rate (in %), as the header shows them.
fn tier_kd(f: &pb::Fundamentals) -> Option<f64> {
    let (ct, t) = (f.ct.unwrap_or_default(), f.t.unwrap_or_default());
    let deaths = ct.deaths + t.deaths;
    (deaths > 0).then(|| (ct.kills + t.kills) as f64 / deaths as f64)
}
fn tier_adr(f: &pb::Fundamentals) -> Option<f64> {
    let (ct, t) = (f.ct.unwrap_or_default(), f.t.unwrap_or_default());
    (f.rounds > 0).then(|| (ct.damage + t.damage) as f64 / f.rounds as f64)
}
fn tier_kast(f: &pb::Fundamentals) -> Option<f64> {
    let (ct, t) = (f.ct.unwrap_or_default(), f.t.unwrap_or_default());
    (f.rounds > 0).then(|| 100.0 * (ct.kast_rounds + t.kast_rounds) as f64 / f.rounds as f64)
}
fn tier_dpr(f: &pb::Fundamentals) -> Option<f64> {
    let (ct, t) = (f.ct.unwrap_or_default(), f.t.unwrap_or_default());
    (f.rounds > 0).then(|| (ct.deaths + t.deaths) as f64 / f.rounds as f64)
}
fn tier_clutch_won(f: &pb::Fundamentals) -> Option<f64> {
    let n: i32 = f.clutches.iter().sum();
    (n > 0).then(|| 100.0 * f.clutches_won.iter().sum::<i32>() as f64 / n as f64)
}

fn tier_opening_won(f: &pb::Fundamentals) -> Option<f64> {
    let (ct, t) = (f.ct.unwrap_or_default(), f.t.unwrap_or_default());
    let won = ct.opening_kills + t.opening_kills;
    let n = won + ct.opening_deaths + t.opening_deaths;
    (n > 0).then(|| 100.0 * won as f64 / n as f64)
}

/// The win rate per map in the look of CS2's Premier map chart (premier_mapwinrecord): one spoke per
/// map, a ring per step of the scale, the middle 10% left empty, and the player's rates as a polygon
/// (line 100%, fill 20% of the color: CS2's highlighted player).
///
/// The shapes are an SVG and the labels a canvas on top, both CHART_W×CHART_H: canvas shapes left
/// copies of themselves behind on iced 0.14's GPU renderer when the layout moved,
/// its text didn't. Each spoke ends in the map's icon from the user's CS2 install,
/// placed by padding in a stack layer, dimmed with few matches; maps without an icon
/// get their name. The numbers are only in the icons' tooltips (none on the chart).
struct Chart {
    maps: Vec<String>,
    /// The profile's player first, then the picked players, then the matches together.
    series: Vec<Series>,
    /// The series whose row is under the mouse: drawn stronger, the others fainter.
    hover: Option<u64>,
}

/// A polygon: a player's (or the matches together) wins per map, in their color.
struct Series {
    key: u64,
    name: String,
    color: Color,
    spokes: Vec<Spoke>,
}

/// A spoke's numbers.
struct Spoke {
    wins: i32,
    matches: i32,
}

impl Spoke {
    /// For the icon's tooltip: the numbers stay off the chart itself.
    fn describe(&self) -> String {
        let wins = if self.wins == 1 { "1 win".to_string() } else { format!("{} wins", self.wins) };
        match self.matches {
            0 => "no matches".into(),
            1 => format!("{}% ({wins} in 1 match)", self.wins * 100),
            n => format!("{:.0}% ({wins} in {n} matches)", self.wins as f32 * 100.0 / n as f32),
        }
    }
}

impl Series {
    /// Too few matches on map i for its win rate to be reliable: fewer
    /// than 5, or than a third of this series' matches per map, whichever is more.
    fn few(&self, i: usize) -> bool {
        let n = self.spokes[i].matches;
        let total: i32 = self.spokes.iter().map(|s| s.matches).sum();
        let per_map = total as f32 / self.spokes.len().max(1) as f32;
        (n as f32) < (per_map / 3.0).ceil().max(5.0)
    }
}

const CHART_W: f32 = 300.0;
/// Inside the chart's box, its 1-px border around it.
const CHART_PAD: f32 = 10.0;
/// The chart's box: its head (the title and a line under it), the chart, the padding.
const CHART_BOX_H: f32 = 46.0 + CHART_H + 2.0 * (CHART_PAD + 1.0);
const CHART_H: f32 = 260.0;
const DEAD: f32 = 0.1;
/// The map icons' size and where their centers sit (of the outer ring's radius).
const ICON: f32 = 30.0;
const ICON_AT: f32 = 1.4;

/// CS2's polygon color for the highlighted player is the lobby color; ours is a light blue.
const CHART_COLOR: Color = Color::from_rgb8(0x8c, 0xc6, 0xff);

impl Chart {
    fn element<'a, M: 'a>(self) -> Element<'a, M> {
        let shapes = iced::widget::svg(iced::widget::svg::Handle::from_memory(self.svg().into_bytes())).width(CHART_W).height(CHART_H);
        let mut layers = iced::widget::Stack::new().push(shapes);
        for (i, map) in self.maps.iter().enumerate() {
            let Some(h) = crate::mapicons::handle(map) else { continue };
            let p = self.at(i, ICON_AT);
            // Dimmed: too few matches for its win rate to mean much.
            let bright = self.series.iter().any(|s| !s.few(i));
            let icon = iced::widget::svg(h).width(ICON).height(ICON).opacity(if bright { 1.0_f32 } else { 0.45 });
            let icon = iced::widget::tooltip(
                icon,
                container(text(self.tip(i)).size(13)).padding([4, 8]).style(style::menu),
                iced::widget::tooltip::Position::Top,
            );
            layers = layers.push(
                container(icon).padding(iced::Padding { left: p.x - ICON / 2.0, top: p.y - ICON / 2.0, ..Default::default() }),
            );
        }
        let labels = canvas::Canvas::new(self).width(CHART_W).height(CHART_H);
        container(layers.push(labels).width(CHART_W).height(CHART_H)).center_x(Length::Fill).into()
    }

    /// Spoke i's point at r (0 center, 1 the outer ring), clockwise from the top.
    fn at(&self, i: usize, r: f32) -> Point {
        let radius = CHART_W.min(CHART_H) / 2.0 * 0.62; // room for the labels, as CS2's scale 0.7
        let a = -PI / 2.0 + 2.0 * PI * i as f32 / self.maps.len() as f32;
        Point::new(CHART_W / 2.0 + radius * r * a.cos(), CHART_H / 2.0 + radius * r * a.sin())
    }

    /// Map i's tooltip: its numbers, a line per series with several.
    fn tip(&self, i: usize) -> String {
        let name = format::map_name(&self.maps[i]);
        let few = |s: &Series| s.spokes[i].matches > 0 && s.few(i);
        if let [s] = self.series.as_slice() {
            let tip = format!("{name}: {}", s.spokes[i].describe());
            return if few(s) { format!("{tip}\nFew matches: not a reliable win rate yet.") } else { tip };
        }
        let mut tip = name;
        for s in &self.series {
            tip += &format!("\n{}: {}{}", s.name, s.spokes[i].describe(), if few(s) { " (few matches)" } else { "" });
        }
        tip
    }

    /// How far out series s's point on spoke i is, 0 to 1 of the scale.
    fn value(&self, s: &Series, i: usize) -> f32 {
        let m = &s.spokes[i];
        match m.matches {
            0 => 0.0,
            n => {
                let (lo, hi, _) = self.scale();
                ((m.wins as f32 * 100.0 / n as f32 - lo as f32) / (hi - lo) as f32).clamp(0.0, 1.0)
            }
        }
    }

    /// The win rate scale, in percent: the center, the outer ring and the step between rings. It
    /// spans the reliable rates of every series, from the worst to the best rounded out to a step
    /// (5, 10, 20 or 25%, the smallest giving at most 4 steps), so that over many matches, where
    /// rates bunch up near 50%, the differences still show. Maps with few
    /// matches don't stretch it; they're drawn at its edge. Without reliable maps: 0–100%.
    fn scale(&self) -> (i32, i32, i32) {
        let rates: Vec<f32> = self
            .series
            .iter()
            .flat_map(|s| (0..s.spokes.len()).filter(|&i| !s.few(i)).map(move |i| &s.spokes[i]))
            .filter(|m| m.matches > 0)
            .map(|m| m.wins as f32 * 100.0 / m.matches as f32)
            .collect();
        if rates.is_empty() {
            return (0, 100, 25);
        }
        let min = rates.iter().copied().fold(f32::MAX, f32::min);
        let max = rates.iter().copied().fold(f32::MIN, f32::max);
        for step in [5, 10, 20, 25] {
            let s = step as f32;
            let mut lo = (min / s).floor() as i32 * step;
            let mut hi = (max / s).ceil() as i32 * step;
            if hi - lo < 2 * step {
                // One rate, or all within a step: a step of room on each side.
                lo -= step;
                hi += step;
            }
            let (lo, hi) = (lo.max(0), hi.min(100));
            if (hi - lo) / step <= 4 {
                return (lo, hi, step);
            }
        }
        (0, 100, 25)
    }

    fn svg(&self) -> String {
        let n = self.maps.len();
        let poly = |pts: &[Point]| pts.iter().map(|p| format!("{:.1},{:.1}", p.x, p.y)).collect::<Vec<_>>().join(" ");
        let ring = |r: f32| poly(&(0..n).map(|i| self.at(i, r)).collect::<Vec<_>>());
        let hex = |c: Color| format!("#{:02x}{:02x}{:02x}", (c.r * 255.0) as u8, (c.g * 255.0) as u8, (c.b * 255.0) as u8);
        let mut out = format!(r#"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {CHART_W} {CHART_H}">"#);
        out += &format!(r#"<polygon points="{}" fill="black" fill-opacity="0.35"/>"#, ring(1.0));
        // A ring per step of the scale, the 50% one brighter.
        let (lo, hi, step) = self.scale();
        let rings = (lo..=hi).step_by(step as usize).map(|p| ((p - lo) as f32 / (hi - lo) as f32, if p == 50 { 0.18 } else { 0.07 }));
        for (v, a) in rings {
            let r = DEAD + (1.0 - DEAD) * v;
            out += &format!(r#"<polygon points="{}" fill="none" stroke="white" stroke-opacity="{a}" stroke-width="1.5"/>"#, ring(r));
        }
        for i in 0..n {
            let (a, b) = (self.at(i, DEAD), self.at(i, 1.1));
            out += &format!(
                r#"<line x1="{:.1}" y1="{:.1}" x2="{:.1}" y2="{:.1}" stroke="white" stroke-opacity="0.07" stroke-width="1.5"/>"#,
                a.x, a.y, b.x, b.y
            );
        }
        // Several polygons: fainter fills so they show through each other; the hovered one on top,
        // stronger, the others fainter still.
        let multi = self.series.len() > 1;
        let hovered = self.hover.filter(|h| multi && self.series.iter().any(|s| s.key == *h));
        let mut order: Vec<&Series> = self.series.iter().collect();
        order.sort_by_key(|s| Some(s.key) == hovered);
        // The rings' hollow centers: the summary's card behind them.
        let bg = hex(style::SURFACE);
        for s in order {
            let (fill, opacity, width) = match hovered {
                Some(h) if h == s.key => (0.3, 1.0, 3.5),
                Some(_) => (0.03, 0.3, 2.0),
                None if multi => (0.08, 1.0, 2.5),
                None => (0.2, 1.0, 2.5),
            };
            let pts: Vec<Point> = (0..n).map(|i| self.at(i, DEAD + (1.0 - DEAD) * self.value(s, i))).collect();
            let c = hex(s.color);
            // Win rates: a solid point per map, hollow with dashed edges into it when the map has
            // too few matches to trust.
            out += &format!(r#"<polygon points="{}" fill="{c}" fill-opacity="{fill}"/>"#, poly(&pts));
            for i in 0..n {
                let j = (i + 1) % n;
                let dash = if s.few(i) || s.few(j) { r#" stroke-dasharray="5 4""# } else { "" };
                out += &format!(
                    r#"<line x1="{:.1}" y1="{:.1}" x2="{:.1}" y2="{:.1}" stroke="{c}" stroke-opacity="{opacity}" stroke-width="{width}" stroke-linecap="round"{dash}/>"#,
                    pts[i].x, pts[i].y, pts[j].x, pts[j].y
                );
            }
            let r = if multi { 3.5 } else { 4.5 };
            for (i, p) in pts.iter().enumerate() {
                out += &if s.few(i) {
                    format!(r#"<circle cx="{:.1}" cy="{:.1}" r="{}" fill="{bg}" stroke="{c}" stroke-opacity="{opacity}" stroke-width="2"/>"#, p.x, p.y, r - 0.5)
                } else {
                    format!(r#"<circle cx="{:.1}" cy="{:.1}" r="{r}" fill="{c}" fill-opacity="{opacity}"/>"#, p.x, p.y)
                };
            }
        }
        out + "</svg>"
    }
}

impl<M> canvas::Program<M> for Chart {
    type State = ();

    /// The name of each map without an icon (the icons are widgets over the chart).
    fn draw(&self, _: &(), renderer: &Renderer, _: &Theme, bounds: Rectangle, _: mouse::Cursor) -> Vec<Geometry> {
        let mut frame = Frame::new(renderer, bounds.size());
        for (i, map) in self.maps.iter().enumerate() {
            if crate::mapicons::handle(map).is_some() {
                continue;
            }
            let won = self.series.iter().any(|s| s.spokes[i].wins > 0);
            frame.fill_text(canvas::Text {
                content: format::map_name(map),
                position: self.at(i, 1.32),
                color: if won { style::TEXT } else { style::MUTED },
                size: 13.0.into(),
                align_x: iced::alignment::Horizontal::Center.into(),
                align_y: iced::alignment::Vertical::Center,
                ..canvas::Text::default()
            });
        }
        vec![frame.into_geometry()]
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rating_tip_says_what_counts() {
        use pb::rating_change::Basis;
        // Noon UTC, so the local day is the same in most time zones.
        let at = |days: i64| Some(prost_types::Timestamp { seconds: 1_782_388_800 + days * 86_400, nanos: 0 });
        let c = |basis: Basis| pb::RatingChange {
            basis: basis as i32,
            change: 22,
            from: 22_211,
            to: 22_233,
            matches: 113,
            since: at(10),
            until: at(20),
            from_at: at(0),
            from_season: 4,
        };
        let tip = rating_tip(&c(Basis::SeasonEnd));
        assert_eq!(tip, "Premier rating 22,211 at the end of season 4 (Jun 25, 2026) → 22,233, over 113 rated matches from Jul 5, 2026 to Jul 15, 2026.");
        assert!(rating_tip(&c(Basis::Before)).starts_with("Premier rating 22,211 before these matches → 22,233 after them, over 113"));
        // Added up: no from and to.
        let tip = rating_tip(&pb::RatingChange { matches: 1, until: at(10), ..c(Basis::AddedUp) });
        assert!(tip.contains("added up: 1 rated match on Jul 5, 2026.") && !tip.contains('→'), "{tip}");
    }
}
