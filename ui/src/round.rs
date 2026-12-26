//! A round's detail in the match view: the kill feed, then each player's kills, damage,
//! money and equipment, from the economy ledger kept until the buy period ends.

use iced::widget::{column, container, row, text};
use iced::{Alignment, Color, Element, Length};

use crate::format;
use crate::rpc::pb;
use pb::round_event::Kind;
use crate::style;

/// Names come from the round itself (the name used in the match).
fn name(r: &pb::GetRoundResponse, id: u64) -> String {
    if id == 0 {
        return String::new();
    }
    r.players
        .iter()
        .find(|p| p.steam_id == id)
        .and_then(|p| p.name.as_ref())
        .map(format::player)
        .unwrap_or_else(|| id.to_string())
}

fn side_color(r: &pb::GetRoundResponse, id: u64) -> Color {
    match r.players.iter().find(|p| p.steam_id == id).map(|p| p.side()) {
        Some(pb::Side::Ct) => style::CT_BRIGHT,
        Some(pb::Side::T) => style::T_BRIGHT,
        _ => style::TEXT,
    }
}

/// The icons a round's detail shows.
pub fn weapons(r: &pb::GetRoundResponse) -> Vec<&str> {
    let held = r.players.iter().filter_map(|p| p.economy.as_ref()).flat_map(|e| [&e.primary_weapon, &e.secondary_weapon].into_iter().chain(&e.grenades));
    r.kills.iter().map(|k| &k.weapon).chain(held).map(String::as_str).chain(r.events.iter().map(|e| e.weapon.as_str())).chain([FLASH_ASSIST, "ui_bomb", "ui_defused", "helmet", "kevlar", "defuser"]).collect()
}

/// A weapon's icon, or its name without one.
fn weapon<'a, M: 'a>(w: &str, width: f32, height: f32) -> Element<'a, M> {
    if crate::weaponicons::has(w) {
        crate::weaponicons::view(w, width, height, style::SOFT)
    } else {
        text(format::weapon(w)).size(12).color(style::SOFT).into()
    }
}

/// How wide a text is, on one line.
fn measure(s: &str, size: f32) -> f32 {
    use iced::advanced::text::{Paragraph as _, Renderer as TextRenderer, Text};
    <iced::Renderer as TextRenderer>::Paragraph::with_text(Text {
        content: s,
        bounds: iced::Size::INFINITE,
        size: size.into(),
        line_height: Default::default(),
        font: style::INTER,
        align_x: text::Alignment::Default,
        align_y: iced::alignment::Vertical::Top,
        shaping: text::Shaping::Advanced,
        wrapping: text::Wrapping::None,
    })
    .min_width()
}

/// `s`, cut with "…" when it's wider than `max`.
fn cut(s: &str, size: f32, max: f32) -> String {
    if measure(s, size) <= max {
        return s.to_string();
    }
    let chars: Vec<char> = s.chars().collect();
    let short = |n: usize| format!("{}…", chars[..n].iter().collect::<String>().trim_end());
    let (mut fits, mut over) = (1, chars.len());
    while over - fits > 1 {
        let n = (fits + over) / 2;
        if measure(&short(n), size) <= max { fits = n } else { over = n }
    }
    short(fits)
}

/// The widest each of `widths` may be to fit `room` together: only the longest give way.
fn share_room(widths: &[f32], room: f32) -> f32 {
    let mut sorted = widths.to_vec();
    sorted.sort_by(f32::total_cmp);
    let mut left = room.max(0.0);
    for (i, w) in sorted.iter().enumerate() {
        let each = left / (sorted.len() - i) as f32;
        if *w > each {
            return each;
        }
        left -= w;
    }
    f32::INFINITY
}

const NAME_SIZE: f32 = 15.0;
const FLASH_ASSIST: &str = "flashbang_assist";
/// Slower than this is standing still, in units per second.
const STILL: f32 = 20.0;
pub const EVENTS_TIP: &str = "Kills with how they came about, damage that didn't kill, flashes that blinded somebody for a second or more, and the bomb. How the shooter moved is as of the opening shot: a spray's first bullet, or a tap.";
const NOTE_SIZE: f32 = 13.0;
const GAP: f32 = 8.0;

/// A kill, always on one line in `width`: names too long for it are cut, whole in the tip.
/// Hovering it tells how the kill came about.
fn kill<'a, M: 'a>(r: &'a pb::GetRoundResponse, index: usize, k: &'a pb::KillEvent, width: f32) -> Element<'a, M> {
    let t = k.time_in_round.as_ref().map(|d| d.seconds).unwrap_or(0);
    let one_line = |s: String, size: f32, c: Color| text(s).size(size).color(c).wrapping(text::Wrapping::None);
    // The kill's worth to the killer's team, in a column of its own; kills after the round
    // was decided show 0, and old parses nothing.
    let swing = k.swing_pct.map(|v| format::swing(Some(v))).unwrap_or_default();
    let mut line = row![one_line(format!("{}:{:02}", t / 60, t % 60), NOTE_SIZE, style::MUTED).width(32), one_line(swing, NOTE_SIZE, format::swing_color(k.swing_pct)).width(50)]
        .spacing(GAP)
        .align_y(Alignment::Center);

    // How: the weapon, and what was special about it.
    let mut how: Vec<(Element<'a, M>, f32)> = Vec::new();
    let mut push = |icon: &str, plain: String, w: f32| {
        how.push(if crate::weaponicons::has(icon) {
            (crate::weaponicons::view(icon, w, 17.0, style::SOFT), w)
        } else {
            let w = measure(&plain, 12.0);
            (one_line(plain, 12.0, style::SOFT).into(), w)
        });
    };
    push(&k.weapon, format::weapon(&k.weapon), 52.0);
    for (on, icon, plain) in [(k.wallbang, "ui_wallbang", "wallbang"), (k.headshot, "ui_headshot", "headshot")] {
        if on {
            push(icon, plain.into(), 18.0);
        }
    }

    let killer = (k.killer_steam_id != 0 && k.killer_steam_id != k.victim_steam_id).then(|| name(r, k.killer_steam_id));
    let assister = (k.assister_steam_id != 0).then(|| name(r, k.assister_steam_id));
    // The game's own icon for its flash assists.
    let flash_icon = k.flash_assist && crate::weaponicons::has(FLASH_ASSIST);
    let plus = if k.flash_assist && !flash_icon { "+ flash by" } else { "+" };
    let victim = name(r, k.victim_steam_id);
    let mut room = width - 32.0 - 50.0 - 2.0 * GAP - how.iter().map(|(_, w)| w + GAP).sum::<f32>();
    let mut widths = vec![measure(&victim, NAME_SIZE)];
    if let Some(n) = &killer {
        widths.push(measure(n, NAME_SIZE));
        room -= GAP;
    }
    if let Some(n) = &assister {
        widths.push(measure(n, NOTE_SIZE));
        room -= GAP + 4.0 + measure(plus, NOTE_SIZE) + if flash_icon { 18.0 + 4.0 } else { 0.0 };
    }
    let max = share_room(&widths, room - 2.0); // 2: the widths' rounding
    let who = |n: String, size: f32, c: Color| one_line(cut(&n, size, max), size, c);
    if let Some(n) = killer {
        line = line.push(who(n, NAME_SIZE, side_color(r, k.killer_steam_id)));
    }
    if let Some(n) = assister {
        let mut by = row![one_line(plus.into(), NOTE_SIZE, style::MUTED)].spacing(4).align_y(Alignment::Center);
        if flash_icon {
            by = by.push(crate::weaponicons::view(FLASH_ASSIST, 18.0, 17.0, style::SOFT));
        }
        line = line.push(by.push(who(n, NOTE_SIZE, style::MUTED)));
    }
    for (e, _) in how {
        line = line.push(e);
    }
    let line = line.push(who(victim, NAME_SIZE, side_color(r, k.victim_steam_id)));
    match r.events.iter().find(|e| e.kind() == Kind::Kill && e.kill as usize == index) {
        Some(e) => {
            iced::widget::tooltip(line, kill_tip(r, e), iced::widget::tooltip::Position::Bottom).into()
        }
        None => line.into(),
    }
}

fn kill_tip<'a, M: 'a>(r: &'a pb::GetRoundResponse, e: &'a pb::RoundEvent) -> Element<'a, M> {
    let mut tip = column![sentence(r, e, 14.0)].spacing(4);
    for d in details(r, e) {
        tip = tip.push(text(d).size(13).color(style::SOFT));
    }
    container(tip).padding([8, 10]).max_width(520).style(style::menu).into()
}

fn secs(d: &Option<prost_types::Duration>) -> f64 {
    d.as_ref().map(|d| d.seconds as f64 + f64::from(d.nanos) / 1e9).unwrap_or(0.0)
}

fn who(r: &pb::GetRoundResponse, id: u64) -> String {
    if id == 0 { "a bot".into() } else { name(r, id) }
}

/// What happened, on one line: the names in their side's color.
fn sentence<'a, M: 'a>(r: &'a pb::GetRoundResponse, e: &'a pb::RoundEvent, size: f32) -> Element<'a, M> {
    use iced::widget::{rich_text, span};
    type Span<'s> = iced::widget::text::Span<'s, ()>;
    let player = |id: u64| -> Span<'a> { span(who(r, id)).color(side_color(r, id)) };
    let plain = |s: String| -> Span<'a> { span(s).color(style::SOFT) };
    let with = if e.weapon.is_empty() { String::new() } else { format!(" · {}", format::weapon(&e.weapon)) };
    let mut spans: Vec<Span<'a>> = Vec::new();
    match e.kind() {
        Kind::Kill => {
            let k = r.kills.get(e.kill as usize);
            if e.steam_id == 0 || e.steam_id == e.target_steam_id {
                spans.extend([player(e.target_steam_id), plain(format!(" died{with}"))]);
            } else {
                let how = k.map(|k| [(k.headshot, " · headshot"), (k.wallbang, " · through a wall")].iter().filter(|h| h.0).map(|h| h.1).collect::<String>()).unwrap_or_default();
                spans.extend([player(e.steam_id), span(" killed ").color(style::TEXT), player(e.target_steam_id), plain(format!("{with}{how}"))]);
            }
        }
        Kind::Damage if e.steam_id == e.target_steam_id => spans.extend([player(e.steam_id), plain(format!(" hurt themselves for {}{with}", e.damage))]),
        Kind::Damage => {
            let mate = if e.teammate { "teammate " } else { "" };
            spans.extend([player(e.steam_id), plain(format!(" hit {mate}")), player(e.target_steam_id), plain(format!(" for {}{with}", e.damage))]);
        }
        Kind::Flash => {
            spans.extend([player(e.steam_id), plain(" flashed ".into())]);
            for (i, b) in e.blinded.iter().enumerate() {
                if i > 0 {
                    spans.push(plain(", ".into()));
                }
                spans.push(if b.steam_id == e.steam_id && b.steam_id != 0 { plain("themselves".into()) } else { player(b.steam_id) });
                spans.push(span(format!(" {:.1} s", secs(&b.duration))).color(style::MUTED));
            }
        }
        Kind::BombPlanted | Kind::BombDefused => {
            let what = if e.kind() == Kind::BombPlanted { "planted" } else { "defused" };
            let site = if e.bomb_site.is_empty() { String::new() } else { format!(" on {}", e.bomb_site) };
            spans.extend([player(e.steam_id), plain(format!(" {what} the bomb{site}"))]);
        }
        Kind::BombExploded => spans.push(plain("The bomb exploded".into())),
        Kind::Unspecified => {}
    }
    rich_text(spans).size(size).into()
}

/// How it came about: the hits, the flashes, and how the shooter moved.
fn details(r: &pb::GetRoundResponse, e: &pb::RoundEvent) -> Vec<String> {
    let mut out = Vec::new();
    if !matches!(e.kind(), Kind::Kill | Kind::Damage) {
        return out;
    }
    if e.hits > 0 {
        let mut where_: Vec<(&str, i32)> = Vec::new();
        for g in &e.hit_groups {
            let part = match g {
                1 => "head",
                2 => "chest",
                3 => "stomach",
                4 | 5 => "arm",
                6 | 7 => "leg",
                8 => "neck",
                _ => continue,
            };
            match where_.iter_mut().find(|w| w.0 == part) {
                Some(w) => w.1 += 1,
                None => where_.push((part, 1)),
            }
        }
        let parts: Vec<String> = where_.iter().map(|(p, n)| if *n > 1 { format!("{p} ×{n}") } else { p.to_string() }).collect();
        let hits = if e.hits == 1 { "1 hit".to_string() } else { format!("{} hits", e.hits) };
        let mut s = if parts.is_empty() { hits } else { format!("{hits} ({})", parts.join(", ")) };
        if e.kind() == Kind::Kill && e.health_before < 100 {
            s += &format!(", from {} health", e.health_before);
        } else if e.kind() == Kind::Damage && e.health_after > 0 {
            s += &format!(", {} health left", e.health_after);
        }
        out.push(s);
    }
    if let Some(s) = e.opening.as_ref().and_then(stance) {
        out.push(format!("shooter {s}"));
    }
    if let Some(b) = &e.target_blind {
        out.push(format!("target {}", blind(r, b)));
    }
    // Only a shooter still blind is worth telling, and not of a grenade's thrower.
    if let Some(b) = e.player_blind.as_ref().filter(|b| e.opening.is_some() && secs(&b.before) <= secs(&b.duration)) {
        out.push(format!("shooter {}", blind(r, b)));
    }
    out
}

/// "blinded by joninha 1.9 s earlier", or that it had just worn off.
fn blind(r: &pb::GetRoundResponse, b: &pb::round_event::Blind) -> String {
    let (before, long) = (secs(&b.before), secs(&b.duration));
    let by = who(r, b.thrower_steam_id);
    if before <= long {
        format!("blinded by {by} {before:.1} s earlier")
    } else {
        format!("blinded by {by} until {:.1} s earlier", before - long)
    }
}

/// How the shooter moved at the opening shot.
fn stance(s: &pb::FirstShot) -> Option<&'static str> {
    if !s.on_ground {
        return Some("in the air");
    }
    let speed = s.speed?;
    Some(match (s.crouched, speed) {
        (true, v) if v < STILL => "crouched",
        (true, _) => "crouched and moving",
        (false, v) if v < STILL => "standing still",
        (false, v) if v < s.max_speed * 0.34 => "moving slowly",
        _ => "on the move",
    })
}

/// The event feed, in the round's panel.
pub fn events<'a, M: 'a>(r: &'a pb::GetRoundResponse) -> Element<'a, M> {
    let mut list = column![].spacing(1);
    for e in &r.events {
        let t = secs(&e.time_in_round) as i64;
        let icon = match e.kind() {
            Kind::BombPlanted | Kind::BombExploded => "ui_bomb",
            Kind::BombDefused => "ui_defused",
            _ => e.weapon.as_str(),
        };
        let kill = e.kind() == Kind::Kill;
        let tint = if kill { style::TEXT } else { style::MUTED };
        let icon: Element<'a, M> = if crate::weaponicons::has(icon) { crate::weaponicons::view(icon, 44.0, 15.0, tint) } else { text("").into() };
        let line = row![
                text(format!("{}:{:02}", t / 60, t % 60)).size(NOTE_SIZE).color(style::MUTED).width(32),
                container(icon).center_x(52),
                container(sentence(r, e, 14.0)).width(Length::FillPortion(2)),
                text(details(r, e).join(" · ")).size(NOTE_SIZE).color(style::SOFT).width(Length::FillPortion(3)),
            ]
            .spacing(10)
            .align_y(Alignment::Center);
        let line = container(line).padding([2, 6]);
        // Kills stand out: they're what the round turned on.
        list = list.push(if kill { line.style(|_: &iced::Theme| container::Style { background: Some(Color { a: 0.05, ..Color::WHITE }.into()), border: iced::border::rounded(4), ..Default::default() }) } else { line });
    }
    if r.events.is_empty() {
        list = list.push(text("Nothing recorded in this round.").color(style::MUTED));
    }
    list.width(Length::Fill).into()
}

/// A round's detail in `width`: the kill feed, then each player's money and equipment, beside it
/// when `wide`.
pub fn view<'a, M: 'a>(r: &'a pb::GetRoundResponse, me: u64, wide: bool, width: f32) -> Element<'a, M> {
    // The table's icons need the rest in a narrower window.
    let feed_width = if wide { (width * 0.37).max(410.0) } else { width };
    let mut feed = column![text("Kills").size(13).color(style::MUTED)].spacing(4);
    if r.kills.is_empty() {
        feed = feed.push(text("No kills recorded in this round.").color(style::MUTED));
    }
    for (i, k) in r.kills.iter().enumerate() {
        feed = feed.push(kill(r, i, k, feed_width));
    }

    let cols: [(&str, u16); 8] = [("Player", 5), ("K", 1), ("Dmg", 1), ("Swing", 2), ("Start $", 2), ("Spent", 2), ("Value", 2), ("Loadout", 8)];
    let header = row(cols.iter().map(|&(l, w)| text(l).size(12).color(style::MUTED).width(Length::FillPortion(w)).into())).spacing(8);
    let mut table = column![header].spacing(3);
    let mut players: Vec<&pb::RoundPlayer> = r.players.iter().collect();
    players.sort_by_key(|p| (p.side() != pb::Side::Ct, std::cmp::Reverse(p.kills)));
    for p in players {
        let e = p.economy.clone().unwrap_or_default();
        // The slots line up from row to row: gun, pistol, armor and kit, grenades.
        let slot = |w: &str, width: f32| -> Element<'a, M> {
            let e: Element<'a, M> = if w.is_empty() { text("").into() } else { weapon(w, width, 16.0) };
            container(e).width(width).into()
        };
        let mut loadout = row![
            slot(&e.primary_weapon, 54.0),
            slot(&e.secondary_weapon, 34.0),
            slot(if e.helmet { "helmet" } else if e.armor { "kevlar" } else { "" }, 18.0),
            slot(if e.defuse_kit { "defuser" } else { "" }, 18.0),
        ]
        .spacing(8)
        .align_y(Alignment::Center);
        for g in &e.grenades {
            loadout = loadout.push(weapon(g, 12.0, 16.0));
        }
        // Without CS2's icons, the names on one text that wraps.
        let guns = [&e.primary_weapon, &e.secondary_weapon].into_iter().filter(|w| !w.is_empty());
        let items: Vec<&String> = guns.chain(&e.grenades).collect();
        let loadout: Element<'a, M> = if items.iter().all(|w| crate::weaponicons::has(w)) {
            loadout.into()
        } else {
            let mut names: Vec<String> = items.into_iter().map(|w| format::weapon(w)).collect();
            names.extend([(e.helmet, "helmet"), (e.armor && !e.helmet, "armor"), (e.defuse_kit, "kit")].into_iter().filter(|x| x.0).map(|x| x.1.to_string()));
            text(names.join(", ")).size(12).color(style::MUTED).into()
        };
        let money = |v: i32| format!("${}", format::thousands(v));
        let spent = if e.spent_on_teammates > 0 {
            format!("{} ({} for team)", money(e.money_spent), money(e.spent_on_teammates))
        } else {
            money(e.money_spent)
        };
        let has_economy = p.economy.is_some();
        let cell = |s: String, w: u16| text(s).size(14).width(Length::FillPortion(w));
        let mut who = text(format!("{}{}", name(r, p.steam_id), if p.survived { "" } else { " ✝" })).wrapping(text::Wrapping::None).size(14).color(side_color(r, p.steam_id));
        if p.steam_id == me {
            who = who.font(style::BARLOW).size(16);
        }
        table = table.push(
            row![
                container(who).width(Length::FillPortion(5)).clip(true),
                cell(p.kills.to_string(), 1),
                cell(p.damage.to_string(), 1),
                text(format::swing(p.swing_pct)).size(14).color(format::swing_color(p.swing_pct)).width(Length::FillPortion(2)),
                cell(if has_economy { money(e.money_at_start) } else { "–".into() }, 2),
                cell(if has_economy { spent } else { "–".into() }, 2),
                cell(if has_economy { money(e.equipment_value) } else { "–".into() }, 2),
                container(if has_economy { loadout } else { Element::from(text("not recorded").size(12).color(style::MUTED)) }).width(Length::FillPortion(8)),
            ]
            .spacing(8)
            .align_y(Alignment::Center),
        );
    }
    let body: Element<'a, M> = if wide { row![feed.width(feed_width), table.width(Length::Fill)].spacing(24).into() } else { column![feed, table].spacing(10).into() };
    container(
        column![
            body,
            text("✝ died in the round · money and loadout as of the end of the buy period").size(12).color(style::MUTED),
        ]
        .spacing(10),
    )
    .width(Length::Fill)
    .into()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn details_tell_how() {
        let ms = |n: i64| Some(prost_types::Duration { seconds: n / 1000, nanos: (n % 1000 * 1_000_000) as i32 });
        let r = pb::GetRoundResponse::default();
        let mut e = pb::RoundEvent { steam_id: 1, target_steam_id: 2, hits: 3, health_before: 85, hit_groups: vec![2, 2, 1], ..Default::default() };
        e.set_kind(Kind::Kill);
        e.opening = Some(pb::FirstShot { speed: Some(60.0), max_speed: 215.0, on_ground: true, crouched: true, ..Default::default() });
        e.target_blind = Some(pb::round_event::Blind { thrower_steam_id: 1, before: ms(1900), duration: ms(5000) });
        assert_eq!(details(&r, &e), ["3 hits (chest ×2, head), from 85 health", "shooter crouched and moving", "target blinded by 1 1.9 s earlier"]);
        e.target_blind = Some(pb::round_event::Blind { thrower_steam_id: 3, before: ms(3500), duration: ms(3000) });
        assert_eq!(details(&r, &e)[2], "target blinded by 3 until 0.5 s earlier");
    }

    #[test]
    fn only_the_longest_names_give_way() {
        assert_eq!(share_room(&[50.0, 60.0], 200.0), f32::INFINITY);
        assert_eq!(share_room(&[40.0, 200.0, 180.0], 240.0), 100.0);
        assert_eq!(share_room(&[90.0, 90.0], 100.0), 50.0);
    }

    #[test]
    fn long_names_are_cut_to_fit() {
        assert_eq!(cut("Player", 15.0, 200.0), "Player");
        let short = cut("Длинное Имя Игрока", 15.0, 70.0);
        assert!(short.ends_with('…') && short.starts_with('Д') && measure(&short, 15.0) <= 70.0, "{short}");
    }
}
