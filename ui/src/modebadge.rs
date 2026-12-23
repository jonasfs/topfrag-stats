//! What was played, as a badge, in the match's header and the list's rows: CS2's icon of the
//! mode, from the user's install, or for a match from elsewhere a mark of our own, the site's
//! initials on a slanted plate in its color (their logos aren't ours to ship).

use iced::widget::{container, row, stack, svg, text};
use iced::{Alignment, Color, Element};

use crate::rpc::pb;
use crate::{format, style, weaponicons};

/// The icons to fetch (weaponicons::fetch) before drawing badges.
pub const ICONS: [&str; 4] = ["ui_premier", "ui_competitive", "ui_wingman", "ui_casual"];

/// The badge alone, `size` tall; None for a mode without one, or until CS2's icon is in.
pub fn icon<'a, M: 'a>(source: pb::MatchSource, mode: pb::GameMode, size: f32) -> Option<Element<'a, M>> {
    let initials = match source {
        pb::MatchSource::Faceit => Some(("F", "#ff5500")),
        pb::MatchSource::Gamersclub => Some(("GC", "#2f80ed")),
        _ => None,
    };
    if let Some((letters, color)) = initials {
        let plate = format!(
            r##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 22"><path d="M7 2H30L25 20H2Z" fill="{color}" stroke="{color}" stroke-width="3" stroke-linejoin="round"/></svg>"##
        );
        let width = size * 32.0 / 22.0;
        let plate = svg(svg::Handle::from_memory(plate.into_bytes())).width(width).height(size);
        let letters = container(text(letters).font(style::BARLOW).size(size * 0.77).line_height(1.0).color(Color::WHITE)).center_x(width).center_y(size);
        return Some(stack![plate, letters].width(width).height(size).into());
    }
    let icon = match mode {
        pb::GameMode::Premier => ICONS[0],
        pb::GameMode::Competitive => ICONS[1],
        pb::GameMode::Wingman => ICONS[2],
        pb::GameMode::Casual => ICONS[3],
        _ => return None,
    };
    weaponicons::has(icon).then(|| weaponicons::colored(icon, size, size))
}

/// What a badge stands for, and what more there is to say. Premier, Competitive and Wingman are
/// Valve's: only another source is named.
pub fn name(source: pb::MatchSource, mode: pb::GameMode) -> (&'static str, Option<&'static str>) {
    match (source, mode) {
        (pb::MatchSource::Valve | pb::MatchSource::Unknown | pb::MatchSource::Unspecified, mode) => (format::mode_name(mode), None),
        (source, mode @ (pb::GameMode::Wingman | pb::GameMode::Casual)) => (format::source_name(source), Some(format::mode_name(mode))),
        (source, _) => (format::source_name(source), None),
    }
}

/// The badge and `name` beside it; the name alone without one.
pub fn labeled<'a, M: 'a>(source: pb::MatchSource, mode: pb::GameMode, name: &'a str) -> Element<'a, M> {
    let name = text(name).color(style::TEXT);
    match icon(source, mode, 22.0) {
        Some(i) => row![i, name].spacing(8).align_y(Alignment::Center).into(),
        None => name.into(),
    }
}
