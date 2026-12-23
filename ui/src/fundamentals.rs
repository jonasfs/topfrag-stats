//! The Compare tab's fundamentals sections: per section a few
//! metrics, each a bar per player in their color, and the Premier tiers' averages as colored dots
//! on the same scale, with a faint line through the players' bars at each dot.
//!
//! Drawn with widgets (proportional fills), not a canvas: canvas shapes left copies behind on
//! iced 0.14's GPU renderer when the layout moved (see the summary's chart), and this scrolls.

use iced::widget::{column, container, row, space, stack, text, tooltip};
use iced::{Alignment, Border, Color, Element, Length};

use crate::rpc::pb;
use crate::style;

/// Fewer rounds than this behind a tier: its dot is hollow and its tooltip says so.
pub const FEW_TIER_ROUNDS: i32 = 1500;
/// The tiers, as in the daemon (store.Tiers).
pub const TIER_NAMES: [&str; 6] = ["<5k", "5–10k", "10–15k", "15–20k", "20–25k", "25k+"];
const TIER_MINS: [i32; 6] = [0, 5_000, 10_000, 15_000, 20_000, 25_000];

pub fn tier_color(i: usize) -> Color {
    crate::format::premier_color(TIER_MINS[i.min(5)])
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Section {
    Overview,
    /// Crosshair placement, height and time to damage, CS2 only.
    Aim,
    Opening,
    Flashes,
    Trades,
    Impact,
    Clutches,
    Utility,
    Sides,
}

impl Section {
    pub const ALL: [Section; 9] = [
        Section::Overview,
        Section::Aim,
        Section::Opening,
        Section::Flashes,
        Section::Trades,
        Section::Impact,
        Section::Clutches,
        Section::Utility,
        Section::Sides,
    ];

    pub fn name(self) -> &'static str {
        match self {
            Section::Overview => "Overview",
            Section::Aim => "Aim",
            Section::Opening => "Opening duels",
            Section::Flashes => "Flashes",
            Section::Trades => "Trades",
            Section::Impact => "Round impact",
            Section::Clutches => "Clutches",
            Section::Utility => "Utility",
            Section::Sides => "CT vs T",
        }
    }
}

/// A player in the graphs: name, color, and their counts (None while loading or without any).
pub struct Row<'a> {
    pub name: &'a str,
    pub color: Color,
    pub counts: Option<&'a pb::Fundamentals>,
}

/// A shown tier: its index into TIER_NAMES and its counts.
pub struct TierRow<'a> {
    pub index: usize,
    pub tier: &'a pb::TierFundamentals,
}

/// A part of a stacked bar: its value and color.
type Part = (f64, Color);

struct Metric {
    label: &'static str,
    tip: Option<&'static str>,
    value: fn(&pb::Fundamentals) -> Option<f64>,
    show: fn(f64) -> String,
    /// A stacked bar: its parts (summing to the value), and their names for the legend.
    parts: Option<(fn(&pb::Fundamentals) -> Vec<Part>, &'static [(&'static str, Color)])>,
}

const GREEN: Color = style::WIN_GREEN;
const RED: Color = style::LOSS_RED;

fn ratio(a: i32, b: i32) -> Option<f64> {
    (b > 0).then(|| a as f64 / b as f64)
}
fn per100(n: i32, rounds: i32) -> Option<f64> {
    ratio(n, rounds).map(|v| 100.0 * v)
}
fn pct(v: f64) -> String {
    format!("{v:.0}%")
}
fn one(v: f64) -> String {
    format!("{v:.1}")
}
fn two(v: f64) -> String {
    format!("{v:.2}")
}
fn side(f: &pb::Fundamentals, ct: bool) -> pb::SideFundamentals {
    (if ct { f.ct } else { f.t }).unwrap_or_default()
}
fn openings(f: &pb::Fundamentals) -> (i32, i32) {
    let (ct, t) = (side(f, true), side(f, false));
    (ct.opening_kills + t.opening_kills, ct.opening_deaths + t.opening_deaths)
}
fn at(v: &[i32], i: usize) -> i32 {
    v.get(i).copied().unwrap_or(0)
}

const OPENING_PARTS: &[(&str, Color)] = &[("kills", GREEN), ("deaths", RED)];
const TRADE_PARTS: &[(&str, Color)] = &[("traded", GREEN), ("missed", RED)];
const MULTI_PARTS: &[(&str, Color)] = &[
    ("2K", Color::from_rgb(0.45, 0.62, 0.85)),
    ("3K", Color::from_rgb(0.42, 0.49, 1.0)),
    ("4K", Color::from_rgb(0.76, 0.40, 1.0)),
    ("5K", Color::from_rgb(1.0, 0.84, 0.0)),
];
const NADE_PARTS: &[(&str, Color)] = &[
    ("flash", Color::from_rgb(0.92, 0.92, 0.75)),
    ("smoke", Color::from_rgb(0.62, 0.66, 0.70)),
    ("HE", Color::from_rgb(0.45, 0.75, 0.45)),
    ("fire", Color::from_rgb(1.0, 0.55, 0.25)),
    ("decoy", Color::from_rgb(0.45, 0.45, 0.50)),
];

fn metrics(s: Section) -> Vec<Metric> {
    let m = |label, tip, value, show| Metric { label, tip, value, show, parts: None };
    match s {
        Section::Overview => vec![],
        // Medians: lower is better for all three.
        Section::Aim => vec![
            m("Crosshair placement", Some(style::PLACEMENT_TIP), |f| f.aim.and_then(|a| a.placement), |v| format!("{v:.1}°")),
            m("Crosshair height", Some(style::HEIGHT_TIP), |f| f.aim.and_then(|a| a.height), |v| format!("{v:.2}°")),
            m("Time to damage", Some(style::TIME_TO_DAMAGE_TIP), |f| f.aim.and_then(|a| a.time_to_damage_ms), |v| format!("{v:.0} ms")),
        ],
        Section::Opening => vec![
            Metric {
                label: "Opening duels per 100 rounds",
                tip: Some("The round's first kill: the player got it (kill) or was its victim (death)."),
                value: |f| {
                    let (k, d) = openings(f);
                    per100(k + d, f.rounds)
                },
                show: one,
                parts: Some((
                    |f| {
                        let (k, d) = openings(f);
                        let r = f.rounds.max(1) as f64;
                        vec![(100.0 * k as f64 / r, GREEN), (100.0 * d as f64 / r, RED)]
                    },
                    OPENING_PARTS,
                )),
            },
            m("Opening success", Some("Opening kills out of opening duels."), |f| {
                let (k, d) = openings(f);
                ratio(k, k + d).map(|v| 100.0 * v)
            }, pct),
            m("Round won after their opening kill", None, |f| ratio(f.opening_kill_wins, openings(f).0).map(|v| 100.0 * v), pct),
            m("Round won after their opening death", None, |f| ratio(f.opening_death_wins, openings(f).1).map(|v| 100.0 * v), pct),
        ],
        Section::Flashes => vec![
            m("Enemies flashed per 100 rounds", None, |f| per100(f.enemies_flashed, f.rounds), one),
            m("Enemies flashed per flashbang", None, |f| ratio(f.enemies_flashed, f.flashbangs), two),
            m("Blind time per enemy flashed", None, |f| ratio(f.enemy_blind_ms as i32, f.enemies_flashed).map(|ms| ms / 1000.0), |v| format!("{v:.2} s")),
            m("Teammates flashed per 100 rounds", Some("Lower is better."), |f| per100(f.teammates_flashed, f.rounds), one),
        ],
        Section::Trades => vec![
            Metric {
                label: "Trade chances per 100 rounds",
                tip: Some(style::MISSED_TRADES_TIP),
                value: |f| per100(f.trade_kills + f.missed_trades, f.trade_rounds),
                show: one,
                parts: Some((
                    |f| {
                        let r = f.trade_rounds.max(1) as f64;
                        vec![(100.0 * f.trade_kills as f64 / r, GREEN), (100.0 * f.missed_trades as f64 / r, RED)]
                    },
                    TRADE_PARTS,
                )),
            },
            m("Trade success", Some("Trade kills out of trade chances (trade kills and missed trades)."), |f| {
                ratio(f.trade_kills, f.trade_kills + f.missed_trades).map(|v| 100.0 * v)
            }, pct),
            m("Missed trades tried", Some("Missed trades where they damaged the killer or died to them."), |f| {
                ratio(f.missed_trades_attempted, f.missed_trades).map(|v| 100.0 * v)
            }, pct),
            m("Deaths traded", None, |f| ratio(f.traded_deaths, f.trade_deaths).map(|v| 100.0 * v), pct),
            // Out of deaths, as the
            // player table's column.
            m("Untradeable deaths", Some(style::NO_TRADE_SHARE_TIP), |f| ratio(f.untradeable_deaths, f.trade_deaths).map(|v| 100.0 * v), pct),
        ],
        Section::Impact => vec![
            Metric {
                label: "Multi-kill rounds per 100 rounds",
                tip: None,
                value: |f| per100(f.multi_kills.iter().sum(), f.rounds),
                show: one,
                parts: Some((
                    |f| {
                        let r = f.rounds.max(1) as f64;
                        (0..4).map(|i| (100.0 * at(&f.multi_kills, i) as f64 / r, MULTI_PARTS[i].1)).collect()
                    },
                    MULTI_PARTS,
                )),
            },
            m("Kills per round", None, |f| ratio(side(f, true).kills + side(f, false).kills, f.rounds), two),
            m("Damage per round", None, |f| ratio(side(f, true).damage + side(f, false).damage, f.rounds), |v| format!("{v:.0}")),
            m("Survived", None, |f| ratio(side(f, true).survived + side(f, false).survived, f.rounds).map(|v| 100.0 * v), pct),
        ],
        Section::Clutches => {
            let mut v = vec![m("Clutches per 100 rounds", Some("Rounds where they were the last alive against 1 to 5 enemies."), |f| {
                per100(f.clutches.iter().sum(), f.rounds)
            }, one)];
            let won: [fn(&pb::Fundamentals) -> Option<f64>; 5] = [
                |f| ratio(at(&f.clutches_won, 0), at(&f.clutches, 0)).map(|v| 100.0 * v),
                |f| ratio(at(&f.clutches_won, 1), at(&f.clutches, 1)).map(|v| 100.0 * v),
                |f| ratio(at(&f.clutches_won, 2), at(&f.clutches, 2)).map(|v| 100.0 * v),
                |f| ratio(at(&f.clutches_won, 3), at(&f.clutches, 3)).map(|v| 100.0 * v),
                |f| ratio(at(&f.clutches_won, 4), at(&f.clutches, 4)).map(|v| 100.0 * v),
            ];
            for (i, label) in ["1v1 won", "1v2 won", "1v3 won", "1v4 won", "1v5 won"].into_iter().enumerate() {
                v.push(m(label, None, won[i], pct));
            }
            v
        }
        Section::Utility => vec![
            Metric {
                label: "Grenades thrown per round",
                tip: None,
                value: |f| ratio(f.flashbangs + f.smokes + f.he_grenades + f.fire_grenades + f.decoys, f.rounds),
                show: two,
                parts: Some((
                    |f| {
                        let r = f.rounds.max(1) as f64;
                        [f.flashbangs, f.smokes, f.he_grenades, f.fire_grenades, f.decoys]
                            .iter()
                            .enumerate()
                            .map(|(i, n)| (*n as f64 / r, NADE_PARTS[i].1))
                            .collect()
                    },
                    NADE_PARTS,
                )),
            },
            m("HE damage per round", None, |f| ratio(f.he_damage, f.utility_rounds), one),
            m("Fire damage per round", None, |f| ratio(f.fire_damage, f.utility_rounds), one),
            m("Nades unused per death", Some(style::UNUSED_UTILITY_TIP), |f| ratio(f.unused_utility, f.trade_deaths), two),
        ],
        Section::Sides => vec![], // drawn by `sides`
    }
}

const NAME_W: f32 = 150.0;
const VALUE_W: f32 = 70.0;
const BAR_H: f32 = 14.0;
/// The bars' scale in FillPortion units.
const SCALE: f64 = 1000.0;

/// A section's graphs.
pub fn view<'a, M: 'a>(section: Section, players: &[Row<'a>], tiers: &[TierRow<'a>]) -> Element<'a, M> {
    let mut c = column![].spacing(22);
    let plots = scatters(section);
    // Rows of plots: a lone one across the card, two side by side (a CT and T pair, or Flashes'
    // plots on the same x axis).
    let mut rest = &plots[..];
    for n in plot_rows(plots.len()) {
        let (here, after) = rest.split_at(n.min(rest.len()));
        rest = after;
        if let [one] = here {
            c = c.push(scatter(one, players, tiers));
        } else {
            let mut pair = row![].spacing(16);
            for sc in here {
                pair = pair.push(container(scatter(sc, players, tiers)).width(Length::FillPortion(1)));
            }
            c = c.push(pair);
        }
    }
    for m in metrics(section).into_iter().filter(|m| plots.is_empty() || !in_scatter(m.label)) {
        c = c.push(graph(&m, players, tiers));
    }
    c.into()
}

/// A stat of the CT vs T section: its value over one side's rounds.
struct SideStat {
    label: &'static str,
    tip: Option<&'static str>,
    value: fn(&pb::SideFundamentals) -> Option<f64>,
    show: fn(f64) -> String,
    /// More isn't simply better: the differences stay gray.
    neutral: bool,
    /// The scale is never narrower than this, so a small gap doesn't look like a big one.
    least: f64,
}

const SIDE_STATS: [SideStat; 6] = [
    SideStat { label: "K/D", tip: None, value: |s| ratio(s.kills, s.deaths), show: two, neutral: false, least: 0.6 },
    SideStat { label: "Damage per round", tip: None, value: |s| ratio(s.damage, s.rounds), show: |v| format!("{v:.0}"), neutral: false, least: 30.0 },
    SideStat {
        label: "KAST",
        tip: Some("Rounds with a kill, an assist, survived, or whose killer a teammate killed right after."),
        value: |s| per100(s.kast_rounds, s.rounds),
        show: pct,
        neutral: false,
        least: 20.0,
    },
    SideStat {
        label: "Opening success",
        tip: Some("Opening kills out of opening duels: the round's first kill, the player's or on them."),
        value: |s| per100(s.opening_kills, s.opening_kills + s.opening_deaths),
        show: pct,
        neutral: false,
        least: 30.0,
    },
    SideStat {
        label: "Trade success",
        tip: Some(style::MISSED_TRADES_TIP),
        value: |s| per100(s.trade_kills, s.trade_kills + s.missed_trades),
        show: pct,
        neutral: false,
        least: 30.0,
    },
    SideStat { label: "Survived", tip: Some("Rounds survived. Staying alive isn't always the better round, so differences aren't colored."), value: |s| per100(s.survived, s.rounds), show: pct, neutral: true, least: 20.0 },
];

/// Fewer rounds than this on a side: the numbers move a lot, so they're grayed.
const FEW_SIDE_ROUNDS: i32 = 100;

/// The CT vs T section: a card per stat, and in it a line per player from their T dot to their
/// CT dot, so the line's length is how one-sided they are. The tiers are drawn the same way, hollow:
/// a stat that's easier on one side for everybody shows there. `wide`: two cards per row.
pub fn sides<'a, M: 'a>(players: &[Row<'a>], tiers: &[TierRow<'a>], wide: bool) -> Element<'a, M> {
    let key = |c: Color, label: &'a str| row![swatch(c, 10.0), text(label).size(13)].spacing(6).align_y(Alignment::Center);
    let legend = row![
        key(style::T_BRIGHT, "T"),
        key(style::CT_BRIGHT, "CT"),
        text("The longer the line, the more one-sided. Hollow dots: the average of a Premier tier.").size(13).color(style::MUTED),
    ]
    .spacing(14)
    .align_y(Alignment::Center);
    let mut c = column![legend].spacing(14);
    for pair in SIDE_STATS.chunks(if wide { 2 } else { 1 }) {
        let mut r = row![].spacing(14);
        for s in pair {
            r = r.push(container(side_card(s, players, tiers)).width(Length::FillPortion(1)));
        }
        c = c.push(r);
    }
    c.into()
}

fn side_card<'a, M: 'a>(s: &SideStat, players: &[Row<'a>], tiers: &[TierRow<'a>]) -> Element<'a, M> {
    const NAME: f32 = 116.0;
    const NUMBER: f32 = 44.0;
    const DOT: f32 = 12.0;
    let both = |f: Option<&pb::Fundamentals>| -> (Option<f64>, Option<f64>) {
        match f {
            Some(f) => ((s.value)(&side(f, false)), (s.value)(&side(f, true))),
            None => (None, None),
        }
    };
    let mine: Vec<_> = players.iter().map(|p| both(p.counts)).collect();
    let theirs: Vec<_> = tiers.iter().map(|t| both(t.tier.fundamentals.as_ref())).collect();
    let all: Vec<f64> = mine.iter().chain(&theirs).flat_map(|&(t, ct)| [t, ct]).flatten().collect();
    let (lo, hi) = side_scale(&all, s.least);
    let units = move |v: f64| ((v - lo) / (hi - lo) * SCALE).round().clamp(0.0, SCALE) as u16;
    // One tier shown: how far above or below it each side is.
    let against = match (&theirs[..], tiers) {
        ([(Some(t), Some(ct))], [tier]) => Some((*t, *ct, TIER_NAMES[tier.index])),
        _ => None,
    };

    let head = |label: String, w: f32| container(text(label).size(12).color(style::MUTED)).width(w).align_x(Alignment::End);
    let mut title = row![text(s.label).size(15)].spacing(6).align_y(Alignment::Center);
    if let Some(t) = s.tip {
        title = title.push(style::info(t));
    }
    title = title.push(space::horizontal()).push(head("T".into(), NUMBER)).push(head("CT".into(), NUMBER));
    if let Some((_, _, name)) = against {
        title = title.push(head(format!("against {name}"), 2.0 * NUMBER + 6.0));
    }
    let mut c = column![title].spacing(8);

    let line = |name: Element<'a, M>, (t, ct): (Option<f64>, Option<f64>), color: Color, hollow: bool, few: (bool, bool), diff: Element<'a, M>, tip: String| -> Element<'a, M> {
        let dot = |v: f64, c: Color| {
            let d = container(space::horizontal()).width(DOT).height(DOT).style(move |_| container::Style {
                background: Some(if hollow { style::SURFACE } else { c }.into()),
                border: Border { color: c, width: 2.0, radius: (DOT / 2.0).into() },
                ..Default::default()
            });
            at_mark(units(v), d.into())
        };
        let mut track = stack![container(
            container(space::horizontal()).width(Length::Fill).height(1).style(|_| container::Style::default().background(style::LINE))
        )
        .center_y(DOT)];
        if let (Some(t), Some(ct)) = (t, ct) {
            let (a, b) = (units(t.min(ct)), units(t.max(ct)));
            let mut l = row![].align_y(Alignment::Center).height(DOT);
            if a > 0 {
                l = l.push(space::horizontal().width(Length::FillPortion(a)));
            }
            if b > a {
                l = l.push(container(space::horizontal()).width(Length::FillPortion(b - a)).height(if hollow { 2 } else { 4 }).style(move |_| {
                    container::Style::default().background(Color { a: if hollow { 0.5 } else { 0.8 }, ..color })
                }));
            }
            if b < SCALE as u16 {
                l = l.push(space::horizontal().width(Length::FillPortion(SCALE as u16 - b)));
            }
            track = track.push(container(l).padding([0.0, DOT / 2.0]));
        }
        for (v, c) in [(t, style::T_BRIGHT), (ct, style::CT_BRIGHT)] {
            if let Some(v) = v {
                track = track.push(dot(v, c));
            }
        }
        let number = |v: Option<f64>, c: Color, few: bool| {
            let shown = v.map(s.show).unwrap_or_else(|| "–".into());
            container(text(shown).size(14).color(if few || v.is_none() { style::MUTED } else { c })).width(NUMBER).align_x(Alignment::End)
        };
        let r = row![
            container(name).width(NAME).clip(true),
            track.width(Length::Fill),
            number(t, style::T_BRIGHT, few.0),
            number(ct, style::CT_BRIGHT, few.1),
            diff
        ]
        .spacing(6)
        .align_y(Alignment::Center);
        tooltip(r, container(text(tip).size(13)).padding(8).style(style::menu), tooltip::Position::Top).into()
    };
    let rounds = |f: Option<&pb::Fundamentals>| f.map_or((0, 0), |f| (side(f, false).rounds, side(f, true).rounds));
    let blank = |on: bool| -> Element<'a, M> { space::horizontal().width(if on { 2.0 * NUMBER + 6.0 } else { 0.0 }).into() };

    for (p, &(t, ct)) in players.iter().zip(&mine) {
        let (rt, rct) = rounds(p.counts);
        let few = (rt < FEW_SIDE_ROUNDS, rct < FEW_SIDE_ROUNDS);
        let name = row![swatch(p.color, 10.0), text(p.name.to_string()).size(13).wrapping(text::Wrapping::None)].spacing(6).align_y(Alignment::Center);
        let diff = match against {
            None => blank(false),
            Some((tt, tct, _)) => {
                let d = |v: Option<f64>, from: f64, few: bool| {
                    let v = v.map(|v| v - from);
                    // With the stat's own rounding (percentages in points); what rounds to nothing is gray.
                    let shown = v.map(|v| (s.show)(v.abs()).trim_end_matches('%').to_string()).unwrap_or_default();
                    let zero = shown.chars().all(|c| !c.is_ascii_digit() || c == '0');
                    let (sign, color) = match v {
                        Some(v) if !zero && v > 0.0 => ("+", style::WIN_GREEN),
                        Some(_) if !zero => ("−", style::LOSS_RED),
                        _ => ("", style::MUTED),
                    };
                    let color = if few || s.neutral { style::MUTED } else { color };
                    container(text(format!("{sign}{shown}")).size(14).color(color)).width(NUMBER).align_x(Alignment::End)
                };
                row![d(t, tt, few.0), d(ct, tct, few.1)].spacing(6).into()
            }
        };
        let tip = match p.counts {
            None => "Loading…".to_string(),
            Some(_) => format!("{}: {} T rounds, {} CT rounds", p.name, crate::format::thousands(rt), crate::format::thousands(rct)),
        };
        c = c.push(line(name.into(), (t, ct), p.color, false, few, diff, tip));
    }
    for (tier, &v) in tiers.iter().zip(&theirs) {
        let (rt, rct) = rounds(tier.tier.fundamentals.as_ref());
        let color = tier_color(tier.index);
        let name = row![swatch(color, 10.0), text(TIER_NAMES[tier.index]).size(13).color(style::MUTED)].spacing(6).align_y(Alignment::Center);
        let few = rt + rct < FEW_TIER_ROUNDS;
        let tip = format!(
            "Premier {}: {} players, {} rounds{}",
            TIER_NAMES[tier.index],
            tier.tier.players,
            crate::format::thousands(rt + rct),
            if few { " (few: a rough average)" } else { "" }
        );
        c = c.push(line(name.into(), v, color, true, (few, few), blank(against.is_some()), tip));
    }
    container(c).padding([12, 14]).width(Length::Fill).style(style::card).into()
}

/// A CT vs T card's scale: around its values, at least `least` wide.
fn side_scale(values: &[f64], least: f64) -> (f64, f64) {
    let lo = values.iter().copied().fold(f64::INFINITY, f64::min);
    let hi = values.iter().copied().fold(f64::NEG_INFINITY, f64::max);
    if values.is_empty() {
        return (0.0, 1.0);
    }
    let half = ((hi - lo) * 1.2).max(least) / 2.0;
    let mid = (lo + hi) / 2.0;
    (mid - half, mid + half)
}

fn graph<'a, M: 'a>(m: &Metric, players: &[Row<'a>], tiers: &[TierRow<'a>]) -> Element<'a, M> {
    let values: Vec<Option<f64>> = players.iter().map(|p| p.counts.filter(|f| f.rounds > 0).and_then(m.value)).collect();
    let tier_values: Vec<Option<f64>> = tiers.iter().map(|t| t.tier.fundamentals.as_ref().filter(|f| f.rounds > 0).and_then(m.value)).collect();
    let max = values.iter().chain(&tier_values).flatten().fold(0.0_f64, |a, &b| a.max(b));
    let max = if max > 0.0 { max * 1.08 } else { 1.0 };
    let units = |v: f64| ((v / max) * SCALE).round().clamp(0.0, SCALE) as u16;

    let mut title = row![text(m.label).size(14)].spacing(6).align_y(Alignment::Center);
    if let Some(t) = m.tip {
        title = title.push(style::info(t));
    }
    if let Some((_, names)) = m.parts {
        title = title.push(space::horizontal().width(8));
        for (n, c) in names.iter() {
            title = title.push(row![swatch(*c, 9.0), text(*n).size(12).color(style::MUTED)].spacing(4).align_y(Alignment::Center));
        }
    }
    let mut c = column![title].spacing(5);

    // The tiers' positions, for the lines through the bars.
    let marks: Vec<(u16, Color)> = tiers.iter().zip(&tier_values).filter_map(|(t, v)| v.map(|v| (units(v), tier_color(t.index)))).collect();
    for (p, v) in players.iter().zip(&values) {
        let bar: Element<'a, M> = match v {
            None => space::horizontal().into(),
            Some(v) => {
                let fill = units(*v);
                let mut bar = row![].height(BAR_H);
                match (m.parts, p.counts) {
                    (Some((parts, _)), Some(f)) => {
                        for (pv, color) in parts(f) {
                            let u = units(pv);
                            if u > 0 {
                                bar = bar.push(block(u, color, 1.0));
                            }
                        }
                    }
                    _ => bar = bar.push(block(fill, p.color, 0.85)),
                }
                if fill < SCALE as u16 {
                    bar = bar.push(space::horizontal().width(Length::FillPortion(SCALE as u16 - fill)));
                }
                bar.into()
            }
        };
        let mut track = stack![container(bar).height(BAR_H).center_y(BAR_H)];
        for (u, color) in &marks {
            track = track.push(at_mark(*u, container(space::vertical()).width(2).height(BAR_H).style(line_style(*color)).into()));
        }
        let shown = match v {
            Some(v) => text((m.show)(*v)).size(14),
            None => text(if p.counts.is_none() { "…" } else { "–" }).size(14).color(style::MUTED),
        };
        let name = row![swatch(p.color, 10.0), text(p.name.to_string()).size(13)].spacing(6).align_y(Alignment::Center);
        c = c.push(
            row![container(name).width(NAME_W).clip(true), track.width(Length::Fill), container(shown).width(VALUE_W).align_x(Alignment::End)]
                .spacing(10)
                .align_y(Alignment::Center),
        );
    }
    // The tiers' dots on their own row.
    if !tiers.is_empty() {
        let mut dots = stack![container(space::horizontal()).height(16)];
        for (t, v) in tiers.iter().zip(&tier_values) {
            let Some(v) = v else { continue };
            let rounds = t.tier.fundamentals.as_ref().map_or(0, |f| f.rounds);
            let few = rounds < FEW_TIER_ROUNDS;
            let color = tier_color(t.index);
            let tip = format!(
                "Premier {}: {}{}\n{} players, {} rounds",
                TIER_NAMES[t.index],
                (m.show)(*v),
                if few { " (few rounds)" } else { "" },
                t.tier.players,
                rounds
            );
            let dot = container(space::horizontal()).width(12).height(12).style(move |_| container::Style {
                background: (!few).then(|| color.into()),
                border: Border { color, width: 2.0, radius: style::RADIUS.into() },
                ..Default::default()
            });
            let dot = tooltip(dot, container(text(tip).size(13)).padding(8).style(style::menu), tooltip::Position::Top);
            dots = dots.push(at_mark(units(*v), container(dot).center_y(16).into()));
        }
        let label = text("Premier tiers").size(12).color(style::MUTED);
        c = c.push(
            row![container(label).width(NAME_W), dots.width(Length::Fill), space::horizontal().width(VALUE_W)].spacing(10).align_y(Alignment::Center),
        );
    }
    container(c).padding([12, 14]).width(Length::Fill).style(style::card).into()
}

/// A widget placed at `u` of the scale (its left edge there, nudged back by half its width).
fn at_mark<'a, M: 'a>(u: u16, w: Element<'a, M>) -> Element<'a, M> {
    let mut r = row![].align_y(Alignment::Center);
    if u > 0 {
        r = r.push(space::horizontal().width(Length::FillPortion(u)));
    }
    r = r.push(w);
    if u < SCALE as u16 {
        r = r.push(space::horizontal().width(Length::FillPortion(SCALE as u16 - u)));
    }
    r.into()
}

fn block<'a, M: 'a>(u: u16, color: Color, alpha: f32) -> Element<'a, M> {
    container(space::horizontal())
        .width(Length::FillPortion(u))
        .height(BAR_H)
        .style(move |_| container::Style { background: Some(Color { a: alpha, ..color }.into()), ..Default::default() })
        .into()
}

fn line_style(color: Color) -> impl Fn(&iced::Theme) -> container::Style {
    move |_| container::Style { background: Some(Color { a: 0.55, ..color }.into()), ..Default::default() }
}

pub fn swatch<'a, M: 'a>(color: Color, size: f32) -> Element<'a, M> {
    container(space::horizontal())
        .width(size)
        .height(size)
        .style(move |_| container::Style {
            background: Some(color.into()),
            border: Border { radius: (size / 2.0).into(), ..Border::default() },
            ..Default::default()
        })
        .into()
}

/// A scatter plot:
/// a dot per player in their color with their name,
/// the shown tiers as rings in their rating color (dashed with few rounds). The shapes are an SVG
/// and the labels widgets placed over it, as the summary's chart (canvas shapes left copies behind).
#[derive(Clone, Copy)]
pub struct Scatter {
    pub title: &'static str,
    pub tip: Option<&'static str>,
    pub x_label: &'static str,
    pub y_label: &'static str,
    pub x: fn(&pb::Fundamentals) -> Option<f64>,
    pub y: fn(&pb::Fundamentals) -> Option<f64>,
    pub x_show: fn(f64) -> String,
    pub y_show: fn(f64) -> String,
    /// Where the standouts are, e.g. "↗ duel often and win them".
    pub hint: &'static str,
}

/// How many plots each row of a section holds: one alone, else two by two, so a CT and T pair
/// shares a row.
fn plot_rows(n: usize) -> Vec<usize> {
    (0..n).step_by(2).map(|i| (n - i).min(2)).collect()
}

fn scatters(s: Section) -> Vec<Scatter> {
    match s {
        // One plot per side, each per
        // 100 rounds of that side.
        Section::Opening => vec![
            Scatter {
                title: "Opening duels on CT",
                tip: Some("The round's first kill in CT rounds: the player got it or was its victim. Success: opening kills out of opening duels."),
                x_label: "opening duels per 100 CT rounds",
                y_label: "opening success on CT",
                x: |f| {
                    let s = side(f, true);
                    per100(s.opening_kills + s.opening_deaths, s.rounds)
                },
                y: |f| {
                    let s = side(f, true);
                    ratio(s.opening_kills, s.opening_kills + s.opening_deaths).map(|v| 100.0 * v)
                },
                x_show: one,
                y_show: pct,
                hint: "↗ take many opening duels and win them",
            },
            Scatter {
                title: "Opening duels on T",
                tip: Some("The round's first kill in T rounds: the player got it or was its victim. Success: opening kills out of opening duels."),
                x_label: "opening duels per 100 T rounds",
                y_label: "opening success on T",
                x: |f| {
                    let s = side(f, false);
                    per100(s.opening_kills + s.opening_deaths, s.rounds)
                },
                y: |f| {
                    let s = side(f, false);
                    ratio(s.opening_kills, s.opening_kills + s.opening_deaths).map(|v| 100.0 * v)
                },
                x_show: one,
                y_show: pct,
                hint: "↗ take many opening duels and win them",
            },
        ],
        // Crosshair placement against time to damage: both lower is better.
        Section::Aim => vec![Scatter {
            title: "Crosshair placement and time to damage",
            tip: Some("Medians over every time the game spotted an enemy for the player. Lower is better for both. CS2 matches only; scoped snipers don't count."),
            x_label: "crosshair placement (degrees)",
            y_label: "time to damage (ms)",
            x: |f| f.aim.and_then(|a| a.placement),
            y: |f| f.aim.and_then(|a| a.time_to_damage_ms),
            x_show: one,
            y_show: |v| format!("{v:.0}"),
            hint: "↙ crosshair already on them, and quick",
        }],
        // One plot per side.
        Section::Trades => vec![
        Scatter {
            title: "Trades on CT",
            tip: Some(style::MISSED_TRADES_TIP),
            x_label: "trade chances per 100 CT rounds",
            y_label: "trade success on CT",
            x: |f| {
                let s = side(f, true);
                per100(s.trade_kills + s.missed_trades, s.trade_rounds)
            },
            y: |f| {
                let s = side(f, true);
                ratio(s.trade_kills, s.trade_kills + s.missed_trades).map(|v| 100.0 * v)
            },
            x_show: one,
            y_show: pct,
            hint: "↗ often in position to trade, and trade",
        },
        Scatter {
            title: "Trades on T",
            tip: Some(style::MISSED_TRADES_TIP),
            x_label: "trade chances per 100 T rounds",
            y_label: "trade success on T",
            x: |f| {
                let s = side(f, false);
                per100(s.trade_kills + s.missed_trades, s.trade_rounds)
            },
            y: |f| {
                let s = side(f, false);
                ratio(s.trade_kills, s.trade_kills + s.missed_trades).map(|v| 100.0 * v)
            },
            x_show: one,
            y_show: pct,
            hint: "↗ often in position to trade, and trade",
        },
        // Untradeable deaths against the trade chances: close to teammates
        // when they die, and when the player dies; one plot per side, on one row under the trades.
        Scatter {
            title: "Untradeable deaths on CT",
            tip: Some(style::NO_TRADE_SHARE_TIP),
            x_label: "trade chances per 100 CT rounds",
            y_label: "untradeable deaths on CT",
            x: |f| {
                let s = side(f, true);
                per100(s.trade_kills + s.missed_trades, s.trade_rounds)
            },
            y: |f| {
                let s = side(f, true);
                ratio(s.untradeable_deaths, s.trade_deaths).map(|v| 100.0 * v)
            },
            x_show: one,
            y_show: pct,
            hint: "↘ near teammates, and near them when dying",
        },
        Scatter {
            title: "Untradeable deaths on T",
            tip: Some(style::NO_TRADE_SHARE_TIP),
            x_label: "trade chances per 100 T rounds",
            y_label: "untradeable deaths on T",
            x: |f| {
                let s = side(f, false);
                per100(s.trade_kills + s.missed_trades, s.trade_rounds)
            },
            y: |f| {
                let s = side(f, false);
                ratio(s.untradeable_deaths, s.trade_deaths).map(|v| 100.0 * v)
            },
            x_show: one,
            y_show: pct,
            hint: "↘ near teammates, and near them when dying",
        }],
        // Plots against the flashes thrown: enemies flashed, teammates
        // flashed, then teammates killed while blind from the
        // player's flash, in the user's order; each split into CT and T on one row,
        // per 100 rounds of that side.
        Section::Flashes => vec![
            Scatter {
                title: "Enemies flashed on CT",
                tip: None,
                x_label: "flashbangs thrown per 100 CT rounds",
                y_label: "enemies flashed per 100 CT rounds",
                x: |f| per100(side(f, true).flashbangs, side(f, true).rounds),
                y: |f| per100(side(f, true).enemies_flashed, side(f, true).rounds),
                x_show: one,
                y_show: one,
                hint: "↖ many enemies for each flash",
            },
            Scatter {
                title: "Enemies flashed on T",
                tip: None,
                x_label: "flashbangs thrown per 100 T rounds",
                y_label: "enemies flashed per 100 T rounds",
                x: |f| per100(side(f, false).flashbangs, side(f, false).rounds),
                y: |f| per100(side(f, false).enemies_flashed, side(f, false).rounds),
                x_show: one,
                y_show: one,
                hint: "↖ many enemies for each flash",
            },
            Scatter {
                title: "Teammates flashed on CT",
                tip: Some("Lower is better."),
                x_label: "flashbangs thrown per 100 CT rounds",
                y_label: "teammates flashed per 100 CT rounds",
                x: |f| per100(side(f, true).flashbangs, side(f, true).rounds),
                y: |f| per100(side(f, true).teammates_flashed, side(f, true).rounds),
                x_show: one,
                y_show: one,
                hint: "↘ few teammates for each flash",
            },
            Scatter {
                title: "Teammates flashed on T",
                tip: Some("Lower is better."),
                x_label: "flashbangs thrown per 100 T rounds",
                y_label: "teammates flashed per 100 T rounds",
                x: |f| per100(side(f, false).flashbangs, side(f, false).rounds),
                y: |f| per100(side(f, false).teammates_flashed, side(f, false).rounds),
                x_show: one,
                y_show: one,
                hint: "↘ few teammates for each flash",
            },
            Scatter {
                title: "Teammates killed while flashed on CT",
                tip: Some(style::TEAM_FLASH_DEATHS_TIP),
                x_label: "flashbangs thrown per 100 CT rounds",
                y_label: "teammates killed blind per 100 CT rounds",
                x: |f| per100(side(f, true).flashbangs, side(f, true).rounds),
                y: |f| per100(side(f, true).team_flash_deaths, side(f, true).utility_rounds),
                x_show: one,
                y_show: one,
                hint: "↘ few teammates lost to each flash",
            },
            Scatter {
                title: "Teammates killed while flashed on T",
                tip: Some(style::TEAM_FLASH_DEATHS_TIP),
                x_label: "flashbangs thrown per 100 T rounds",
                y_label: "teammates killed blind per 100 T rounds",
                x: |f| per100(side(f, false).flashbangs, side(f, false).rounds),
                y: |f| per100(side(f, false).team_flash_deaths, side(f, false).utility_rounds),
                x_show: one,
                y_show: one,
                hint: "↘ few teammates lost to each flash",
            },
        ],
        // Every grenade that can set up a kill.
        Section::Utility => vec![
            Scatter {
                title: "Utility assists on CT",
                tip: Some(style::UTILITY_ASSISTS_TIP),
                x_label: "flashes, HE and fire thrown per 100 CT rounds",
                y_label: "utility assists per 100 CT rounds",
                x: |f| per100(side(f, true).utility_thrown, side(f, true).rounds),
                y: |f| per100(side(f, true).utility_assists, side(f, true).utility_rounds),
                x_show: one,
                y_show: one,
                hint: "↖ many assists for each grenade",
            },
            Scatter {
                title: "Utility assists on T",
                tip: Some(style::UTILITY_ASSISTS_TIP),
                x_label: "flashes, HE and fire thrown per 100 T rounds",
                y_label: "utility assists per 100 T rounds",
                x: |f| per100(side(f, false).utility_thrown, side(f, false).rounds),
                y: |f| per100(side(f, false).utility_assists, side(f, false).utility_rounds),
                x_show: one,
                y_show: one,
                hint: "↖ many assists for each grenade",
            },
        ],
        _ => vec![],
    }
}

/// The bar graphs a section's scatter plots replace.
fn in_scatter(label: &str) -> bool {
    matches!(
        label,
        "Opening duels per 100 rounds"
            | "Opening success"
            | "Trade chances per 100 rounds"
            | "Trade success"
            | "Enemies flashed per 100 rounds"
            | "Teammates flashed per 100 rounds"
            | "Flashbangs thrown per 100 rounds"
            | "Untradeable deaths"
            | "Crosshair placement"
            | "Time to damage"
    )
}

/// Round numbers for an axis: a step of 1, 2 or 5 times a power of ten, about 4 of them.
fn ticks(lo: f64, hi: f64) -> Vec<f64> {
    let raw = ((hi - lo) / 4.0).max(1e-9);
    let p = 10f64.powf(raw.log10().floor());
    let step = [1.0, 2.0, 5.0, 10.0].into_iter().map(|m| m * p).find(|s| *s >= raw).unwrap_or(10.0 * p);
    let mut v = (lo / step).ceil() * step;
    let mut out = Vec::new();
    while v <= hi + 1e-9 {
        out.push(v);
        v += step;
    }
    out
}

fn hex(c: Color) -> String {
    let [r, g, b, _] = c.into_rgba8();
    format!("#{r:02x}{g:02x}{b:02x}")
}

pub fn scatter<'a, M: 'a>(sc: &Scatter, players: &[Row<'a>], tiers: &[TierRow<'a>]) -> Element<'a, M> {
    // The plot's height, and its margins inside the widget, in pixels; it is as wide as the card.
    const H: f32 = 320.0;
    const LEFT: f32 = 48.0;
    const RIGHT: f32 = 24.0;
    const TOP: f32 = 26.0; // the y axis's name above it
    const BOTTOM: f32 = 44.0; // the x axis's numbers, then its name
    // All the plot's text is the same (the legend text wasn't consistent and some was hard to
    // read): Inter at 12 px, muted; the players' names in the text color.
    const SIZE: f32 = 12.0;

    #[derive(Clone)]
    struct Dot {
        x: f64,
        y: f64,
        color: Color,
        name: String,
        ring: bool,
        few: bool,
        tip: String,
    }
    let mut dots: Vec<Dot> = Vec::new();
    for p in players {
        let Some(f) = p.counts.filter(|f| f.rounds > 0) else { continue };
        if let (Some(x), Some(y)) = ((sc.x)(f), (sc.y)(f)) {
            let tip = format!("{}: {} {}, {} {}\n{} rounds", p.name, (sc.x_show)(x), sc.x_label, (sc.y_show)(y), sc.y_label, f.rounds);
            dots.push(Dot { x, y, color: p.color, name: p.name.to_string(), ring: false, few: false, tip });
        }
    }
    for t in tiers {
        let Some(f) = t.tier.fundamentals.as_ref().filter(|f| f.rounds > 0) else { continue };
        if let (Some(x), Some(y)) = ((sc.x)(f), (sc.y)(f)) {
            let few = f.rounds < FEW_TIER_ROUNDS;
            let tip = format!(
                "Premier {}: {} {}, {} {}\n{} players, {} rounds{}",
                TIER_NAMES[t.index],
                (sc.x_show)(x),
                sc.x_label,
                (sc.y_show)(y),
                sc.y_label,
                t.tier.players,
                f.rounds,
                if few { " (few: rough)" } else { "" }
            );
            dots.push(Dot { x, y, color: tier_color(t.index), name: TIER_NAMES[t.index].to_string(), ring: true, few, tip });
        }
    }

    let mut title = row![text(sc.title).size(14)].spacing(6).align_y(Alignment::Center);
    if let Some(t) = sc.tip {
        title = title.push(style::info(t));
    }
    title = title.push(space::horizontal()).push(text(sc.hint).size(12).color(style::MUTED));
    if dots.is_empty() {
        let c = column![title, text("Not enough rounds yet.").size(13).color(style::MUTED)].spacing(8);
        return container(c).padding([12, 14]).width(Length::Fill).style(style::card).into();
    }

    // The axes' ranges: the dots with a margin, on round numbers.
    let range = |vals: Vec<f64>| {
        let (lo, hi) = vals.iter().fold((f64::MAX, f64::MIN), |(a, b), &v| (a.min(v), b.max(v)));
        let pad = ((hi - lo) * 0.15).max(hi.abs() * 0.05).max(0.5);
        let (lo, hi) = ((lo - pad).max(0.0), hi + pad);
        let t = ticks(lo, hi);
        let step = if t.len() > 1 { t[1] - t[0] } else { 1.0 };
        ((lo / step).floor() * step, (hi / step).ceil() * step)
    };
    let (x0, x1) = range(dots.iter().map(|d| d.x).collect());
    let (y0, y1) = range(dots.iter().map(|d| d.y).collect());
    let sc = *sc;

    let plot = iced::widget::responsive(move |size: iced::Size| -> Element<'a, M> {
        let w = size.width.max(LEFT + RIGHT + 100.0);
        let (pw, ph) = (w - LEFT - RIGHT, H - TOP - BOTTOM);
        let px = |x: f64| LEFT + pw * ((x - x0) / (x1 - x0)) as f32;
        let py = |y: f64| TOP + ph * (1.0 - ((y - y0) / (y1 - y0)) as f32);

        // Shapes: grid, axes, dots (tiers under players).
        let line = hex(style::LINE);
        let mut svg = format!(r#"<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{H}" viewBox="0 0 {w} {H}">"#);
        let (xt, yt) = (ticks(x0, x1), ticks(y0, y1));
        for &x in &xt {
            svg += &format!(r#"<line x1="{0:.1}" y1="{TOP}" x2="{0:.1}" y2="{1:.1}" stroke="{line}" stroke-opacity="0.5"/>"#, px(x), TOP + ph);
        }
        for &y in &yt {
            svg += &format!(r#"<line x1="{LEFT}" y1="{0:.1}" x2="{1:.1}" y2="{0:.1}" stroke="{line}" stroke-opacity="0.5"/>"#, py(y), LEFT + pw);
        }
        svg += &format!(r#"<polyline points="{LEFT},{TOP} {LEFT},{0} {1},{0}" fill="none" stroke="{line}" stroke-width="1.5"/>"#, TOP + ph, LEFT + pw);
        for d in dots.iter().filter(|d| d.ring).chain(dots.iter().filter(|d| !d.ring)) {
            let c = hex(d.color);
            let (x, y) = (px(d.x), py(d.y));
            if d.ring {
                let dash = if d.few { r#" stroke-dasharray="3 2""# } else { "" };
                svg += &format!(r#"<circle cx="{x:.1}" cy="{y:.1}" r="7" fill="{c}" fill-opacity="0.15" stroke="{c}" stroke-width="2"{dash}/>"#);
            } else {
                svg += &format!(r##"<circle cx="{x:.1}" cy="{y:.1}" r="6.5" fill="{c}" stroke="#14191f" stroke-width="1.5"/>"##);
            }
        }
        svg += "</svg>";
        let shapes = iced::widget::svg(iced::widget::svg::Handle::from_memory(svg.into_bytes())).width(w).height(H);

        // Widgets at a point: a layer of the plot's size with the widget padded there.
        let place = |x: f32, y: f32, e: Element<'a, M>| -> Element<'a, M> {
            container(e).padding(iced::Padding { left: x.max(0.0), top: y.max(0.0), right: 0.0, bottom: 0.0 }).width(w).height(H).into()
        };
        let mut layers = stack![shapes].width(w).height(H);
        let label = |v: f64, step: f64, pct: bool| {
            // As many decimals as the step needs: 15, 20 rather than 15.0, 20.0.
            let s = if step >= 0.999 { format!("{v:.0}") } else { format!("{v:.1}") };
            if pct { format!("{s}%") } else { s }
        };
        let step = |t: &[f64]| if t.len() > 1 { t[1] - t[0] } else { 1.0 };
        let (xs, ys) = (step(&xt), step(&yt));
        let pct_x = (sc.x_show)(50.0).ends_with('%');
        let pct_y = (sc.y_show)(50.0).ends_with('%');
        for &x in &xt {
            let t = text(label(x, xs, pct_x)).size(SIZE).color(style::MUTED).width(50).align_x(Alignment::Center);
            layers = layers.push(place(px(x) - 25.0, TOP + ph + 6.0, t.into()));
        }
        // The axes' names, level, with arrows: the x axis's at its right end under the numbers,
        // the y axis's above its top. Turned text needed SVG text, which didn't always draw and
        // used another font.
        let x_name = container(text(format!("{} →", sc.x_label)).size(SIZE).color(style::MUTED)).width(pw).align_x(Alignment::End);
        layers = layers.push(place(LEFT, TOP + ph + 24.0, x_name.into()));
        layers = layers.push(place(4.0, 2.0, text(format!("↑ {}", sc.y_label)).size(SIZE).color(style::MUTED).into()));
        for &y in &yt {
            let t = text(label(y, ys, pct_y)).size(SIZE).color(style::MUTED).width(LEFT - 8.0).align_x(Alignment::End);
            layers = layers.push(place(0.0, py(y) - 8.0, t.into()));
        }

        // Names: on the first side of the dot (right, left, above, below) where they don't cover
        // another name or dot, players first; the right if none is free.
        type Rect = (f32, f32, f32, f32);
        let hits = |a: Rect, b: Rect| a.0 < b.2 && b.0 < a.2 && a.1 < b.3 && b.1 < a.3;
        let mut taken: Vec<Rect> = dots.iter().map(|d| (px(d.x) - 8.0, py(d.y) - 8.0, px(d.x) + 8.0, py(d.y) + 8.0)).collect();
        for d in dots.iter().filter(|d| !d.ring).chain(dots.iter().filter(|d| d.ring)) {
            let (x, y) = (px(d.x), py(d.y));
            let tw = 7.0 * d.name.chars().count() as f32 + 2.0;
            let own = (x - 8.0, y - 8.0, x + 8.0, y + 8.0);
            let spots = [(x + 10.0, y - 8.0), (x - 10.0 - tw, y - 8.0), (x - tw / 2.0, y - 26.0), (x - tw / 2.0, y + 10.0)];
            let fits = |&(lx, ly): &(f32, f32)| {
                let r = (lx, ly, lx + tw, ly + 16.0);
                lx >= 0.0 && lx + tw <= w && ly >= 0.0 && ly + 16.0 <= H && !taken.iter().any(|t| *t != own && hits(*t, r))
            };
            let (lx, ly) = spots.iter().copied().find(|s| fits(s)).unwrap_or(spots[0]);
            taken.push((lx, ly, lx + tw, ly + 16.0));
            // Tiers' names muted: their ring has the tier's color, and some are hard to read as text.
            let name = text(d.name.clone()).size(SIZE).color(if d.ring { style::MUTED } else { style::TEXT }).wrapping(iced::widget::text::Wrapping::None);
            layers = layers.push(place(lx, ly, name.into()));
        }
        for d in &dots {
            let (x, y) = (px(d.x), py(d.y));
            // An invisible target over the dot for its tooltip.
            let hit = container(space::horizontal()).width(16).height(16);
            let hit = tooltip(hit, container(text(d.tip.clone()).size(13)).padding(8).style(style::menu), tooltip::Position::Top);
            layers = layers.push(place(x - 8.0, y - 8.0, hit.into()));
        }
        layers.into()
    });
    let body = container(plot).width(Length::Fill).height(H);
    let c = column![title, body].spacing(8);
    container(c).padding([12, 14]).width(Length::Fill).style(style::card).into()
}

#[cfg(test)]
mod tests {
    #[test]
    fn a_side_card_scale_never_exaggerates() {
        assert_eq!(super::side_scale(&[], 1.0), (0.0, 1.0));
        let (lo, hi) = super::side_scale(&[1.0, 1.02], 0.6);
        assert!((hi - lo - 0.6).abs() < 1e-9 && lo < 1.0 && hi > 1.02);
        let (lo, hi) = super::side_scale(&[40.0, 90.0], 20.0);
        assert!(lo < 40.0 && hi > 90.0 && hi - lo < 70.0);
    }
}
