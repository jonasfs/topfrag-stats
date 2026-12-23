//! How values read in the UI: maps, modes, sources, ranks and times.

use chrono::{DateTime, Datelike, Local, Utc};
use iced::Color;

use crate::rpc::pb;
use crate::style;

/// "de_mirage" → "Mirage", "cs_office" → "Office", "workshop/123/de_x" → "X".
pub fn map_name(map: &str) -> String {
    let base = map.rsplit('/').next().unwrap_or(map);
    let base = base.strip_prefix("de_").or_else(|| base.strip_prefix("cs_")).unwrap_or(base);
    let mut out = String::new();
    for (i, part) in base.split('_').enumerate() {
        if i > 0 {
            out.push(' ');
        }
        let mut chars = part.chars();
        if let Some(c) = chars.next() {
            out.extend(c.to_uppercase());
            out.push_str(chars.as_str());
        }
    }
    out
}

pub fn mode_name(m: pb::GameMode) -> &'static str {
    match m {
        pb::GameMode::Premier => "Premier",
        pb::GameMode::Competitive => "Competitive",
        pb::GameMode::Wingman => "Wingman",
        pb::GameMode::Casual => "Casual",
        pb::GameMode::Other => "Other modes",
        pb::GameMode::Unspecified => "Unknown mode",
    }
}

pub fn source_name(s: pb::MatchSource) -> &'static str {
    match s {
        pb::MatchSource::Valve => "Valve matchmaking",
        pb::MatchSource::Faceit => "FACEIT",
        pb::MatchSource::Community => "Community servers",
        pb::MatchSource::Gamersclub => "Gamers Club",
        pb::MatchSource::Unknown | pb::MatchSource::Unspecified => "Unknown source",
    }
}

const SKILL_GROUPS: [(&str, &str); 18] = [
    ("Silver I", "S1"),
    ("Silver II", "S2"),
    ("Silver III", "S3"),
    ("Silver IV", "S4"),
    ("Silver Elite", "SE"),
    ("Silver Elite Master", "SEM"),
    ("Gold Nova I", "GN1"),
    ("Gold Nova II", "GN2"),
    ("Gold Nova III", "GN3"),
    ("Gold Nova Master", "GNM"),
    ("Master Guardian I", "MG1"),
    ("Master Guardian II", "MG2"),
    ("Master Guardian Elite", "MGE"),
    ("Distinguished Master Guardian", "DMG"),
    ("Legendary Eagle", "LE"),
    ("Legendary Eagle Master", "LEM"),
    ("Supreme Master First Class", "SMFC"),
    ("The Global Elite", "GE"),
];

/// A skill group's name (1, Silver I, to 18, The Global Elite), full or short ("MGE").
pub fn skill_group(level: i32, short: bool) -> &'static str {
    let (full, abbr) = SKILL_GROUPS[(level.clamp(1, 18) - 1) as usize];
    if short { abbr } else { full }
}

/// The rank change from this match: "+142" for Premier, "▲"/"▼" for skill groups.
pub fn rank_change(r: &pb::Rank) -> Option<(String, Color)> {
    let color = |n: i32| if n > 0 { style::WIN_GREEN } else { style::LOSS_RED };
    match r.kind.as_ref()? {
        pb::rank::Kind::Premier(p) => p.change.filter(|&c| c != 0).map(|c| (format!("{c:+}"), color(c))),
        pb::rank::Kind::SkillGroup(g) => g
            .change
            .filter(|&c| c != 0)
            .map(|c| ((if c > 0 { "▲" } else { "▼" }).to_string(), color(c))),
    }
}

/// CS2 colors Premier ratings by tier, every 5,000 points.
pub fn premier_color(rating: i32) -> Color {
    match rating {
        ..5_000 => Color::from_rgb8(0xb0, 0xc3, 0xd9),
        ..10_000 => Color::from_rgb8(0x8c, 0xc6, 0xff),
        ..15_000 => Color::from_rgb8(0x6a, 0x7d, 0xff),
        ..20_000 => Color::from_rgb8(0xc1, 0x66, 0xff),
        ..25_000 => Color::from_rgb8(0xf0, 0x3c, 0xff),
        ..30_000 => Color::from_rgb8(0xeb, 0x4b, 0x4b),
        _ => Color::from_rgb8(0xff, 0xd7, 0x00),
    }
}

pub fn thousands(n: i32) -> String {
    let s = n.abs().to_string();
    let mut out = String::new();
    for (i, c) in s.chars().enumerate() {
        if i > 0 && (s.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if n < 0 { format!("-{out}") } else { out }
}

/// When a match was played, from now: "35 min ago", "5h ago", "3 days ago", then the local date.
pub fn ago(t: &prost_types::Timestamp, now: DateTime<Utc>) -> String {
    let Some(at) = DateTime::<Utc>::from_timestamp(t.seconds, 0) else { return String::new() };
    let mins = (now - at).num_minutes().max(0);
    match mins {
        0..60 => format!("{mins} min ago"),
        60..1440 => format!("{}h ago", mins / 60),
        1440..2880 => "yesterday".into(),
        2880..10080 => format!("{} days ago", mins / 1440),
        _ => {
            let local = at.with_timezone(&Local);
            let fmt = if local.year() == now.with_timezone(&Local).year() { "%b %-d" } else { "%b %-d, %Y" };
            local.format(fmt).to_string()
        }
    }
}

pub fn pct(v: Option<f64>) -> String {
    v.map(|v| format!("{v:.0}%")).unwrap_or_else(|| "–".into())
}

/// Round swing in percentage points: "+1.6%", "–" when not computed.
pub fn swing(v: Option<f64>) -> String {
    match v {
        Some(v) if v.abs() < 0.05 => "0.0%".into(),
        Some(v) => format!("{v:+.1}%"),
        None => "–".into(),
    }
}

/// Green above zero, red below, muted at zero or unknown.
pub fn swing_color(v: Option<f64>) -> Color {
    match v {
        Some(v) if v >= 0.05 => crate::style::WIN_GREEN,
        Some(v) if v <= -0.05 => crate::style::LOSS_RED,
        _ => crate::style::MUTED,
    }
}

pub fn ratio(v: Option<f64>) -> String {
    v.map(|v| format!("{v:.2}")).unwrap_or_else(|| "–".into())
}

pub fn whole(v: Option<f64>) -> String {
    v.map(|v| format!("{v:.0}")).unwrap_or_else(|| "–".into())
}

/// A player's name to show in a match: the one used in it, or today's. Some names are only
/// characters nobody can see, which would look like a missing player. U+0E00 and U+1CBC aren't
/// characters at all: a box or nothing, by the font.
pub fn player(n: &pb::PlayerName) -> String {
    let name = if n.in_match.is_empty() { &n.current } else { &n.in_match };
    let unseen = |c: char| {
        c.is_whitespace()
            || c.is_control()
            || matches!(c, '\u{ad}' | '\u{e00}' | '\u{1cbc}' | '\u{34f}' | '\u{61c}' | '\u{115f}' | '\u{1160}' | '\u{17b4}' | '\u{17b5}' | '\u{180b}'..='\u{180f}' | '\u{200b}'..='\u{200f}'
                | '\u{202a}'..='\u{202e}' | '\u{2060}'..='\u{206f}' | '\u{2800}' | '\u{3164}' | '\u{fe00}'..='\u{fe0f}' | '\u{feff}' | '\u{ffa0}' | '\u{e0000}'..='\u{e0fff}')
    };
    if !name.is_empty() && name.chars().all(unseen) { "(invisible name)".into() } else { name.clone() }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn invisible_names_say_so() {
        let shown = |s: &str| player(&pb::PlayerName { in_match: s.into(), ..Default::default() });
        assert_eq!(shown("\u{e0021}\u{e0021}"), "(invisible name)");
        assert_eq!(shown("\u{2800} \u{3164}"), "(invisible name)");
        assert_eq!(shown("\u{e00}\u{e00}"), "(invisible name)");
        assert_eq!(shown("x\u{200b}uri"), "x\u{200b}uri");
        assert_eq!(shown(""), "");
    }

    #[test]
    fn names() {
        assert_eq!(map_name("de_mirage"), "Mirage");
        assert_eq!(map_name("cs_office"), "Office");
        assert_eq!(map_name("de_dust2"), "Dust2");
        assert_eq!(map_name("workshop/123/de_cache_b"), "Cache B");
        assert_eq!(thousands(18450), "18,450");
        assert_eq!(thousands(999), "999");
        assert_eq!(thousands(1_000_000), "1,000,000");
    }

    #[test]
    fn times() {
        let now = DateTime::<Utc>::from_timestamp(1_800_000_000, 0).unwrap();
        let at = |secs_ago: i64| prost_types::Timestamp { seconds: 1_800_000_000 - secs_ago, nanos: 0 };
        assert_eq!(ago(&at(120), now), "2 min ago");
        assert_eq!(ago(&at(5 * 3600), now), "5h ago");
        assert_eq!(ago(&at(30 * 3600), now), "yesterday");
        assert_eq!(ago(&at(3 * 86400), now), "3 days ago");
    }
}

/// A weapon or item as CS2 names it in game ("ak47" → "AK-47"); unknown names pass through.
pub fn weapon(w: &str) -> String {
    let w = w.strip_prefix("weapon_").unwrap_or(w);
    let known = match w {
        "ak47" => "AK-47",
        "m4a1" | "m4a4" => "M4A4",
        "m4a1_silencer" | "m4a1_silencer_off" => "M4A1-S",
        "awp" => "AWP",
        "ssg08" => "SSG 08",
        "sg556" => "SG 553",
        "aug" => "AUG",
        "famas" => "FAMAS",
        "galilar" => "Galil AR",
        "g3sg1" => "G3SG1",
        "scar20" => "SCAR-20",
        "mp9" => "MP9",
        "mac10" => "MAC-10",
        "mp7" => "MP7",
        "mp5sd" => "MP5-SD",
        "ump45" => "UMP-45",
        "p90" => "P90",
        "bizon" => "PP-Bizon",
        "nova" => "Nova",
        "xm1014" => "XM1014",
        "mag7" => "MAG-7",
        "sawedoff" => "Sawed-Off",
        "m249" => "M249",
        "negev" => "Negev",
        "glock" => "Glock-18",
        "hkp2000" => "P2000",
        "usp_silencer" | "usp_silencer_off" => "USP-S",
        "p250" => "P250",
        "elite" => "Dual Berettas",
        "fiveseven" => "Five-SeveN",
        "tec9" => "Tec-9",
        "cz75a" => "CZ75-Auto",
        "deagle" => "Desert Eagle",
        "revolver" => "R8 Revolver",
        "taser" => "Zeus x27",
        "hegrenade" => "HE grenade",
        "flashbang" => "flashbang",
        "smokegrenade" => "smoke",
        "molotov" => "molotov",
        "incgrenade" => "incendiary",
        "inferno" => "fire",
        "decoy" => "decoy",
        "c4" | "planted_c4" => "bomb",
        "world" => "the world",
        _ if w.starts_with("knife") || w == "bayonet" => "knife",
        _ => return w.to_string(),
    };
    known.to_string()
}

/// A match's score as "own:opponent", the winning number colored: green when the user's
/// team won, red when it lost; a tie, or a match with no side of the user's, stays plain.
pub fn score<'a, M: 'a>(own: i32, opponent: i32, result: pb::MatchResult, size: f32, font: Option<iced::Font>) -> iced::Element<'a, M> {
    use iced::widget::{row, text};
    let (own_color, opp_color) = match result {
        pb::MatchResult::Win => (Some(style::WIN_GREEN), None),
        pb::MatchResult::Loss => (None, Some(style::LOSS_RED)),
        _ => (None, None),
    };
    let part = |s: String, c: Option<Color>| {
        let mut t = text(s).size(size);
        if let Some(f) = font {
            t = t.font(f);
        }
        if let Some(c) = c {
            t = t.color(c);
        }
        t
    };
    row![part(own.to_string(), own_color), part(":".into(), None), part(opponent.to_string(), opp_color)].into()
}
