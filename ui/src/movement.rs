//! The round movement chart (parser 7): a player's speed through the round, with a dot at each of
//! their guns' first shots (the recoil fully reset: a spray's first bullet, or a tap). Green when it
//! was accurate, red when fired moving or in the air; hollow without an enemy in view.
//!
//! The shapes are an SVG and the labels a canvas on top, as in the side panel's map chart: canvas
//! shapes left copies of themselves behind on iced 0.14's GPU renderer when the layout moved. Each
//! dot's tooltip hangs on an invisible widget placed over it, as the map chart's icons: iced draws
//! tooltips above everything, where a card in the stack would sit under the SVG.

use iced::mouse;
use iced::widget::canvas::{self, Frame, Geometry};
use iced::widget::{button, column, container, row, space, text};
use iced::{Alignment, Color, Element, Length, Point, Rectangle, Renderer, Size, Theme};

use crate::format;
use crate::rpc::pb;
use crate::style;

/// What the chart shows while its data loads.
#[derive(Debug, Clone)]
pub enum State {
    Loading,
    Loaded(pb::GetRoundMovementResponse),
    Failed(String),
}

const HEIGHT: f32 = 220.0;
const LEFT: f32 = 34.0;
const RIGHT: f32 = 12.0;
const TOP: f32 = 18.0;
const BOTTOM: f32 = 22.0;
/// The speed axis' top, units per second: a knife runs at 250.
const TOP_SPEED: f32 = 260.0;
/// Movement inaccuracy starts at 34% of the weapon's max speed (the game's rule, as for
/// counter-strafing).
const ACCURATE_BELOW: f32 = 0.34;
const DOT: f32 = 4.5;
/// The invisible spot over each dot that shows its tooltip.
const HOVER: f32 = 14.0;
const UNKNOWN: u8 = 255;

pub const MOVEMENT_TIP: &str = "The player's speed through the round, with a dot at each first shot: a spray's first bullet or a tap, fired once the gun's recoil had fully recovered. Green: accurate, slower than 34% of the weapon's max speed, where moving starts to cost accuracy. Red: fired moving or in the air. Hollow: no enemy in view (a prefire or a spray at a sound). Every gun counts here, unlike counter-strafing's rifles only.";

#[derive(Debug, Clone, Copy, PartialEq)]
enum Kind {
    Accurate,
    Moving,
    Air,
}

impl Kind {
    fn color(self) -> Color {
        match self {
            Kind::Accurate => style::WIN_GREEN,
            Kind::Moving | Kind::Air => style::LOSS_RED,
        }
    }
}

#[derive(Debug, Clone)]
struct Dot {
    t: f32,
    speed: f32,
    kind: Kind,
    in_view: bool,
    shot: pb::FirstShot,
}

/// A mark on the time axis: the player's kill, or their death.
#[derive(Debug, Clone)]
struct Mark {
    t: f32,
    died: bool,
}

/// One player's chart, laid out for a width.
struct Chart {
    width: f32,
    /// The time axis, seconds in the round.
    t0: f32,
    t1: f32,
    /// Speeds: (start, rate, samples).
    trace: Option<(f32, f32, Vec<u8>)>,
    dots: Vec<Dot>,
    marks: Vec<Mark>,
    /// The accurate zone of the weapon fired most: its top speed and the weapon.
    band: Option<(f32, String)>,
}

fn seconds(d: &Option<prost_types::Duration>) -> f32 {
    d.as_ref().map(|d| d.seconds as f32 + d.nanos as f32 / 1e9).unwrap_or(0.0)
}

fn clock(t: f32) -> String {
    let t = t.max(0.0) as i64;
    format!("{}:{:02}", t / 60, t % 60)
}

fn dot(s: &pb::FirstShot) -> Option<Dot> {
    let speed = s.speed?;
    let kind = if !s.on_ground {
        Kind::Air
    } else if speed < s.max_speed * ACCURATE_BELOW {
        Kind::Accurate
    } else {
        Kind::Moving
    };
    Some(Dot { t: seconds(&s.time_in_round), speed, kind, in_view: s.enemy_in_view, shot: s.clone() })
}

/// The player whose chart shows: the one picked, else the viewing player if they played the round,
/// else the first listed.
pub fn player_for(round: &pb::GetRoundResponse, picked: Option<u64>, me: u64) -> u64 {
    let ids: Vec<u64> = players(round).iter().map(|p| p.steam_id).collect();
    picked.filter(|p| ids.contains(p)).or_else(|| ids.iter().copied().find(|&p| p == me)).or_else(|| ids.first().copied()).unwrap_or(0)
}

/// The round's players, CTs first, as in the round's table.
fn players(round: &pb::GetRoundResponse) -> Vec<&pb::RoundPlayer> {
    let mut ps: Vec<&pb::RoundPlayer> = round.players.iter().filter(|p| p.steam_id != 0).collect();
    ps.sort_by_key(|p| (p.side() != pb::Side::Ct, std::cmp::Reverse(p.kills)));
    ps
}

fn name(p: &pb::RoundPlayer) -> String {
    p.name.as_ref().map(crate::format::player).unwrap_or_else(|| p.steam_id.to_string())
}

fn side_color(side: pb::Side) -> Color {
    match side {
        pb::Side::Ct => style::CT_BRIGHT,
        pb::Side::T => style::T_BRIGHT,
        _ => style::TEXT,
    }
}

/// The movement card under a round's detail.
pub fn view<'a, M: Clone + 'static>(
    state: &'a State,
    round: &'a pb::GetRoundResponse,
    player: u64,
    on_pick: fn(u64) -> M,
) -> Element<'a, M> {
    let legend = |c: Color, hollow: bool, label: &'static str| {
        row![text(if hollow { "○" } else { "●" }).size(13).color(c), text(label).size(12).color(style::MUTED)].spacing(4).align_y(Alignment::Center)
    };
    let title = row![
        text("Movement").font(style::BARLOW).size(18),
        style::info(MOVEMENT_TIP),
        space::horizontal(),
        legend(style::WIN_GREEN, false, "accurate"),
        legend(style::LOSS_RED, false, "moving or in the air"),
        legend(style::MUTED, true, "no enemy in view"),
    ]
    .spacing(10)
    .align_y(Alignment::Center);

    let picker = row(players(round).into_iter().map(|p| {
        let selected = p.steam_id == player;
        button(text(name(p)).size(13).color(side_color(p.side())))
            .padding([3, 9])
            .style(style::toggle(selected))
            .on_press(on_pick(p.steam_id))
            .into()
    }))
    .spacing(6)
    .wrap();

    let mut c = column![title, picker].spacing(10);
    match state {
        // As tall as the chart and its two lines, so the page doesn't move when it comes in.
        State::Loading => {
            let note = text("Reading the demo for everyone's speed… This takes a few seconds, the first time only.").size(13).color(style::MUTED);
            c = c.push(container(note).center_x(Length::Fill).center_y(HEIGHT + 44.0));
        }
        State::Failed(e) => c = c.push(text(format!("Couldn't load the movement: {e}")).size(13).color(style::LOSS_RED)),
        State::Loaded(m) => {
            if !m.shots_recorded {
                c = c.push(text("This demo was parsed before first shots were recorded. It's parsed again in the background; the chart shows then.").size(13).color(style::MUTED));
                return card(c);
            }
            use pb::get_round_movement_response::Speeds;
            let note = match m.speeds() {
                Speeds::Ready => None,
                Speeds::NoFile => Some("The demo file isn't on this PC any more, so the speed line can't be read: first shots only.".to_string()),
                Speeds::NeedsReparse => Some("The speed line shows once this demo is parsed again (in the background).".to_string()),
                Speeds::Failed => Some(format!("Couldn't read the speed line from the demo: {}", m.speeds_error)),
                Speeds::Unspecified => None,
            };
            if let Some(n) = note {
                c = c.push(text(n).size(13).color(style::MUTED));
            }
            let Some(pm) = m.players.iter().find(|p| p.steam_id == player) else {
                return card(c.push(text("No movement recorded for this player.").size(13).color(style::MUTED)));
            };
            let dots: Vec<Dot> = pm.shots.iter().filter_map(dot).collect();
            let band = band(&dots);
            c = c.push(chart(m, pm, round, player, dots.clone(), band.clone()));
            c = c.push(summary(&dots, band.as_ref()));
        }
    }
    card(c)
}

fn card<'a, M: 'a>(c: iced::widget::Column<'a, M>) -> Element<'a, M> {
    container(c).padding([10, 14]).width(Length::Fill).style(style::card).into()
}

/// The accurate zone of the weapon fired most: its top speed, and the weapon.
fn band(dots: &[Dot]) -> Option<(f32, String)> {
    let mut counts: Vec<(&str, f32, usize)> = Vec::new();
    for d in dots {
        match counts.iter_mut().find(|(w, max, _)| *w == d.shot.weapon && *max == d.shot.max_speed) {
            Some(c) => c.2 += 1,
            None => counts.push((&d.shot.weapon, d.shot.max_speed, 1)),
        }
    }
    counts.iter().max_by_key(|c| c.2).map(|(w, max, _)| (max * ACCURATE_BELOW, format::weapon(w)))
}

/// "7 first shots: 5 accurate, 1 moving, 1 in the air", and what the green band is.
fn summary<'a, M: 'a>(dots: &[Dot], band: Option<&(f32, String)>) -> Element<'a, M> {
    if dots.is_empty() {
        return text("No first shots with a gun in this round.").size(13).color(style::MUTED).into();
    }
    let n = |k: Kind| dots.iter().filter(|d| d.kind == k).count();
    let in_view: Vec<&Dot> = dots.iter().filter(|d| d.in_view).collect();
    let accurate_in_view = in_view.iter().filter(|d| d.kind == Kind::Accurate).count();
    let shots = if dots.len() == 1 { "1 first shot".to_string() } else { format!("{} first shots", dots.len()) };
    let mut s = format!("{shots}: {} accurate, {} moving, {} in the air", n(Kind::Accurate), n(Kind::Moving), n(Kind::Air));
    if !in_view.is_empty() {
        s.push_str(&format!(" · with an enemy in view: {} of {} accurate", accurate_in_view, in_view.len()));
    }
    let mut c = column![text(s).size(13).color(style::MUTED)].spacing(2);
    if let Some((top, weapon)) = band {
        c = c.push(text(format!("Green band: the {weapon}'s accurate speeds, below {top:.0} u/s")).size(12).color(style::MUTED));
    }
    c.into()
}

fn chart<'a, M: Clone + 'static>(
    m: &'a pb::GetRoundMovementResponse,
    pm: &'a pb::PlayerMovement,
    round: &'a pb::GetRoundResponse,
    player: u64,
    dots: Vec<Dot>,
    band: Option<(f32, String)>,
) -> Element<'a, M> {
    let rate = pm.rate.max(1) as f32;
    let start = seconds(&pm.start);
    let trace = (!pm.speeds.is_empty()).then(|| (start, rate, pm.speeds.clone()));
    // From the end of freeze time (nobody moves before) to the player's death or the round's end.
    let mut t0 = m.freeze_time.as_ref().map(|_| seconds(&m.freeze_time)).unwrap_or(start);
    let mut t1 = seconds(&m.duration);
    if let Some((s, r, v)) = &trace {
        t1 = t1.max(s + v.len() as f32 / r);
        if m.freeze_time.is_none() {
            t0 = *s;
        }
    }
    let marks: Vec<Mark> = round
        .kills
        .iter()
        .filter_map(|k| {
            let t = seconds(&k.time_in_round);
            if k.victim_steam_id == player {
                Some(Mark { t, died: true })
            } else if k.killer_steam_id == player {
                Some(Mark { t, died: false })
            } else {
                None
            }
        })
        .collect();
    if let Some(d) = marks.iter().find(|k| k.died) {
        t1 = t1.min(d.t + 2.0);
    }
    for d in &dots {
        t0 = t0.min(d.t - 1.0);
        t1 = t1.max(d.t + 1.0);
    }
    if t1 <= t0 {
        t1 = t0 + 1.0;
    }
    iced::widget::responsive(move |size: Size| {
        Chart { width: size.width, t0, t1, trace: trace.clone(), dots: dots.clone(), marks: marks.clone(), band: band.clone() }.element()
    })
    .height(HEIGHT)
    .into()
}

fn hex(c: Color) -> String {
    let [r, g, b, _] = c.into_rgba8();
    format!("#{r:02x}{g:02x}{b:02x}")
}

impl Chart {
    fn x(&self, t: f32) -> f32 {
        LEFT + (t - self.t0) / (self.t1 - self.t0) * (self.width - LEFT - RIGHT)
    }

    fn y(&self, v: f32) -> f32 {
        TOP + (1.0 - v.min(TOP_SPEED) / TOP_SPEED) * (HEIGHT - TOP - BOTTOM)
    }

    fn element<'a, M: 'a>(self) -> Element<'a, M> {
        let w = self.width.max(LEFT + RIGHT + 10.0);
        let shapes = iced::widget::svg(iced::widget::svg::Handle::from_memory(self.svg().into_bytes())).width(w).height(HEIGHT);
        let mut layers = iced::widget::Stack::new().push(shapes);
        let tips: Vec<Element<'a, M>> = self.dots.iter().map(|d| self.tooltip(d)).collect();
        layers = layers.push(canvas::Canvas::new(self).width(w).height(HEIGHT));
        for t in tips {
            layers = layers.push(t);
        }
        layers.width(w).height(HEIGHT).into()
    }

    /// A shot's tooltip: when, which gun, how fast against its accurate speed.
    fn tooltip<'a, M: 'a>(&self, d: &Dot) -> Element<'a, M> {
        let s = &d.shot;
        let mut what = format!("{} · {}", clock(d.t), format::weapon(&s.weapon));
        if s.scoped {
            what.push_str(" (scoped)");
        }
        let how = match d.kind {
            Kind::Accurate => "accurate",
            Kind::Moving => "moving",
            Kind::Air => "in the air",
        };
        let mut speed = format!("{:.0} u/s, accurate below {:.0}: {how}", d.speed, s.max_speed * ACCURATE_BELOW);
        if s.crouched {
            speed.push_str(", crouched");
        }
        let view = if d.in_view { "enemy in view" } else { "no enemy in view" };
        let tip = container(column![text(what).size(13), text(speed).size(12).color(style::MUTED), text(view).size(12).color(style::MUTED)].spacing(2))
            .padding([4, 8])
            .style(style::menu);
        let spot = iced::widget::tooltip(container(space::horizontal()).width(HOVER).height(HOVER), tip, iced::widget::tooltip::Position::Top).gap(4);
        container(spot)
            .padding(iced::Padding { left: (self.x(d.t) - HOVER / 2.0).max(0.0), top: (self.y(d.speed) - HOVER / 2.0).max(0.0), ..Default::default() })
            .into()
    }

    fn svg(&self) -> String {
        let (w, h) = (self.width.max(LEFT + RIGHT + 10.0), HEIGHT);
        let mut out = format!(r#"<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}">"#);
        let line = hex(style::LINE);
        // The accurate zone of the weapon fired most.
        if let Some((top, _)) = &self.band {
            let (y0, y1) = (self.y(*top), self.y(0.0));
            out += &format!(
                r#"<rect x="{LEFT}" y="{y0}" width="{}" height="{}" fill="{}" fill-opacity="0.18"/>"#,
                w - LEFT - RIGHT,
                y1 - y0,
                hex(style::WIN_GREEN)
            );
            out += &format!(r#"<line x1="{LEFT}" y1="{y0}" x2="{}" y2="{y0}" stroke="{}" stroke-opacity="0.8" stroke-dasharray="4 4"/>"#, w - RIGHT, hex(style::WIN_GREEN));
        }
        for v in [0.0, 100.0, 200.0] {
            let y = self.y(v);
            out += &format!(r#"<line x1="{LEFT}" y1="{y}" x2="{}" y2="{y}" stroke="{line}" stroke-width="1"/>"#, w - RIGHT);
        }
        // Kills and the death: lines across the chart.
        for k in &self.marks {
            let x = self.x(k.t);
            let color = if k.died { hex(style::LOSS_RED) } else { hex(style::SOFT) };
            out += &format!(r#"<line x1="{x}" y1="{TOP}" x2="{x}" y2="{}" stroke="{color}" stroke-opacity="0.45" stroke-dasharray="3 3"/>"#, HEIGHT - BOTTOM);
        }
        // The speed, broken where unknown.
        if let Some((start, rate, samples)) = &self.trace {
            let mut path = String::new();
            let mut pen_down = false;
            for (i, &v) in samples.iter().enumerate() {
                let t = start + i as f32 / rate;
                if v == UNKNOWN || t < self.t0 || t > self.t1 {
                    pen_down = false;
                    continue;
                }
                path += &format!("{}{:.1},{:.1} ", if pen_down { "L" } else { "M" }, self.x(t), self.y(v as f32));
                pen_down = true;
            }
            out += &format!(r#"<path d="{path}" fill="none" stroke="{}" stroke-width="1.4" stroke-linejoin="round"/>"#, hex(style::SOFT));
        }
        for d in &self.dots {
            let (x, y) = (self.x(d.t), self.y(d.speed));
            let r = DOT;
            let color = hex(d.kind.color());
            if d.in_view {
                out += &format!(r#"<circle cx="{x}" cy="{y}" r="{r}" fill="{color}" stroke="{}" stroke-width="1"/>"#, hex(style::SURFACE));
            } else {
                out += &format!(r#"<circle cx="{x}" cy="{y}" r="{}" fill="{}" stroke="{color}" stroke-width="2"/>"#, r - 1.0, hex(style::SURFACE));
            }
        }
        out + "</svg>"
    }
}

impl<M> canvas::Program<M> for Chart {
    type State = ();

    /// The axes' labels, the accurate zone's, and the kills'.
    fn draw(&self, _: &(), renderer: &Renderer, _: &Theme, bounds: Rectangle, _: mouse::Cursor) -> Vec<Geometry> {
        let mut frame = Frame::new(renderer, bounds.size());
        let label = |frame: &mut Frame, s: String, at: Point, color: Color, align: iced::alignment::Horizontal| {
            frame.fill_text(canvas::Text {
                content: s,
                position: at,
                color,
                size: 11.0.into(),
                align_x: align.into(),
                align_y: iced::alignment::Vertical::Center,
                ..canvas::Text::default()
            });
        };
        for v in [0.0, 100.0, 200.0] {
            label(&mut frame, format!("{v:.0}"), Point::new(LEFT - 6.0, self.y(v)), style::MUTED, iced::alignment::Horizontal::Right);
        }
        label(&mut frame, "u/s".into(), Point::new(LEFT - 6.0, TOP - 8.0), style::MUTED, iced::alignment::Horizontal::Right);
        // A time label every 5 or 10 seconds, in the round's time as the kill feed shows it.
        let step = if self.t1 - self.t0 > 60.0 { 10.0 } else { 5.0 };
        let mut t = (self.t0 / step).ceil() * step;
        while t <= self.t1 {
            label(&mut frame, clock(t), Point::new(self.x(t), HEIGHT - BOTTOM / 2.0 + 2.0), style::MUTED, iced::alignment::Horizontal::Center);
            t += step;
        }
        for k in &self.marks {
            let (s, color) = if k.died { ("died", style::LOSS_RED) } else { ("kill", style::SOFT) };
            label(&mut frame, s.into(), Point::new(self.x(k.t), TOP - 8.0), color, iced::alignment::Horizontal::Center);
        }
        vec![frame.into_geometry()]
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn shot(t: i64, speed: f32, on_ground: bool, in_view: bool) -> pb::FirstShot {
        pb::FirstShot {
            time_in_round: Some(prost_types::Duration { seconds: t, nanos: 0 }),
            weapon: "ak47".into(),
            speed: Some(speed),
            max_speed: 215.0,
            on_ground,
            enemy_in_view: in_view,
            ..Default::default()
        }
    }

    #[test]
    fn dots_and_svg() {
        let shots = [shot(30, 10.0, true, true), shot(40, 150.0, true, true), shot(50, 5.0, false, false), pb::FirstShot { speed: None, ..shot(55, 0.0, true, true) }];
        let dots: Vec<Dot> = shots.iter().filter_map(dot).collect();
        assert_eq!(dots.iter().map(|d| d.kind).collect::<Vec<_>>(), [Kind::Accurate, Kind::Moving, Kind::Air], "an unknown speed has no dot");
        let band = band(&dots);
        assert_eq!(band.as_ref().map(|b| b.0.round()), Some(73.0));
        let c = Chart { width: 600.0, t0: 20.0, t1: 60.0, trace: Some((20.0, 32.0, vec![0, 100, 255, 200])), dots, marks: vec![Mark { t: 45.0, died: true }], band };
        let svg = c.svg();
        if let Ok(path) = std::env::var("TFPARSER_UI_SVG_OUT") {
            std::fs::write(path, &svg).unwrap();
        }
        assert!(svg.contains("<rect"), "the accurate band");
        assert_eq!(svg.matches("<circle").count(), 3);
        // The unknown sample breaks the line: two pieces.
        assert_eq!(svg.matches('M').count(), 2, "{svg}");
    }
}
