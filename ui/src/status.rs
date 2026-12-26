//! The status at the top: for each thing going on an icon (what), the ring around it (how far) and a
//! number (how much is left). Without a number, a word or two: an icon alone doesn't say enough. The
//! panel under it has all of it in words, the latest matches, and what the user can do.

use iced::widget::{button, column, container, progress_bar, row, space, text, tooltip};
use iced::{Alignment, Color, Element, Length};

use crate::activity;
use crate::dropdown::dropdown;
use crate::format;
use crate::icons::{Icon, icon, ring};
use crate::rpc::pb;
use crate::settings::Section;
use crate::style;

const WIDTH: f32 = 380.0;
/// Steam's logo, from the user's CS2 as the weapons' icons.
pub const STEAM: &str = "ui_steam";

#[derive(Debug, Clone, PartialEq)]
pub enum Msg {
    Toggle,
    Close,
    Settings(Section),
    OpenMatch(String),
    CheckNow,
    /// Parse while CS runs, until it closes.
    ParseNow,
    /// For this many hours, or until resumed.
    Pause(Option<i64>),
    Resume,
}

/// What a line is about, for its icon and color.
#[derive(Debug, Clone, Copy, PartialEq)]
enum Kind {
    /// The user has to do something.
    Problem,
    /// It goes on by itself later.
    Waiting,
    /// Under way, with how far in percent when known.
    Working(Option<f32>),
    Idle,
}

#[derive(Debug, Clone, PartialEq)]
struct Line {
    kind: Kind,
    icon: Icon,
    /// What the bar says beside the icon: how much is left. Problems say what they are.
    short: String,
    label: String,
    detail: String,
    act: Option<(&'static str, Msg)>,
}

impl Line {
    fn new(kind: Kind, icon: Icon, short: impl Into<String>, label: impl Into<String>, detail: impl Into<String>, act: Option<(&'static str, Msg)>) -> Self {
        Line { kind, icon, short: short.into(), label: label.into(), detail: detail.into(), act }
    }
}

fn demos(n: i32) -> String {
    if n == 1 { "1 demo".into() } else { format!("{n} demos") }
}

/// Everything worth telling, the most important first. Empty when all is
/// done.
fn lines(s: &pb::GetStatusResponse, lib: &pb::GetLibraryStatusResponse) -> Vec<Line> {
    use pb::steam_connection::State as Steam;
    let steam = s.steam.as_ref().map(|c| c.state()).unwrap_or(Steam::Unspecified);
    let game = s.game.as_ref();
    let pause = game.map(|g| g.parse_pause()).unwrap_or(pb::ParsePause::Unspecified);
    let held = game.map_or(0, |g| g.held_new + g.held_reparses);
    let mut out = Vec::new();

    if s.background_paused {
        let until = s
            .paused_until
            .as_ref()
            .and_then(|t| chrono::DateTime::<chrono::Utc>::from_timestamp(t.seconds, 0))
            .map(|t| t.with_timezone(&chrono::Local).format("%H:%M").to_string())
            .unwrap_or_default();
        let title = if until.is_empty() { "Paused".to_string() } else { format!("Paused until {until}") };
        let waiting = if lib.queued > 0 { format!("{} waiting to be parsed.", demos(lib.queued)) } else { "Nothing is parsed meanwhile.".into() };
        out.push(Line::new(Kind::Waiting, Icon::Pause, if until.is_empty() { "Paused".into() } else { until }, title, waiting, Some(("Resume", Msg::Resume))));
    }
    let parse_now = (held > 0).then_some(("Parse now", Msg::ParseNow));
    if pause == pb::ParsePause::LiveMatch {
        out.push(Line::new(Kind::Waiting, Icon::Pause, "In a match", "Paused during your match", "Parsing goes on when the match ends.", parse_now.clone()));
    }
    match steam {
        Steam::ApiKeyInvalid => out.push(Line::new(Kind::Problem, Icon::Warning, "Steam API key invalid", "Steam API key invalid", "New matches can't be found until it's replaced.", Some(("Fix", Msg::Settings(Section::Steam))))),
        Steam::LoginExpired => out.push(Line::new(Kind::Problem, Icon::Warning, "Steam login expired", "Steam login expired", "New demos can't be downloaded until you sign in again.", Some(("Sign in", Msg::Settings(Section::Steam))))),
        _ => {}
    }
    if let Some(label) = activity::downloads(s.downloads.as_ref()) {
        let demo = s.downloads.as_ref().filter(|d| d.downloading_index > 0);
        let percent = demo.and_then(|d| d.downloading_percent).map(|p| p as f32);
        let left = demo.map(|d| (d.downloading_count - d.downloading_index + 1).max(1).to_string()).unwrap_or_else(|| "Checking".into());
        out.push(Line::new(Kind::Working(percent), if demo.is_some() { Icon::Download } else { Icon::Sync }, left, label, "", None));
    }
    if lib.queued > 0 && !s.background_paused && pause != pb::ParsePause::LiveMatch {
        // All of them may be held back while CS runs.
        if held >= lib.queued && pause != pb::ParsePause::Unspecified {
            out.push(Line::new(Kind::Waiting, Icon::Chart, lib.queued.to_string(), format!("{} waiting for CS to close", demos(lib.queued)), "So parsing doesn't slow your game down.", parse_now));
        } else {
            let percent = (lib.parse_total > 0).then(|| 100.0 * lib.parse_done as f32 / lib.parse_total as f32);
            let detail = if lib.parse_done > 0 { format!("{} of {} done", format::thousands(lib.parse_done), format::thousands(lib.parse_total)) } else { String::new() };
            out.push(Line::new(Kind::Working(percent), Icon::Chart, format::thousands(lib.queued), format!("Parsing {}…", demos(lib.queued)), detail, None));
        }
    }
    if let Some(label) = activity::history(s.steam_history.as_ref()) {
        // As far back as it is: the year.
        let year = label.rsplit(' ').next().filter(|y| y.parse::<i32>().is_ok()).unwrap_or_default().to_string();
        out.push(Line::new(Kind::Working(Some(s.steam_history.as_ref().map_or(0.0, |h| h.percent as f32))), Icon::History, year, label, "Takes up to half an hour.", None));
    }
    if let Some(d) = s.downloads.as_ref().filter(|d| d.waiting_for_cs2_to_close && d.waiting_matches > 0) {
        let n = if d.waiting_matches == 1 { "1 new match".to_string() } else { format!("{} new matches", d.waiting_matches) };
        out.push(Line::new(Kind::Waiting, Icon::Download, d.waiting_matches.to_string(), format!("{n} waiting to download"), "Downloads go on when you close CS2.", None));
    }
    match steam {
        Steam::OfflineMode => out.push(Line::new(Kind::Waiting, Icon::Offline, "Offline", "Offline mode", "No new matches are looked for.", Some(("Settings", Msg::Settings(Section::General))))),
        Steam::Unreachable => out.push(Line::new(Kind::Waiting, Icon::Offline, "Steam unreachable", "Steam unreachable", "It's tried again by itself.", None)),
        _ => {}
    }
    out
}

/// With nothing going on: about the matches, which beside a new version's button has to be said.
fn idle(s: &pb::GetStatusResponse) -> &'static str {
    if activity::update(s.update.as_ref()).is_some() { "Matches up to date" } else { "Up to date" }
}

fn mark<'a, M: 'a>(l: &Line, size: f32) -> Element<'a, M> {
    match l.kind {
        // Steam's history: its logo, once CS2's files gave it; without CS2, our own icon.
        Kind::Working(p) if l.icon == Icon::History && crate::weaponicons::has(STEAM) => {
            let logo = crate::weaponicons::view(STEAM, size * 0.62, size * 0.62, style::ACCENT);
            iced::widget::stack![ring(None, p, size, style::ACCENT), container(logo).center(size)].into()
        }
        Kind::Working(p) => ring(Some(l.icon), p, size, style::ACCENT).into(),
        Kind::Waiting => ring(Some(l.icon), None, size, style::T_GOLD).into(),
        _ => container(icon(l.icon, size * 0.75, if l.kind == Kind::Idle { style::WIN_GREEN } else { style::LOSS_RED })).center(size).into(),
    }
}

fn color(kind: Kind) -> Color {
    match kind {
        Kind::Problem => style::LOSS_RED,
        Kind::Waiting => style::T_GOLD,
        Kind::Working(_) => style::SOFT,
        Kind::Idle => style::MUTED,
    }
}

pub fn view<'a>(s: &'a pb::GetStatusResponse, lib: &'a pb::GetLibraryStatusResponse, open: bool) -> Element<'a, Msg> {
    let mut lines = lines(s, lib);
    if lines.is_empty() {
        let checked = activity::last_checked(s.downloads.as_ref()).map(|c| format!("{c} for new matches")).unwrap_or_else(|| "New demos in your folders are added by themselves.".into());
        lines.push(Line::new(Kind::Idle, Icon::Check, idle(s), idle(s), checked, None));
    }
    let mut bar = row![].spacing(12).align_y(Alignment::Center);
    for l in &lines {
        let mut one = row![mark(l, 24.0)].spacing(6).align_y(Alignment::Center);
        if !l.short.is_empty() {
            one = one.push(text(l.short.clone()).size(14).color(color(l.kind)).wrapping(text::Wrapping::None));
        }
        // The panel says the same when it's open.
        bar = bar.push(if open { Element::from(one) } else {
            let mut tip = column![text(l.label.clone()).size(13)].spacing(3);
            if !l.detail.is_empty() {
                tip = tip.push(text(l.detail.clone()).size(13).color(style::MUTED));
            }
            tooltip(one, container(tip).padding([6, 10]).max_width(320).style(style::menu), tooltip::Position::Bottom).into()
        });
    }
    let bar = button(bar.push(crate::icons::arrow(open))).on_press(Msg::Toggle).padding([3, 8]).style(style::nav(open));
    dropdown(bar, open.then(|| panel(s, lib, lines)), Msg::Close).into()
}

fn panel<'a>(s: &'a pb::GetStatusResponse, lib: &'a pb::GetLibraryStatusResponse, lines: Vec<Line>) -> Element<'a, Msg> {
    let small = |label: &'a str, m: Msg| button(text(label).size(13)).on_press(m).padding([5, 10]).style(style::secondary);
    let mut now = column![].spacing(14);
    for l in lines {
        now = now.push(line(l));
    }
    let mut body = column![now].spacing(16);

    let failed = s.downloads.as_ref().map_or(0, |d| d.failed);
    if failed > 0 {
        let what = if failed == 1 { "1 match couldn't be downloaded. It's".to_string() } else { format!("{failed} matches couldn't be downloaded. They're") };
        body = body.push(text(format!("{what} tried again every few hours.")).size(13).color(style::MUTED));
    }
    if !lib.latest.is_empty() {
        let mut list = column![text("Latest downloads").size(12).color(style::MUTED)].spacing(2);
        for m in &lib.latest {
            let won = match m.own_score.cmp(&m.enemy_score) {
                std::cmp::Ordering::Greater => style::WIN_GREEN,
                std::cmp::Ordering::Less => style::LOSS_RED,
                std::cmp::Ordering::Equal => style::SOFT,
            };
            let ago = m.downloaded_at.as_ref().map(|t| format::ago(t, chrono::Utc::now())).unwrap_or_default();
            list = list.push(
                button(
                    row![
                        text(format::map_name(&m.map)).size(14),
                        text(format!("{}:{}", m.own_score, m.enemy_score)).size(14).color(won),
                        space::horizontal(),
                        text(ago).size(13).color(style::MUTED),
                    ]
                    .spacing(8)
                    .align_y(Alignment::Center),
                )
                .on_press(Msg::OpenMatch(m.match_id.clone()))
                .padding([5, 8])
                .width(Length::Fill)
                .style(style::menu_item(false)),
            );
        }
        body = body.push(list);
    }

    use pb::steam_connection::State as Steam;
    let steam = s.steam.as_ref().map(|c| c.state()).unwrap_or(Steam::Unspecified);
    let busy = s.downloads.as_ref().is_some_and(|d| d.checking || d.downloading_index > 0);
    let mut acts = row![].spacing(8).align_y(Alignment::Center);
    let mut any = false;
    if !busy && matches!(steam, Steam::Ok | Steam::Unreachable) {
        acts = acts.push(small("Check for new matches", Msg::CheckNow));
        any = true;
    }
    if !s.background_paused {
        acts = acts.push(small("Pause 1 hour", Msg::Pause(Some(1)))).push(small("Pause", Msg::Pause(None)));
        any = true;
    }
    if any {
        body = body.push(acts);
    }
    container(body).padding(14).width(WIDTH).into()
}

fn line<'a>(l: Line) -> Element<'a, Msg> {
    let mut words = column![text(l.label.clone()).size(14).color(style::TEXT)].spacing(3).width(Length::Fill);
    if let Kind::Working(Some(p)) = l.kind {
        words = words.push(container(progress_bar(0.0..=100.0, p).girth(4).style(|_: &iced::Theme| progress_bar::Style {
            background: style::LINE.into(),
            bar: style::ACCENT.into(),
            border: iced::border::rounded(2),
        })).padding([3, 0]));
    }
    if !l.detail.is_empty() {
        words = words.push(text(l.detail.clone()).size(13).color(style::MUTED));
    }
    let mut r = row![container(mark(&l, 28.0)), words].spacing(10);
    if let Some((label, m)) = l.act {
        r = r.push(button(text(label).size(13)).on_press(m).padding([5, 10]).style(if l.kind == Kind::Problem { style::primary } else { style::secondary }));
    }
    r.into()
}

/// Development only: another status (TFPARSER_UI_PANEL=busy, problem, paused or idle), with the panel open
/// (busy-closed: closed).
#[cfg(debug_assertions)]
pub fn shown((mut s, mut l): (pb::GetStatusResponse, pb::GetLibraryStatusResponse)) -> (pb::GetStatusResponse, pb::GetLibraryStatusResponse) {
    use pb::steam_connection::State;
    let Ok(what) = std::env::var("TFPARSER_UI_PANEL") else { return (s, l) };
    let d = s.downloads.get_or_insert_default();
    d.last_checked = Some(prost_types::Timestamp { seconds: chrono::Utc::now().timestamp() - 300, nanos: 0 });
    let mut state = State::Ok;
    match what.trim_end_matches("-closed") {
        "busy" => {
            (d.downloading_index, d.downloading_count, d.downloading_percent) = (1, 2, Some(45));
            (l.queued, l.parse_done, l.parse_total) = (38, 112, 150);
            s.steam_history = Some(pb::SteamHistoryStatus { reached: Some(prost_types::Timestamp { seconds: 1_615_800_000, nanos: 0 }), percent: 60 });
        }
        "paused" => {
            s.background_paused = true;
            s.paused_until = Some(prost_types::Timestamp { seconds: chrono::Utc::now().timestamp() + 3600, nanos: 0 });
            l.queued = 12;
        }
        "problem" => {
            state = State::LoginExpired;
            d.failed = 1;
        }
        _ => {}
    }
    s.steam = Some(pb::SteamConnection { state: state as i32, since: None });
    (s, l)
}

#[cfg(test)]
mod tests {
    use super::*;
    use pb::steam_connection::State as Steam;

    fn labels(s: &pb::GetStatusResponse, l: &pb::GetLibraryStatusResponse) -> Vec<String> {
        lines(s, l).into_iter().map(|l| l.label).collect()
    }

    #[test]
    fn everything_going_on_shows() {
        let mut s = pb::GetStatusResponse::default();
        let mut l = pb::GetLibraryStatusResponse::default();
        assert!(lines(&s, &l).is_empty());
        assert_eq!(idle(&s), "Up to date");
        s.update = Some(pb::UpdateStatus { state: pb::update_status::State::Available as i32, ..Default::default() });
        assert_eq!(idle(&s), "Matches up to date");

        s.downloads = Some(pb::DownloadsStatus { downloading_index: 1, downloading_count: 1, downloading_percent: Some(45), ..Default::default() });
        s.steam_history = Some(pb::SteamHistoryStatus::default());
        (l.queued, l.parse_done, l.parse_total) = (30, 10, 40);
        assert_eq!(labels(&s, &l), ["Downloading demo… 45%", "Parsing 30 demos…", "Getting Steam history…"]);
        assert_eq!(lines(&s, &l)[1].kind, Kind::Working(Some(25.0)));
        assert_eq!(lines(&s, &l).iter().map(|l| l.short.as_str()).collect::<Vec<_>>(), ["1", "30", ""]);

        // What needs the user comes before what goes on by itself.
        s.steam = Some(pb::SteamConnection { state: Steam::LoginExpired as i32, since: None });
        assert_eq!(lines(&s, &l)[0].kind, Kind::Problem);

        // Paused: nothing parses, and it can go on.
        s.background_paused = true;
        let paused = lines(&s, &l);
        assert_eq!((paused[0].label.as_str(), paused[0].act.clone()), ("Paused", Some(("Resume", Msg::Resume))));
        assert!(!paused.iter().any(|l| l.label.starts_with("Parsing")));
    }

    #[test]
    fn no_icon_stands_alone() {
        let steam = |state: Steam| pb::GetStatusResponse { steam: Some(pb::SteamConnection { state: state as i32, since: None }), ..Default::default() };
        let mut game = pb::GameStatus::default();
        game.set_parse_pause(pb::ParsePause::LiveMatch);
        for s in [
            steam(Steam::OfflineMode),
            steam(Steam::Unreachable),
            steam(Steam::ApiKeyInvalid),
            steam(Steam::LoginExpired),
            pb::GetStatusResponse { background_paused: true, ..Default::default() },
            pb::GetStatusResponse { game: Some(game), ..Default::default() },
            pb::GetStatusResponse { downloads: Some(pb::DownloadsStatus { checking: true, ..Default::default() }), ..Default::default() },
        ] {
            let l = lines(&s, &pb::GetLibraryStatusResponse::default());
            assert!(!l.is_empty() && l.iter().all(|l| !l.short.is_empty()), "{l:?}");
        }
    }

    #[test]
    fn demos_held_back_by_the_game() {
        let mut game = pb::GameStatus { running: true, held_reparses: 5, ..Default::default() };
        game.set_parse_pause(pb::ParsePause::ReparsesWait);
        let s = pb::GetStatusResponse { game: Some(game), ..Default::default() };
        let mut l = pb::GetLibraryStatusResponse { queued: 5, ..Default::default() };
        let held = &lines(&s, &l)[0];
        assert_eq!((held.label.as_str(), held.act.clone()), ("5 demos waiting for CS to close", Some(("Parse now", Msg::ParseNow))));
        l.queued = 6; // a new match's is parsed
        assert_eq!(labels(&s, &l), ["Parsing 6 demos…"]);
    }
}
