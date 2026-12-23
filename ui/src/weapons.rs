//! The profile's Weapons tab: one row per gun, how the player does with it against the
//! library's players with the same gun, the enemy's buy taken into account. Each stat shows the
//! player's value with the average player's under it; "Vs full buys" shows only rounds against an enemy
//! full buy, the real test.

use iced::widget::{button, column, container, row, text, tooltip};
use iced::{Alignment, Color, Element, Length};

use crate::format;
use crate::rpc::pb;
use crate::icons::Icon;
use crate::style;

/// Guns with fewer rounds get no rating: too few to tell.
const MIN_ROUNDS: i32 = 20;

/// The gun column: icon and name, fixed so names never wrap ("Desert Eagle", "R8 Revolver").
const GUN_W: f32 = 200.0;

/// A value this far from what's expected is colored (5%).
const CLEAR: f64 = 0.05;

pub const TIP: &str = "The average is everyone in your library with the same gun, against the same kind of enemy buys: farming ecos doesn't look better than it is. A round counts for a gun when the player had it after the buy period, fired it or died holding it; a pistol next to a primary gun only when fired or held at death.";

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Column {
    Gun,
    Rounds,
    Rating,
    Kpr,
    Adr,
    Accuracy,
    Hs,
    OpeningKills,
    OpeningDeaths,
    Deaths,
    Stopping,
    Swing,
}

#[derive(Debug, Clone)]
pub enum Msg {
    FullBuys(bool),
    Sort(Column),
}

/// What the tab is showing, for back and forward: full buys only, and the order.
pub type View = (bool, (Column, bool));

pub struct Weapons {
    pub data: Option<pb::GetWeaponStatsResponse>,
    /// Against enemy full buys only.
    full: bool,
    /// Column and descending.
    sort: (Column, bool),
}

impl Default for Weapons {
    fn default() -> Self {
        Weapons { data: None, full: false, sort: (Column::Rounds, true) }
    }
}

/// What a column shows for a gun in the current mode: the player's value and the average player's
/// ("expected" in the API: against this player's own mix of enemy buys).
struct Cell {
    value: Option<f64>,
    expected: Option<f64>,
}

impl Column {
    /// The column's name in full, and what it counts.
    fn meaning(self) -> (&'static str, &'static str) {
        match self {
            Column::Gun => ("Gun", ""),
            Column::Rounds => ("Rounds", "Rounds with the gun."),
            Column::Rating => ("Vs average", "Damage per round with the gun, compared with the average player's: +20% is 20% more damage."),
            Column::Kpr => ("Kills per round", "Kills with the gun, per round with it."),
            Column::Adr => ("Damage per round", "Damage with the gun, per round with it."),
            Column::Accuracy => ("Accuracy", "Shots that hit an enemy. A shotgun blast counts once."),
            Column::Hs => ("Headshots", "Kills with the gun that were headshots."),
            Column::OpeningKills => ("Opening kills per round", "The round's first kill, made with the gun."),
            Column::OpeningDeaths => ("Opening deaths per round", "The round's first death, with the gun in hand. Fewer is better."),
            Column::Deaths => ("Deaths per round", "Deaths with the gun in hand. Fewer is better."),
            Column::Stopping => ("Stopping", "First shots at an enemy in view fired slow enough to be accurate."),
            Column::Swing => ("Swing", style::SWING_TIP),
        }
    }

    /// Shown in percent: its differences are in points.
    fn in_points(self) -> bool {
        matches!(self, Column::Accuracy | Column::Hs | Column::Stopping | Column::Swing)
    }
}

/// How far from the average, relative to it; None when there's nothing to compare.
fn off(value: Option<f64>, average: Option<f64>) -> Option<f64> {
    match (value, average) {
        (Some(v), Some(e)) if e != 0.0 => Some((v - e) / e.abs()),
        _ => None,
    }
}

/// A difference from the average in words: "28% above average", "4 points below average".
fn compared(c: Column, value: Option<f64>, average: Option<f64>) -> Option<String> {
    let d = off(value, average)?;
    if d.abs() < CLEAR {
        return Some("About average".into());
    }
    let side = if d > 0.0 { "above" } else { "below" };
    if c.in_points() {
        let points = format!("{:.1}", (value? - average?).abs());
        let points = points.trim_end_matches(".0");
        return Some(format!("{points} {} {side} average", if points == "1" { "point" } else { "points" }));
    }
    Some(format!("{:.0}% {side} average", d.abs() * 100.0))
}

impl Weapons {
    pub fn seen(&self) -> View {
        (self.full, self.sort)
    }

    pub fn restore(&mut self, v: View) {
        (self.full, self.sort) = v;
    }

    pub fn update(&mut self, msg: Msg) {
        match msg {
            Msg::FullBuys(full) => self.full = full,
            // Same column again flips the order; a new one starts with the biggest first (A–Z for
            // guns).
            Msg::Sort(c) => self.sort = if self.sort.0 == c { (c, !self.sort.1) } else { (c, c != Column::Gun) },
        }
    }

    fn rounds(&self, w: &pb::WeaponStats) -> i32 {
        if self.full { w.full_buy_rounds } else { w.rounds }
    }

    fn rate(&self, r: &Option<pb::WeaponRate>) -> Cell {
        let r = r.clone().unwrap_or_default();
        if self.full { Cell { value: r.full_buy, expected: r.full_buy_expected } } else { Cell { value: r.value, expected: r.expected } }
    }

    /// The headline: damage per round against expected, in percent; None on too few rounds.
    fn rating(&self, w: &pb::WeaponStats) -> Option<f64> {
        if self.rounds(w) < MIN_ROUNDS {
            return None;
        }
        let c = self.rate(&w.damage_per_round);
        match (c.value, c.expected) {
            (Some(v), Some(e)) if e > 0.0 => Some((v / e - 1.0) * 100.0),
            _ => None,
        }
    }

    fn cell(&self, w: &pb::WeaponStats, c: Column) -> Cell {
        match c {
            Column::Kpr => self.rate(&w.kills_per_round),
            Column::Adr => self.rate(&w.damage_per_round),
            Column::Accuracy => self.rate(&w.accuracy_pct),
            Column::Hs => self.rate(&w.headshot_pct),
            Column::OpeningKills => self.rate(&w.opening_kills_per_round),
            Column::OpeningDeaths => self.rate(&w.opening_deaths_per_round),
            Column::Deaths => self.rate(&w.deaths_per_round),
            Column::Stopping => self.rate(&w.stopping_pct),
            Column::Swing => self.rate(&w.swing_pct),
            Column::Gun | Column::Rounds | Column::Rating => Cell { value: None, expected: None },
        }
    }

    /// `who`: whose numbers these are, "you" or a name.
    pub fn view<'a>(&'a self, who: &'a str) -> Element<'a, Msg> {
        let Some(data) = &self.data else { return text("Loading weapons…").color(style::MUTED).into() };
        let mut guns: Vec<&pb::WeaponStats> = data.weapons.iter().filter(|w| self.rounds(w) > 0).collect();
        let key = |w: &pb::WeaponStats| -> i64 {
            let scaled = |v: Option<f64>| v.map(|v| (v * 1000.0) as i64).unwrap_or(i64::MIN);
            match self.sort.0 {
                Column::Gun => 0,
                Column::Rounds => self.rounds(w) as i64,
                Column::Rating => scaled(self.rating(w)),
                c => scaled(self.cell(w, c).value),
            }
        };
        guns.sort_by(|a, b| {
            let o = key(a).cmp(&key(b)).then_with(|| format::weapon(&b.weapon).cmp(&format::weapon(&a.weapon)));
            if self.sort.1 { o.reverse() } else { o }
        });

        let mode = |label: &'static str, full: bool| {
            button(text(label).size(13)).on_press(Msg::FullBuys(full)).padding([4, 12]).style(style::toggle(self.full == full))
        };
        // What the two numbers of a cell are, said once and always on screen.
        let small = |t: &'a str, c: Color| text(t).size(13).color(c).wrapping(text::Wrapping::None);
        // As in the first row's kills per round, at the cells' sizes.
        let example = guns.first().map(|w| self.cell(w, Column::Kpr)).filter(|c| c.value.is_some() && c.expected.is_some());
        let (value, average) = example.map_or(("Large".into(), "small".into()), |c| (format::ratio(c.value), format::ratio(c.expected)));
        let legend = row![
            row![text(value).color(style::TEXT), small(who, style::SOFT)].spacing(6).align_y(Alignment::Center),
            row![text(average).size(12).color(style::MUTED), small("average player with the same gun", style::SOFT)].spacing(6).align_y(Alignment::Center),
            row![small("better", style::WIN_GREEN), small("worse", style::LOSS_RED), style::info(TIP)].spacing(6).align_y(Alignment::Center),
        ]
        .spacing(18)
        .align_y(Alignment::Center);
        let top = row![row![mode("All rounds", false), mode("Vs full buys", true)].spacing(6), legend].spacing(16).align_y(Alignment::Center);

        let head = |label: &'static str, c: Column, w: Length| -> Element<'a, Msg> {
            let sorted = (self.sort.0 == c).then_some(if self.sort.1 { Icon::Down } else { Icon::Up });
            let b = button(crate::icons::head(label, sorted)).on_press(Msg::Sort(c)).padding(0).style(style::link);
            let (name, what) = c.meaning();
            if what.is_empty() {
                return container(b).width(w).into();
            }
            let tip = column![text(name).size(14).color(style::TEXT), text(what).size(13).color(style::SOFT)].spacing(3);
            container(tooltip(b, container(tip).max_width(320).padding([8, 10]).style(style::menu), tooltip::Position::Top)).width(w).into()
        };
        let p = Length::FillPortion;
        let header = row![
            head("Gun", Column::Gun, Length::Fixed(GUN_W)),
            head("Rounds", Column::Rounds, Length::Fixed(68.0)),
            head("Vs average", Column::Rating, p(2)),
            head("K/R", Column::Kpr, p(2)),
            head("ADR", Column::Adr, p(2)),
            head("Accuracy", Column::Accuracy, p(2)),
            head("HS", Column::Hs, p(2)),
            head("Opening K", Column::OpeningKills, p(2)),
            head("Opening D", Column::OpeningDeaths, p(2)),
            head("Deaths", Column::Deaths, p(2)),
            head("Stopping", Column::Stopping, p(2)),
            head("Swing", Column::Swing, p(2)),
        ]
        .spacing(8)
        // The rows' padding, and the scrollbar's room.
        .padding(iced::Padding { left: 12.0, right: 24.0, ..Default::default() })
        .align_y(Alignment::End);

        let mut rows = column![].spacing(4);
        for w in &guns {
            rows = rows.push(self.gun_row(w, who));
        }
        // Development only: the first gun's hovers above the list (TFPARSER_UI_WEAPON_TIP=1), for
        // screenshots.
        if cfg!(debug_assertions) && std::env::var_os("TFPARSER_UI_WEAPON_TIP").is_some() {
            if let Some(w) = guns.first() {
                let tips = row![
                    self.tip(w, Column::Kpr, format::ratio, style::WIN_GREEN, who),
                    self.tip(w, Column::Stopping, format::pct, style::LOSS_RED, who),
                    self.tip(w, Column::Deaths, format::ratio, style::TEXT, who),
                ]
                .spacing(12);
                rows = column![tips, rows].spacing(8);
            }
        }
        let mut foot = column![].spacing(4);
        if guns.is_empty() {
            let why = if self.full { "No rounds against a full buy in these matches." } else { "No guns in these matches." };
            foot = foot.push(text(why).color(style::MUTED));
        }
        if data.matches_left_out > 0 {
            let n = data.matches_left_out;
            let matches = if n == 1 { "1 match isn't".to_string() } else { format!("{n} matches aren't") };
            foot = foot.push(text(format!("{matches} counted yet: weapon stats need the newest parse, and TopFrag Stats reparses older demos in the background.")).size(12).color(style::T_GOLD));
        }
        let body = iced::widget::scrollable(column![rows, foot].spacing(12).padding(iced::Padding { right: 12.0, ..Default::default() })).direction(style::thin()).style(style::scroll).height(Length::Fill);
        column![top, header, body].spacing(8).height(Length::Fill).into()
    }

    /// A cell in words, on hover.
    fn tip<'a>(&self, w: &pb::WeaponStats, c: Column, fmt: fn(Option<f64>) -> String, color: Color, who: &str) -> Element<'a, Msg> {
        let Cell { value, expected } = self.cell(w, c);
        let mut owner = who.to_string();
        if owner == "you" {
            owner = "You".into();
        }
        let said = |who: String, v: String, c: Color| row![text(who).size(13).color(style::SOFT).width(Length::Fill), text(v).size(14).color(c)].spacing(16);
        let mut tip = column![
            text(format!("{}: {}", format::weapon(&w.weapon), c.meaning().0.to_lowercase())).size(14).color(style::TEXT),
            said(owner, fmt(value), color),
        ]
        .spacing(4);
        if expected.is_some() {
            tip = tip.push(said("Average player".into(), fmt(expected), style::TEXT));
        }
        if self.rounds(w) < MIN_ROUNDS {
            tip = tip.push(text("Few rounds: too early to compare").size(13).color(style::MUTED));
        } else if let Some(t) = compared(c, value, expected) {
            tip = tip.push(text(t).size(13).color(color));
        }
        container(tip.width(230)).padding([8, 10]).style(style::menu).into()
    }

    fn gun_row<'a>(&self, w: &'a pb::WeaponStats, who: &str) -> Element<'a, Msg> {
        let rounds = self.rounds(w);
        let few = rounds < MIN_ROUNDS;
        let rating: Element<'a, Msg> = match self.rating(w) {
            Some(r) => {
                let color = if r >= CLEAR * 100.0 {
                    style::WIN_GREEN
                } else if r <= -CLEAR * 100.0 {
                    style::LOSS_RED
                } else {
                    style::TEXT
                };
                text(format!("{r:+.0}%")).size(18).font(style::BARLOW).color(color).into()
            }
            None if few => tooltip(
                text("few rounds").size(12).color(style::MUTED),
                container(text(format!("Comparing needs {MIN_ROUNDS} rounds with the gun.")).size(12)).padding(8).style(style::menu),
                tooltip::Position::Top,
            )
            .into(),
            None => text("–").color(style::MUTED).into(),
        };
        // higher: whether a higher value is better (deaths aren't).
        let stat = |c: Column, fmt: fn(Option<f64>) -> String, higher: bool| -> Element<'a, Msg> {
            let Cell { value, expected } = self.cell(w, c);
            let good = off(value, expected).map(|d| if higher { d } else { -d });
            let color = match good {
                Some(d) if !few && d >= CLEAR => style::WIN_GREEN,
                Some(d) if !few && d <= -CLEAR => style::LOSS_RED,
                _ => style::TEXT,
            };
            let line = |t: String| text(t).wrapping(text::Wrapping::None);
            let average = if expected.is_some() { fmt(expected) } else { String::new() };
            let numbers = column![line(fmt(value)).color(color), line(average).size(12).color(style::MUTED)];
            if value.is_none() {
                return container(numbers).width(Length::FillPortion(2)).into();
            }
            let tip = self.tip(w, c, fmt, color, who);
            container(tooltip(numbers, tip, tooltip::Position::Top)).width(Length::FillPortion(2)).into()
        };
        let pct = |v: Option<f64>| format::pct(v);
        let row = row![
            row![
                crate::weaponicons::view(&w.weapon, 56.0, 20.0, if few { style::MUTED } else { style::TEXT }),
                column![text(format::weapon(&w.weapon)).wrapping(text::Wrapping::None), text(format!("{} kills", w.kills)).size(11).color(style::MUTED)],
            ]
            .spacing(10)
            .align_y(Alignment::Center)
            .width(GUN_W),
            text(rounds.to_string()).width(Length::Fixed(68.0)),
            container(rating).width(Length::FillPortion(2)),
            stat(Column::Kpr, format::ratio, true),
            stat(Column::Adr, format::whole, true),
            stat(Column::Accuracy, pct, true),
            stat(Column::Hs, pct, true),
            stat(Column::OpeningKills, format::ratio, true),
            stat(Column::OpeningDeaths, format::ratio, false),
            stat(Column::Deaths, format::ratio, false),
            stat(Column::Stopping, pct, true),
            stat(Column::Swing, format::swing, true),
        ]
        .spacing(8)
        .align_y(Alignment::Center);
        let text_color: Color = if few { style::MUTED } else { style::TEXT };
        container(row)
            .padding([6, 12])
            .width(Length::Fill)
            .style(move |_| container::Style {
                background: Some(style::SURFACE.into()),
                text_color: Some(text_color),
                border: iced::Border { radius: style::RADIUS.into(), ..Default::default() },
                ..container::Style::default()
            })
            .into()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn differences_in_words() {
        let say = |c, v, a| compared(c, Some(v), Some(a)).unwrap();
        assert_eq!(say(Column::Kpr, 0.92, 0.72), "28% above average");
        assert_eq!(say(Column::Deaths, 0.56, 0.60), "7% below average");
        assert_eq!(say(Column::Adr, 60.0, 58.0), "About average");
        assert_eq!(say(Column::Accuracy, 19.0, 15.0), "4 points above average");
        assert_eq!(say(Column::Swing, -0.5, 0.5), "1 point below average");
        assert_eq!(compared(Column::Kpr, Some(0.5), None), None);
    }
}
