//! Ranks as CS2 shows them: skill group icons and Premier ratings on their tier's background, read
//! by the daemon from the user's CS2 install and kept for the window's life. Without CS2, skill
//! groups show their name and Premier ratings our own plain badge.

use std::collections::HashMap;
use std::sync::{LazyLock, Mutex};

use iced::widget::{container, row, stack, svg, text, tooltip};
use iced::{Alignment, Color, Element, Task};

use crate::client;
use crate::format;
use crate::rpc::pb;
use crate::style;

#[derive(Clone, Copy, PartialEq, Eq, Hash)]
enum Key {
    /// Ladder and level; the CSGO ladder uses the competitive icons.
    Skill(bool, i32),
    /// Premier color tier, one per 5,000 points.
    Premier(i32),
}

/// None: asked for and not available.
static CACHE: LazyLock<Mutex<HashMap<Key, Option<svg::Handle>>>> = LazyLock::new(Default::default);

/// CS2's skill group icons are 32×13 (iced would draw them at that size, not the height asked for).
const SKILL_ASPECT: f32 = 32.0 / 13.0;

/// Barlow Condensed's descent (250 of 1,000 units, ascent 1,000): iced's 1.3 line box is centered on
/// its 1.25 em, so a text box's bottom is this much of the size below the baseline.
const PREMIER_DESCENT: f32 = 0.25;

/// The rating's sizes, of the badge's height: the thousands and the last three digits.
const PREMIER_BIG: f32 = 0.72;
const PREMIER_SMALL: f32 = 0.52;

/// CS2's Premier background is 178×64.
const PREMIER_ASPECT: f32 = 178.0 / 64.0;

fn tier(rating: i32) -> i32 {
    (rating.max(0) / 5_000).min(6)
}

fn key(r: &pb::Rank) -> Option<Key> {
    match r.kind.as_ref()? {
        pb::rank::Kind::Premier(p) if p.rating > 0 => Some(Key::Premier(tier(p.rating))),
        pb::rank::Kind::SkillGroup(g) if (1..=18).contains(&g.level) => {
            Some(Key::Skill(g.ladder() == pb::skill_group::Ladder::Wingman, g.level))
        }
        _ => None,
    }
}

/// Fetches the icons of these ranks that aren't cached yet; `done` is sent once they're in.
pub fn fetch<'a, M: Send + 'static>(ranks: impl IntoIterator<Item = &'a pb::Rank>, done: M) -> Task<M> {
    let missing: Vec<pb::Rank> = {
        let mut cache = CACHE.lock().expect("rank icon cache");
        let mut missing = Vec::new();
        for r in ranks {
            if let Some(k) = key(r) {
                if !cache.contains_key(&k) {
                    cache.insert(k, None);
                    missing.push(r.clone());
                }
            }
        }
        missing
    };
    if missing.is_empty() {
        return Task::none();
    }
    Task::perform(
        async move {
            for rank in missing {
                let Some(k) = key(&rank) else { continue };
                if let Ok(r) = client::matches().get_rank_icon(pb::GetRankIconRequest { rank: Some(rank) }).await {
                    let r = r.into_inner();
                    let svg = match (k, r.tint) {
                        (Key::Premier(t), true) => tint(&with_border(&r.svg), format::premier_color(t * 5_000)),
                        _ => r.svg,
                    };
                    CACHE.lock().expect("rank icon cache").insert(k, Some(svg::Handle::from_memory(svg)));
                }
            }
        },
        move |_| done,
    )
}

/// A rank as CS2 shows it, `height` px tall; None when unranked. `short` names skill groups by their
/// abbreviation when CS2's icon isn't available.
pub fn view<'a, M: 'a>(r: &pb::Rank, height: f32, short: bool) -> Option<Element<'a, M>> {
    let icon = key(r).and_then(|k| CACHE.lock().expect("rank icon cache").get(&k).cloned().flatten());
    match r.kind.as_ref()? {
        pb::rank::Kind::Premier(p) if p.rating > 0 => Some(premier(p.rating, height, icon)),
        pb::rank::Kind::SkillGroup(g) if (1..=18).contains(&g.level) => {
            let name = format::skill_group(g.level, false);
            let shown: Element<'a, M> = match icon {
                Some(h) => svg(h).height(height).width(height * SKILL_ASPECT).into(),
                None => text(format::skill_group(g.level, short)).color(style::SOFT).into(),
            };
            Some(
                tooltip(shown, container(text(name).size(13)).padding([4, 8]).style(style::menu), tooltip::Position::Top)
                    .into(),
            )
        }
        _ => None,
    }
}

/// A Premier rating as CS2 draws it: the tier's color on its slanted background, the thousands large
/// and the last three digits smaller ("15,432").
fn premier<'a, M: 'a>(rating: i32, height: f32, icon: Option<svg::Handle>) -> Element<'a, M> {
    let color = format::premier_color(rating);
    let width = height * PREMIER_ASPECT;
    let bg = svg(icon.unwrap_or_else(|| own_background(color))).width(width).height(height);
    let digits = format::thousands(rating);
    let (big, small) = match digits.rsplit_once(',') {
        Some((big, small)) => (format!("{big},"), small.to_string()),
        None => (digits, String::new()),
    };
    let font = style::PREMIER;
    let (big_size, small_size) = (height * PREMIER_BIG, height * PREMIER_SMALL);
    let mut number = row![text(big).font(font).size(big_size).color(color)].align_y(Alignment::End);
    if !small.is_empty() {
        // Rows line up the bottoms of the text boxes, which sit PREMIER_DESCENT of the size below
        // the baseline: raised by the difference, the small digits share the large ones' baseline
        // (the "20" sat too high).
        let raise = (big_size - small_size) * PREMIER_DESCENT;
        number = number.push(
            container(text(small).font(font).size(small_size).color(color))
                .padding(iced::Padding { bottom: raise, ..Default::default() }),
        );
    }
    // Centered between the panel's slanted edges at mid-height (28 and 172 of 178×64, inside the
    // border), so both sides get the same margin at any size and any number's width.
    let pad = iced::Padding { left: height * 0.5, right: height * 0.16, ..Default::default() };
    stack![bg, container(container(number).center_x(iced::Length::Fill)).width(width).height(height).padding(pad).center_y(height)].into()
}

/// CS2 draws its Premier background in grays and tints it with the tier's color: each color in the
/// SVG ("#6B6A6A", "white") is multiplied by the tier's, keeping the shading.
fn tint(svg: &[u8], c: Color) -> Vec<u8> {
    let Ok(text) = std::str::from_utf8(svg) else { return svg.to_vec() };
    let mul = |v: u8, by: f32| ((v as f32) * by).round() as u8;
    let hex = |r: u8, g: u8, b: u8| format!("#{:02X}{:02X}{:02X}", mul(r, c.r), mul(g, c.g), mul(b, c.b));
    let mut out = String::with_capacity(text.len());
    let mut rest = text;
    while let Some(at) = rest.find('#') {
        out.push_str(&rest[..at]);
        let digits = rest.get(at + 1..at + 7).filter(|d| d.bytes().all(|b| b.is_ascii_hexdigit()));
        let ends = !rest[at + 1..].bytes().nth(6).is_some_and(|b| b.is_ascii_alphanumeric());
        match digits.filter(|_| ends) {
            Some(d) => {
                let ch = |i: usize| u8::from_str_radix(&d[i..i + 2], 16).unwrap_or(0);
                out.push_str(&hex(ch(0), ch(2), ch(4)));
                rest = &rest[at + 7..];
            }
            None => {
                out.push('#');
                rest = &rest[at + 1..];
            }
        }
    }
    out.push_str(rest);
    // After the hex colors, so the new one isn't multiplied twice.
    out.replace("\"white\"", &format!("\"{}\"", hex(255, 255, 255))).into_bytes()
}

/// Outlines the panel of CS2's Premier background in the stripes' gray, so tinting gives it a border
/// in the ribbon's color: CS2's own rim is too thin to see at list size. Only for the 178×64 shape
/// it's drawn for; another shape from a CS2 update is left as it is.
fn with_border(svg: &[u8]) -> Vec<u8> {
    let Ok(text) = std::str::from_utf8(svg) else { return svg.to_vec() };
    let Some(end) = text.rfind("</g>").filter(|_| text.contains(r#"viewBox="0 0 178 64""#)) else {
        return svg.to_vec();
    };
    format!("{}{BORDER}{}", &text[..end], &text[end..]).into_bytes()
}

/// The panel's outline (M178 0H34L22 64H166Z), inset by half the stroke so the clip keeps all of it.
const BORDER: &str =
    r##"<path d="M175.9 1.75H35.45L24.1 62.25H164.55Z" stroke="#E6E6E6" stroke-width="3.5" stroke-linejoin="miter" fill="none"/>"##;

/// Our own badge when CS2's background isn't available: a slanted panel with two stripes.
fn own_background(c: Color) -> svg::Handle {
    static OWN: LazyLock<Mutex<HashMap<[u8; 3], svg::Handle>>> = LazyLock::new(Default::default);
    let rgb = [(c.r * 255.0) as u8, (c.g * 255.0) as u8, (c.b * 255.0) as u8];
    OWN.lock()
        .expect("own badge cache")
        .entry(rgb)
        .or_insert_with(|| {
            let hex = format!("#{:02x}{:02x}{:02x}", rgb[0], rgb[1], rgb[2]);
            let svg = format!(
                r#"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 178 64" preserveAspectRatio="none">
<path d="M12 0H178L166 64H0Z" fill="{hex}" fill-opacity="0.22"/>
<path d="M12 0H20L8 64H0Z" fill="{hex}"/>
<path d="M26 0H31L19 64H14Z" fill="{hex}" fill-opacity="0.6"/>
<path d="M175.9 1.75H13.45L2.1 62.25H164.55Z" stroke="{hex}" stroke-width="3.5" fill="none"/>
</svg>"#
            );
            svg::Handle::from_memory(svg.into_bytes())
        })
        .clone()
}


#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tint_multiplies_colors() {
        let red = Color::from_rgb8(0xff, 0x80, 0x00);
        let svg = br##"<path fill="white"/><stop stop-color="#808080"/><path fill="url(#paint0_linear)"/><x c="#ABCDEF12"/>"##;
        let got = String::from_utf8(tint(svg, red)).unwrap();
        assert_eq!(got, r##"<path fill="#FF8000"/><stop stop-color="#804000"/><path fill="url(#paint0_linear)"/><x c="#ABCDEF12"/>"##);
    }
}
