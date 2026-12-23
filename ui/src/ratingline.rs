//! The profile header's graph (in place of the activity calendar): the Premier
//! rating after each match of the season as a line across the space under the stats, in CS2's tier
//! colors. Without a rated match in the selection, the last matches as bars, up for a win and down
//! for a loss.

use chrono::{DateTime, Datelike, Local};
use iced::widget::{button, column, container, row, space, stack, svg, text, tooltip};
use iced::{Alignment, Background, Border, Color, Element, Length, Padding};

use crate::format;
use crate::rpc::pb;
use crate::style;

/// Less height than this (many picked players above it) and there's no graph.
const MIN_H: f32 = 90.0;
/// The plot's margins: the ratings on the left, the months under it.
const LEFT: f32 = 38.0;
const RIGHT: f32 = 8.0;
const TOP: f32 = 8.0;
const BOTTOM: f32 = 20.0;

fn hex(c: Color) -> String {
    let [r, g, b, _] = c.into_rgba8();
    format!("#{r:02x}{g:02x}{b:02x}")
}

fn local(t: Option<&prost_types::Timestamp>) -> Option<DateTime<Local>> {
    t.and_then(|t| DateTime::from_timestamp(t.seconds, 0)).map(|t| t.with_timezone(&Local))
}

fn result(r: pb::MatchResult) -> &'static str {
    match r {
        pb::MatchResult::Win => "won",
        pb::MatchResult::Loss => "lost",
        _ => "tied",
    }
}

/// "+312", "−105", "±0".
pub fn signed(d: i32) -> String {
    match d {
        0 => "±0".into(),
        d if d > 0 => format!("+{}", format::thousands(d)),
        d => format!("−{}", format::thousands(-d)),
    }
}

fn over_a_year(rated: &[pb::RatedMatch]) -> bool {
    let at = |m: Option<&pb::RatedMatch>| m.and_then(|m| m.played_at.as_ref()).map_or(0, |t| t.seconds);
    at(rated.last()) - at(rated.first()) > 330 * 86_400
}

/// The ratings plotted: the one before the first match when its change is known, then after each.
fn values(rated: &[pb::RatedMatch]) -> Vec<i32> {
    let before = rated.first().and_then(|m| m.change.map(|c| m.rating - c)).filter(|&r| r > 0);
    before.into_iter().chain(rated.iter().map(|m| m.rating)).collect()
}

/// The rating axis: its ends and the step between lines, round numbers with at most 6 lines.
fn axis(values: &[i32]) -> (i32, i32, i32) {
    let lo = values.iter().copied().min().unwrap_or(0);
    let hi = values.iter().copied().max().unwrap_or(0);
    for step in [250, 500, 1_000, 2_500, 5_000, 10_000] {
        let (a, b) = (lo.div_euclid(step) * step, (hi + step - 1).div_euclid(step) * step);
        let b = if a == b { b + step } else { b };
        if (b - a) / step <= 5 {
            return (a, b, step);
        }
    }
    (0, 40_000, 10_000)
}

/// "22k", "22.5k", "750".
fn short(r: i32) -> String {
    match r {
        ..1_000 => r.to_string(),
        r if r % 1_000 == 0 => format!("{}k", r / 1_000),
        r => format!("{}k", r as f32 / 1_000.0),
    }
}

/// The graph: the rating line, or with fewer than two ratings the last of `matches` (oldest
/// first) as bars. `season_end` is the season (its number) the change counts from and the rating the
/// player finished it with, a dashed line.
/// `open` opens a match.
pub fn view<'a, M: Clone + 'a>(rated: &'a [pb::RatedMatch], season_end: Option<(i32, i32)>, matches: Vec<pb::ActivityMatch>, open: fn(String) -> M) -> Element<'a, M> {
    let matches = std::rc::Rc::new(matches);
    iced::widget::responsive(move |size| {
        if size.height < MIN_H {
            return space::horizontal().into();
        }
        let vals = values(rated);
        // Inside the box: its padding and border.
        let (w, h) = (size.width - 2.0 * 11.0, size.height - 2.0 * 11.0);
        let (title, note, body) = if vals.len() >= 2 {
            let long = over_a_year(rated);
            let peak = rated.iter().max_by_key(|m| m.rating);
            let peak = peak.map(|m| {
                let on = local(m.played_at.as_ref()).map(|d| d.format(if long { " on %b %-d, %Y" } else { " on %b %-d" }).to_string()).unwrap_or_default();
                format!("Peak {}{on}", format::thousands(m.rating))
            });
            let n = if rated.len() == 1 { "1 rated match".to_string() } else { format!("{} rated matches", rated.len()) };
            ("Premier rating", format!("{} · {n}", peak.unwrap_or_default()), line(rated, vals, season_end, w, h - HEAD_H, open))
        } else if !matches.is_empty() {
            let n = ((w / 24.0) as usize).clamp(20, 60).min(matches.len());
            let last = &matches[matches.len() - n..];
            let count = |r: pb::MatchResult| last.iter().filter(|m| m.result() == r).count();
            let note = format!("{}W {}L", count(pb::MatchResult::Win), count(pb::MatchResult::Loss));
            ("Last matches", format!("{note} in the last {n}"), bars(last, w, h - HEAD_H))
        } else {
            return space::horizontal().into();
        };
        let head = row![text(title).font(style::BARLOW).size(16), space::horizontal(), text(note).size(12).color(style::MUTED)]
            .align_y(Alignment::Center)
            .height(HEAD_H);
        container(column![head, body]).padding(10).width(Length::Fill).height(Length::Fill).style(style::plot).into()
    })
    .into()
}

const HEAD_H: f32 = 22.0;

/// Over a match's slot, as high as the plot: lit under the mouse.
fn lit(status: button::Status) -> button::Style {
    let on = matches!(status, button::Status::Hovered | button::Status::Pressed);
    button::Style { background: on.then(|| Background::Color(Color { a: 0.08, ..Color::WHITE })), ..Default::default() }
}

fn tip<'a, M: 'a>(e: Element<'a, M>, s: String) -> Element<'a, M> {
    tooltip(e, container(text(s).size(13)).padding(8).style(style::menu), tooltip::Position::FollowCursor).into()
}

/// A widget at a point of a `w`×`h` layer.
fn place<'a, M: 'a>(x: f32, y: f32, w: f32, h: f32, e: Element<'a, M>) -> Element<'a, M> {
    container(e).padding(Padding { left: x.max(0.0), top: y.max(0.0), right: 0.0, bottom: 0.0 }).width(w).height(h).into()
}

/// One slot per match, evenly spaced: by date, a season's breaks would leave gaps and a day's
/// matches would pile up.
fn line<'a, M: Clone + 'a>(rated: &[pb::RatedMatch], vals: Vec<i32>, season_end: Option<(i32, i32)>, w: f32, h: f32, open: fn(String) -> M) -> Element<'a, M> {
    let (lo, hi, step) = axis(&vals.iter().copied().chain(season_end.map(|e| e.1)).collect::<Vec<_>>());
    let (pw, ph) = (w - LEFT - RIGHT, h - TOP - BOTTOM);
    let slot = pw / vals.len() as f32;
    let px = |i: usize| LEFT + slot * (i as f32 + 0.5);
    let py = |r: i32| TOP + ph * (1.0 - (r - lo) as f32 / (hi - lo) as f32);

    let mut out = format!(r#"<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}">"#);
    // The tiers' colors by height, changing at each 5,000: one gradient from the axis's bottom to
    // its top with hard stops.
    let mut stops = String::new();
    let mut from = lo;
    while from < hi {
        let to = ((from / 5_000 + 1) * 5_000).min(hi);
        let c = hex(format::premier_color(from));
        for r in [from, to] {
            stops += &format!(r#"<stop offset="{:.4}" stop-color="{c}"/>"#, (r - lo) as f32 / (hi - lo) as f32);
        }
        from = to;
    }
    out += &format!(
        r#"<defs><linearGradient id="t" gradientUnits="userSpaceOnUse" x1="0" y1="{:.1}" x2="0" y2="{TOP}">{stops}</linearGradient></defs>"#,
        TOP + ph
    );
    let mut labels: Vec<Element<'a, M>> = Vec::new();
    for r in (lo..=hi).step_by(step as usize) {
        // A tier's start in its color, the other lines faint.
        let tier = r % 5_000 == 0 && r > lo;
        let (c, a) = if tier { (hex(format::premier_color(r)), 0.55) } else { (hex(style::LINE), 0.6) };
        out += &format!(r#"<line x1="{LEFT}" y1="{0:.1}" x2="{1:.1}" y2="{0:.1}" stroke="{c}" stroke-opacity="{a}"/>"#, py(r), LEFT + pw);
        let t = text(short(r)).size(11).color(style::MUTED).width(LEFT - 8.0).align_x(Alignment::End);
        labels.push(place(0.0, py(r) - 7.0, w, h, t.into()));
    }
    if let Some((season, r)) = season_end {
        let y = py(r);
        out += &format!(
            r#"<line x1="{LEFT}" y1="{y:.1}" x2="{:.1}" y2="{y:.1}" stroke="{}" stroke-opacity="0.8" stroke-dasharray="5 4"/>"#,
            LEFT + pw,
            hex(style::MUTED)
        );
        // Its name over the end where the rating line stays farther from it, inside the plot.
        const W: f32 = 126.0;
        let n = ((W / slot).ceil() as usize).clamp(1, vals.len());
        let near = |v: &[i32]| v.iter().map(|v| (v - r).abs()).min().unwrap_or(0);
        let left = near(&vals[..n]) >= near(&vals[vals.len() - n..]);
        let x = if left { LEFT + 4.0 } else { LEFT + pw - W };
        let ly = if y - 16.0 >= 0.0 { y - 16.0 } else { y + 2.0 };
        let t = text(format!("Season {season} end {}", format::thousands(r))).size(11).color(style::SOFT).wrapping(text::Wrapping::None);
        let t = container(t).width(W).align_x(if left { Alignment::Start } else { Alignment::End });
        labels.push(place(x, ly, w, h, t.into()));
    }
    let pts: Vec<String> = vals.iter().enumerate().map(|(i, &r)| format!("{:.1},{:.1}", px(i), py(r))).collect();
    let last = vals.len() - 1;
    out += &format!(
        r#"<polygon points="{:.1},{2:.1} {3} {1:.1},{2:.1}" fill="url(#t)" fill-opacity="0.12"/>"#,
        px(0), px(last), TOP + ph, pts.join(" ")
    );
    out += &format!(r#"<polyline points="{}" fill="none" stroke="url(#t)" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>"#, pts.join(" "));
    // A dot per match when there's room, and always on the last one.
    for (i, &r) in vals.iter().enumerate() {
        if i == last || slot >= 14.0 {
            let c = hex(format::premier_color(r));
            out += &format!(r#"<circle cx="{:.1}" cy="{:.1}" r="{}" fill="{c}"/>"#, px(i), py(r), if i == last { 4.5 } else { 2.5 });
        }
    }
    out += "</svg>";
    let shapes = svg(svg::Handle::from_memory(out.into_bytes())).width(w).height(h);

    // The months under their first match, where they don't run into the one before.
    let first = vals.len() - rated.len();
    // Over a year of matches: with the year ("Jan 26" would read as a day).
    let long = over_a_year(rated);
    let label_w = if long { 50.0 } else { 26.0 };
    let (mut month, mut free) = (None, 0.0);
    for (i, m) in rated.iter().enumerate() {
        let Some(d) = local(m.played_at.as_ref()) else { continue };
        if month != Some((d.year(), d.month())) {
            month = Some((d.year(), d.month()));
            let x = px(i + first) - slot / 2.0;
            if x >= free && x + label_w <= w {
                labels.push(place(x, h - BOTTOM + 4.0, w, h, text(d.format(if long { "%b %Y" } else { "%b" }).to_string()).size(11).color(style::MUTED).into()));
                free = x + label_w + 8.0;
            }
        }
    }

    let mut slots = row![];
    if first > 0 {
        slots = slots.push(space::horizontal().width(slot));
    }
    for m in rated {
        let when = local(m.played_at.as_ref()).map(|d| d.format("%b %-d, %Y").to_string()).unwrap_or_default();
        let change = m.change.map(|c| format!(" ({})", signed(c))).unwrap_or_default();
        let s = format!("{}{change}\n{}, {} · {when}\nClick to open the match", format::thousands(m.rating), format::map_name(&m.map), result(m.result()));
        let hit = button(space::horizontal()).on_press(open(m.match_id.clone())).padding(0).width(slot).height(ph).style(|_, s| lit(s));
        slots = slots.push(tip(hit.into(), s));
    }
    let mut layers = stack![shapes].width(w).height(h);
    for l in labels {
        layers = layers.push(l);
    }
    layers.push(place(LEFT, TOP, w, h, slots.into())).into()
}

/// The last matches, oldest first: a bar up for a win, down for a loss, a grey dash for a tie.
fn bars<'a, M: 'a>(matches: &[pb::ActivityMatch], w: f32, h: f32) -> Element<'a, M> {
    // Few matches stay together in the middle rather than spread out.
    let slot = (w / matches.len() as f32).min(32.0);
    let bar = (slot * 0.6).min(18.0);
    let tall = (h / 2.0 - 3.0).min(48.0);
    let mut r = row![].height(h);
    for m in matches {
        let (up, len, c) = match m.result() {
            pb::MatchResult::Win => (true, tall, style::WIN_GREEN),
            pb::MatchResult::Loss => (false, tall, style::LOSS_RED),
            _ => (false, 4.0, style::MUTED),
        };
        let b = container(space::horizontal()).width(bar).height(len).style(move |_| container::Style {
            background: Some(c.into()),
            border: Border { radius: 2.0.into(), ..Border::default() },
            ..Default::default()
        });
        let top = if up { h / 2.0 - 1.0 - len } else if len < tall { h / 2.0 - len / 2.0 } else { h / 2.0 + 1.0 };
        let cell = container(b).padding(Padding { top, ..Default::default() }).width(slot).height(h).align_x(Alignment::Center);
        let when = local(m.played_at.as_ref()).map(|d| d.format("%b %-d, %Y").to_string()).unwrap_or_default();
        let res = result(m.result());
        r = r.push(tip(cell.into(), format!("{}{} · {when}", res[..1].to_uppercase(), &res[1..])));
    }
    let mid = container(space::horizontal()).width(w).height(1).style(|_| container::Style { background: Some(style::LINE.into()), ..Default::default() });
    stack![place(0.0, h / 2.0 - 0.5, w, h, mid.into()), container(r).center_x(w)].width(w).height(h).into()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn axis_is_round_and_covers() {
        assert_eq!(axis(&[19_493, 23_641]), (19_000, 24_000, 1_000));
        assert_eq!(axis(&[22_100, 22_300]), (22_000, 22_500, 250));
        assert_eq!(axis(&[15_000, 15_000]), (15_000, 15_250, 250));
        for v in [[1, 34_999], [4_900, 12_300], [900, 1_100]] {
            let (lo, hi, step) = axis(&v);
            assert!(lo <= v[0] && hi >= v[1] && (hi - lo) / step <= 5, "{v:?}: {lo} {hi} {step}");
        }
    }

    #[test]
    fn starts_before_the_first_match() {
        let m = |rating, change| pb::RatedMatch { rating, change, ..Default::default() };
        assert_eq!(values(&[m(15_300, Some(300)), m(15_100, Some(-200))]), [15_000, 15_300, 15_100]);
        assert_eq!(values(&[m(15_300, None), m(15_100, Some(-200))]), [15_300, 15_100]);
    }
}
