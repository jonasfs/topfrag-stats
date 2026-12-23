//! The activity tracker, after GitHub's contribution graph: a slot per day, a column per week (Sunday on top), every match counted whatever the profile's filters.
//! Each day is a circle, bigger with more matches (up to the busiest day) and colored by the day's
//! win rate. The Activity tab: totals and streaks, then a grid per year.
//! Clicking a day shows its matches.

use std::collections::BTreeMap;

use chrono::{Datelike, Duration, Local, NaiveDate, TimeZone};
use iced::widget::{column, container, mouse_area, row, space, text, tooltip};
use iced::{Alignment, Border, Color, Element, Length, mouse};

use crate::rpc::pb;
use crate::style;

/// A day's matches and results.
#[derive(Debug, Clone, Copy, Default)]
pub struct Day {
    pub matches: i32,
    pub wins: i32,
    pub losses: i32,
    pub ties: i32,
}

#[derive(Default)]
pub struct Activity {
    pub days: BTreeMap<NaiveDate, Day>,
}

impl Activity {
    /// The matches grouped into local days.
    pub fn new(matches: &[pb::ActivityMatch]) -> Self {
        let mut days: BTreeMap<NaiveDate, Day> = BTreeMap::new();
        for m in matches {
            let Some(t) = m.played_at.as_ref() else { continue };
            let Some(at) = Local.timestamp_opt(t.seconds, 0).single() else { continue };
            let d = days.entry(at.date_naive()).or_default();
            d.matches += 1;
            match m.result() {
                pb::MatchResult::Win => d.wins += 1,
                pb::MatchResult::Loss => d.losses += 1,
                _ => d.ties += 1,
            }
        }
        Activity { days }
    }

    /// Days in a row with a match, ending on `last`.
    fn streak_to(&self, last: NaiveDate) -> i64 {
        let mut n = 0;
        let mut d = last;
        while self.days.contains_key(&d) {
            n += 1;
            d -= Duration::days(1);
        }
        n
    }

    fn longest_streak(&self) -> (i64, Option<NaiveDate>) {
        let (mut best, mut end, mut run, mut prev) = (0, None, 0, None::<NaiveDate>);
        for &d in self.days.keys() {
            run = if prev.is_some_and(|p| p + Duration::days(1) == d) { run + 1 } else { 1 };
            if run > best {
                (best, end) = (run, Some(d));
            }
            prev = Some(d);
        }
        (best, end)
    }
}

const EMPTY: Color = style::SURFACE_HIGH;

/// The day's win rate: red (lost them all) to amber to green (won them all); grey with only ties.
fn win_color(d: &Day) -> Color {
    let decided = d.wins + d.losses;
    if decided == 0 {
        return style::MUTED;
    }
    let w = d.wins as f32 / decided as f32;
    let (r, g) = if w < 0.5 { (0.90, 0.25 + 1.1 * w) } else { (0.90 - 1.3 * (w - 0.5), 0.80) };
    Color::from_rgb(r, g, 0.30)
}

/// A day's slot in the Activity tab, from the window's width (1080p first): a year's 53
/// weeks fill the page up to MAX_DAY. The circles fill the slot, with no gap between the slots.
const MIN_DAY: f32 = 16.0;
const MAX_DAY: f32 = 26.0;

fn day_slot(width: f32) -> f32 {
    // The card's padding and the weekday names.
    ((width - 32.0 - 30.0) / 53.0).floor().clamp(MIN_DAY, MAX_DAY)
}

/// A circle's diameter in a `slot`-wide slot: 3/8 of it for one match (6 px in a 16-px slot) up
/// to 15/16 for the busiest day (`most`), on a square root so the usual 1–4 matches still differ
/// while 5 and 10 don't look alike.
fn diameter(matches: i32, most: i32, slot: f32) -> f32 {
    let most = most.max(5);
    let t = ((matches.clamp(1, most) - 1) as f32 / (most - 1) as f32).sqrt();
    slot * (0.375 + 0.5625 * t)
}

/// A day as a circle in a `slot`-sized slot, sized by its matches against the busiest day's
/// (`most`) and colored by its win rate; a faint small dot without matches.
fn circle_in<'a, M: 'a>(day: Option<&Day>, most: i32, slot: f32) -> Element<'a, M> {
    let (size, c) = match day.filter(|d| d.matches > 0) {
        Some(d) => (diameter(d.matches, most, slot), win_color(d)),
        None => ((slot * 0.19).max(2.0), EMPTY),
    };
    let dot = container(space::horizontal()).width(size).height(size).style(move |_| container::Style {
        background: Some(c.into()),
        border: Border { radius: (size / 2.0).into(), ..Border::default() },
        ..Default::default()
    });
    container(dot).width(slot).height(slot).center(slot).into()
}

/// The Sunday on or before `d`.
fn week_start(d: NaiveDate) -> NaiveDate {
    d - Duration::days(d.weekday().num_days_from_sunday() as i64)
}

fn plural(n: i64, one: &str) -> String {
    let many = if one.ends_with("ch") { format!("{one}es") } else { format!("{one}s") };
    if n == 1 { format!("1 {one}") } else { format!("{n} {many}") }
}

/// The Activity tab: totals and streaks, the legend, then a grid per year, newest first. `on_day`
/// opens a day's matches.
pub fn full<'a, M: Clone + 'a>(a: &Activity, width: f32, on_day: fn(NaiveDate) -> M) -> Element<'a, M> {
    let slot = day_slot(width);
    let today = Local::now().date_naive();
    let Some((&oldest, _)) = a.days.iter().next() else {
        return text("No dated matches yet.").color(style::MUTED).into();
    };
    // Totals.
    let year_ago = today - Duration::days(365);
    let last_year: Vec<&Day> = a.days.range(year_ago..=today).map(|(_, d)| d).collect();
    let (best, best_end) = a.longest_streak();
    let current = a.streak_to(today).max(a.streak_to(today - Duration::days(1)));
    let busiest = a.days.iter().max_by_key(|(d, x)| (x.matches, *d));
    let total = |label: &'static str, value: String, sub: Option<String>| -> Element<'a, M> {
        let mut c = column![text(value).font(style::BARLOW).size(26), text(label).size(12).color(style::MUTED)].spacing(0);
        if let Some(s) = sub {
            c = c.push(text(s).size(11).color(style::MUTED));
        }
        c.into()
    };
    let mut totals = row![
        total("matches, last 12 months", last_year.iter().map(|d| d.matches).sum::<i32>().to_string(), None),
        total("days played, last 12 months", last_year.len().to_string(), None),
        total("current streak", plural(current, "day"), None),
        total("longest streak", plural(best, "day"), best_end.map(|e| format!("to {}", e.format("%b %-d, %Y")))),
    ]
    .spacing(40);
    if let Some((d, x)) = busiest {
        totals = totals.push(total("busiest day", plural(x.matches as i64, "match"), Some(d.format("%b %-d, %Y").to_string())));
    }

    // What the circles mean: size for matches (up to the busiest day), color for the win rate.
    let most = busiest.map_or(1, |(_, x)| x.matches);
    let sample = |d: Day| circle_in::<M>(Some(&d), most, slot);
    let day = |matches, wins, losses, ties| Day { matches, wins, losses, ties };
    let label = |s: String| text(s).size(12).color(style::MUTED);
    let mut legend = row![label("Matches".into())].spacing(6).align_y(Alignment::Center);
    for n in [1, 2, 5, 10].into_iter().filter(|&n| n < most).chain([most]) {
        legend = legend.push(sample(day(n, n, 0, 0))).push(label(n.to_string()));
    }
    let legend = legend.push(row![
        space::horizontal().width(18),
        label("Win rate".into()),
        sample(day(3, 0, 3, 0)),
        label("lost all".into()),
        sample(day(3, 1, 1, 1)),
        label("even".into()),
        sample(day(3, 3, 0, 0)),
        label("won all".into()),
        sample(day(3, 0, 0, 3)),
        label("ties only".into()),
    ]
    .spacing(6)
    .align_y(Alignment::Center));

    let mut page = column![totals, legend].spacing(16);
    for year in (oldest.year()..=today.year()).rev() {
        page = page.push(year_grid(a, year, today, most, slot, on_day));
    }
    page.into()
}

fn year_grid<'a, M: Clone + 'a>(a: &Activity, year: i32, today: NaiveDate, most: i32, cell: f32, on_day: fn(NaiveDate) -> M) -> Element<'a, M> {
    const GAP: f32 = 0.0;
    let jan1 = NaiveDate::from_ymd_opt(year, 1, 1).expect("January 1");
    let dec31 = NaiveDate::from_ymd_opt(year, 12, 31).expect("December 31");
    let first = week_start(jan1);
    let weeks = (dec31 - first).num_days() / 7 + 1;
    let in_year: Vec<&Day> = a.days.range(jan1..=dec31).map(|(_, d)| d).collect();
    let (m, w, l) = in_year.iter().fold((0, 0, 0), |(m, w, l), d| (m + d.matches, w + d.wins, l + d.losses));
    let title = row![
        text(year.to_string()).font(style::BARLOW).size(20),
        text(format!("{} on {} · {w}W {l}L", plural(m as i64, "match"), plural(in_year.len() as i64, "day"))).size(13).color(style::MUTED)
    ]
    .spacing(12)
    .align_y(Alignment::Center);

    // Month names over the week where each month starts.
    let mut months = row![space::horizontal().width(30)].spacing(GAP);
    let mut weekdays = column![].spacing(GAP);
    for (i, name) in ["", "Mon", "", "Wed", "", "Fri", ""].iter().enumerate() {
        let _ = i;
        weekdays = weekdays.push(container(text(*name).size(10).color(style::MUTED)).height(cell).width(28).align_y(Alignment::Center));
    }
    let mut grid = row![weekdays].spacing(GAP);
    let mut last_month = 0;
    for wk in 0..weeks {
        let start = first + Duration::weeks(wk);
        // The month whose first day falls in this week (or the year's first week: January).
        let label = (0..7).map(|d| start + Duration::days(d)).find(|d| d.year() == year && d.day() == 1).map(|d| d.month());
        let label = if wk == 0 { Some(1) } else { label };
        match label {
            Some(mo) if mo != last_month => {
                last_month = mo;
                let name = NaiveDate::from_ymd_opt(year, mo, 1).expect("month").format("%b").to_string();
                // Let the name run over the next weeks' columns.
                months = months.push(container(text(name).size(10).color(style::MUTED)).width(cell).clip(false));
            }
            _ => months = months.push(space::horizontal().width(cell)),
        }
        let mut col = column![].spacing(GAP);
        for d in 0..7 {
            let day = start + Duration::days(d);
            if day.year() != year || day > today {
                col = col.push(space::vertical().height(cell));
                continue;
            }
            let got = a.days.get(&day);
            let c = circle_in(got, most, cell);
            let when = day.format("%a %b %-d, %Y");
            let tip = match got {
                None => format!("{when}: no matches"),
                Some(x) => {
                    let ties = if x.ties > 0 { format!(" {}T", x.ties) } else { String::new() };
                    format!("{when}: {}, {}W {}L{ties}", plural(x.matches as i64, "match"), x.wins, x.losses)
                }
            };
            let c: Element<'a, M> = if got.is_some() {
                mouse_area(c).on_press(on_day(day)).interaction(mouse::Interaction::Pointer).into()
            } else {
                c
            };
            col = col.push(tooltip(c, container(text(tip).size(13)).padding(6).style(style::menu), tooltip::Position::Top));
        }
        grid = grid.push(col);
    }
    container(column![title, months, grid].spacing(6)).padding([12, 16]).width(Length::Fill).style(style::card).into()
}
