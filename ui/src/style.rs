//! The look: dark blue-gray surfaces, Inter for text, Barlow Condensed for headings.

use iced::font::{Family, Weight};
use iced::widget::{button, checkbox, container, pick_list, scrollable, svg, text_input};
use iced::{Background, Border, Color, Font, Theme, theme};

pub const INTER: Font = Font::with_name("Inter");
pub const BARLOW: Font = Font {
    family: Family::Name("Barlow Condensed"),
    weight: Weight::Semibold,
    ..Font::DEFAULT
};

/// Premier ratings: a heavy condensed italic in the spirit of CS2's Stratum2 (Valve's licensed font,
/// not ours to use), the headings' family at its boldest so small badges stay readable.
pub const PREMIER: Font = Font {
    family: Family::Name("Barlow Condensed"),
    weight: Weight::ExtraBold,
    style: iced::font::Style::Italic,
    ..Font::DEFAULT
};

pub const BACKGROUND: Color = Color::from_rgb8(0x14, 0x19, 0x1f);
pub const SURFACE: Color = Color::from_rgb8(0x1e, 0x25, 0x2d);
pub const SURFACE_HIGH: Color = Color::from_rgb8(0x27, 0x30, 0x3a);
pub const LINE: Color = Color::from_rgb8(0x33, 0x3d, 0x48);
pub const TEXT: Color = Color::from_rgb8(0xe6, 0xe9, 0xed);
pub const MUTED: Color = Color::from_rgb8(0x8a, 0x96, 0xa3);
/// What's picked or active, and a screen's main action: the logo's orange, a little softer.
/// Never for good or bad, which stay green and red.
pub const ACCENT: Color = Color::from_rgb8(0xff, 0x8a, 0x2b);
/// Links and quiet highlights.
pub const SOFT: Color = Color::from_rgb8(0xc8, 0xd3, 0xe0);
/// The corners of cards, buttons, fields and menus.
pub const RADIUS: f32 = 8.0;
pub const CT_BLUE: Color = Color::from_rgb8(0x5d, 0x79, 0xae);
/// The teams' colors on CS2's own scoreboard (its color-CT and color-T), for the match view.
pub const CT_BRIGHT: Color = Color::from_rgb8(0xb5, 0xd4, 0xee);
pub const T_BRIGHT: Color = Color::from_rgb8(0xea, 0xd1, 0x8a);
pub const T_GOLD: Color = Color::from_rgb8(0xde, 0x9b, 0x35);
pub const WIN_GREEN: Color = Color::from_rgb8(0x4c, 0xaf, 0x50);
pub const LOSS_RED: Color = Color::from_rgb8(0xe0, 0x46, 0x46);
pub const BRAND_RED: Color = Color::from_rgb8(0xd4, 0x10, 0x10);
pub const BRAND_ORANGE: Color = Color::from_rgb8(0xff, 0x7a, 0x00);

pub fn theme() -> Theme {
    Theme::custom(
        "TopFrag Stats",
        theme::Palette {
            background: BACKGROUND,
            text: TEXT,
            primary: ACCENT,
            success: WIN_GREEN,
            warning: T_GOLD,
            danger: LOSS_RED,
        },
    )
}

pub fn page(_: &Theme) -> container::Style {
    container::Style::default().background(BACKGROUND)
}

pub fn card(_: &Theme) -> container::Style {
    container::Style::default()
        .background(SURFACE)
        .border(Border { radius: RADIUS.into(), ..Border::default() })
}

/// A graph's box inside a card: darker than the card, a thin border.
pub fn plot(_: &Theme) -> container::Style {
    container::Style {
        background: Some(BACKGROUND.into()),
        border: iced::Border { color: LINE, width: 1.0, radius: RADIUS.into() },
        ..Default::default()
    }
}

/// A card on a card: menus and notes inside the profile's summary.
pub fn raised(_: &Theme) -> container::Style {
    container::Style::default()
        .background(SURFACE_HIGH)
        .border(Border { radius: RADIUS.into(), ..Border::default() })
}

/// A floating menu (dropdown.rs): lifted off the page by a border and a soft shadow.
pub fn menu(_: &Theme) -> container::Style {
    container::Style {
        background: Some(SURFACE.into()),
        border: Border { color: LINE, width: 1.0, radius: RADIUS.into() },
        shadow: iced::Shadow { color: Color { a: 0.45, ..Color::BLACK }, offset: iced::Vector::new(0.0, 8.0), blur_radius: 20.0 },
        ..Default::default()
    }
}

/// A line of a floating menu; `on` for the picked one.
pub fn menu_item(on: bool) -> impl Fn(&Theme, button::Status) -> button::Style {
    move |_, status| {
        let hovered = matches!(status, button::Status::Hovered | button::Status::Pressed);
        rounded(if hovered { LINE } else if on { SURFACE_HIGH } else { Color::TRANSPARENT }, TEXT)
    }
}

/// A highlighted panel, for warnings such as what skipping a step leaves out.
pub fn warning(_: &Theme) -> container::Style {
    container::Style::default()
        .background(Color { a: 0.10, ..T_GOLD })
        .border(Border { color: Color { a: 0.5, ..T_GOLD }, width: 1.0, radius: RADIUS.into() })
}

fn rounded(background: Color, text: Color) -> button::Style {
    button::Style {
        background: Some(Background::Color(background)),
        text_color: text,
        border: Border { radius: RADIUS.into(), ..Border::default() },
        ..button::Style::default()
    }
}

/// The main action of a screen.
pub fn primary(_: &Theme, status: button::Status) -> button::Style {
    match status {
        button::Status::Hovered | button::Status::Pressed => rounded(mix(ACCENT, Color::WHITE, 0.25), BACKGROUND),
        button::Status::Disabled => rounded(SURFACE_HIGH, MUTED),
        button::Status::Active => rounded(ACCENT, BACKGROUND),
    }
}

pub fn secondary(_: &Theme, status: button::Status) -> button::Style {
    match status {
        button::Status::Hovered | button::Status::Pressed => rounded(LINE, TEXT),
        button::Status::Disabled => rounded(SURFACE, MUTED),
        button::Status::Active => rounded(SURFACE_HIGH, TEXT),
    }
}

/// A button that is picked or open (`on`), or not: tinted, so the solid color stays for actions.
pub fn toggle(on: bool) -> impl Fn(&Theme, button::Status) -> button::Style {
    move |theme, status| {
        if !on {
            return secondary(theme, status);
        }
        let hovered = matches!(status, button::Status::Hovered | button::Status::Pressed);
        let mut s = rounded(mix(SURFACE, ACCENT, if hovered { 0.26 } else { 0.18 }), mix(ACCENT, Color::WHITE, 0.35));
        s.border = Border { color: Color { a: 0.55, ..ACCENT }, width: 1.0, radius: RADIUS.into() };
        s
    }
}

/// A page of the settings' menu: plain until pointed at, tinted when it's the one shown.
pub fn nav(on: bool) -> impl Fn(&Theme, button::Status) -> button::Style {
    move |_, status| {
        let hovered = matches!(status, button::Status::Hovered | button::Status::Pressed);
        let back = if on { mix(BACKGROUND, ACCENT, 0.16) } else if hovered { SURFACE } else { Color::TRANSPARENT };
        rounded(back, if on || hovered { TEXT } else { SOFT })
    }
}

/// A page's tab: plain text, underlined in the accent color when it's the one shown.
pub fn tab<'a, M: Clone + 'a>(label: impl iced::widget::text::IntoFragment<'a>, size: f32, on: bool, msg: M) -> iced::Element<'a, M> {
    let name = button(iced::widget::text(label).size(size)).on_press(msg).padding([7, 2]).style(move |_, status| {
        let hovered = matches!(status, button::Status::Hovered | button::Status::Pressed);
        button::Style { text_color: if on || hovered { TEXT } else { MUTED }, ..button::Style::default() }
    });
    let line = container(iced::widget::Space::new().width(iced::Length::Fill).height(2)).style(move |_| container::Style {
        background: on.then_some(ACCENT.into()),
        border: Border { radius: 1.0.into(), ..Border::default() },
        ..Default::default()
    });
    iced::widget::column![name, line].width(iced::Length::Shrink).into()
}

/// A text field.
pub fn input(_: &Theme, status: text_input::Status) -> text_input::Style {
    let color = match status {
        text_input::Status::Focused { .. } => ACCENT,
        text_input::Status::Hovered => MUTED,
        _ => LINE,
    };
    text_input::Style {
        background: BACKGROUND.into(),
        border: Border { color, width: 1.0, radius: RADIUS.into() },
        icon: MUTED,
        placeholder: MUTED,
        value: if status == text_input::Status::Disabled { MUTED } else { TEXT },
        selection: Color { a: 0.35, ..ACCENT },
    }
}

/// A checkbox: filled in the accent color when ticked.
pub fn check(_: &Theme, status: checkbox::Status) -> checkbox::Style {
    let (on, hovered, disabled) = match status {
        checkbox::Status::Active { is_checked } => (is_checked, false, false),
        checkbox::Status::Hovered { is_checked } => (is_checked, true, false),
        checkbox::Status::Disabled { is_checked } => (is_checked, false, true),
    };
    let fill = if disabled { MUTED } else { ACCENT };
    checkbox::Style {
        background: if on { fill.into() } else { Color::TRANSPARENT.into() },
        icon_color: BACKGROUND,
        border: Border { color: if on { fill } else if hovered { TEXT } else { MUTED }, width: 1.0, radius: 4.0.into() },
        text_color: disabled.then_some(MUTED),
    }
}

/// iced's own dropdown, in Settings.
pub fn picks(_: &Theme, status: pick_list::Status) -> pick_list::Style {
    let color = match status {
        pick_list::Status::Opened { .. } => ACCENT,
        pick_list::Status::Hovered => MUTED,
        pick_list::Status::Active => LINE,
    };
    pick_list::Style {
        text_color: TEXT,
        placeholder_color: MUTED,
        handle_color: MUTED,
        background: SURFACE_HIGH.into(),
        border: Border { color, width: 1.0, radius: RADIUS.into() },
    }
}

/// The list of `picks`.
pub fn picks_menu(_: &Theme) -> iced::overlay::menu::Style {
    iced::overlay::menu::Style {
        background: SURFACE.into(),
        border: Border { color: LINE, width: 1.0, radius: RADIUS.into() },
        text_color: TEXT,
        selected_text_color: TEXT,
        selected_background: LINE.into(),
        shadow: iced::Shadow::default(),
    }
}

/// A thin scrollbar.
pub fn thin() -> scrollable::Direction {
    scrollable::Direction::Vertical(scrollable::Scrollbar::new().width(6).scroller_width(6))
}

/// `thin`'s look: only the round handle, lighter under the mouse.
pub fn scroll(theme: &Theme, status: scrollable::Status) -> scrollable::Style {
    let mut s = scrollable::default(theme, status);
    let color = if matches!(status, scrollable::Status::Active { .. }) { LINE } else { MUTED };
    for rail in [&mut s.vertical_rail, &mut s.horizontal_rail] {
        rail.background = None;
        rail.scroller.background = color.into();
        rail.scroller.border.radius = 3.0.into();
    }
    s
}

/// A text-only button, like a link.
pub fn link(_: &Theme, status: button::Status) -> button::Style {
    let color = match status {
        button::Status::Hovered | button::Status::Pressed => TEXT,
        button::Status::Disabled => LINE,
        button::Status::Active => SOFT,
    };
    button::Style { text_color: color, ..button::Style::default() }
}

/// A row in a list the user picks from.
pub fn choice(selected: bool) -> impl Fn(&Theme, button::Status) -> button::Style {
    move |_, status| {
        let background = match (selected, status) {
            (true, _) => SURFACE_HIGH,
            (false, button::Status::Hovered) => Color { a: 0.6, ..SURFACE_HIGH },
            _ => SURFACE,
        };
        let mut s = rounded(background, TEXT);
        if selected {
            s.border = Border { color: ACCENT, width: 1.0, radius: RADIUS.into() };
        }
        s
    }
}

/// TopFrag Stats' own default profile image, for players without a Steam avatar.
pub fn default_avatar() -> svg::Handle {
    static BYTES: &[u8] = include_bytes!("../assets/images/default-avatar.svg");
    svg::Handle::from_memory(BYTES)
}

/// `a` tinted toward `b` by `t` (0 = a, 1 = b).
pub fn mix(a: Color, b: Color, t: f32) -> Color {
    Color { r: a.r + (b.r - a.r) * t, g: a.g + (b.g - a.g) * t, b: a.b + (b.b - a.b) * t, a: a.a }
}

/// A match row's background with a banned player in it: the surface tinted red.
pub const BANNED_TINT: f32 = 0.16;

/// A banned player's badge: "VAC" for a VAC ban, "GAME BAN" for a game ban, with what is known
/// about it in the tooltip. A player with both has a VAC badge. Our own design, not Valve's logo.
pub fn ban_badge<'a, M: 'a>(vac: bool) -> iced::Element<'a, M> {
    let (label, tip) = if vac {
        ("VAC", "VAC ban: Valve's anti-cheat detected cheating. Steam doesn't say in which game.")
    } else {
        ("GAME BAN", "Game ban: given by a game's developer. Steam doesn't say why or in which game, so it may not be Counter-Strike.")
    };
    let badge = container(iced::widget::text(label).size(12).font(BARLOW).color(Color::WHITE))
        .padding([0, 5])
        .style(|_| container::Style {
            background: Some(Background::Color(LOSS_RED)),
            border: Border { radius: 3.0.into(), ..Border::default() },
            ..container::Style::default()
        });
    iced::widget::tooltip(badge, container(iced::widget::text(tip).size(13)).max_width(380).padding(8).style(card), iced::widget::tooltip::Position::Top).into()
}

/// The gray badge of a player unbanned on `day`, with what the ban was in the tooltip.
pub fn unbanned_badge<'a, M: 'a>(vac: bool, day: String) -> iced::Element<'a, M> {
    let badge = container(iced::widget::text("UNBANNED").size(12).font(BARLOW).color(MUTED)).padding([0, 5]).style(|_| container::Style {
        border: Border { color: MUTED, width: 1.0, radius: 3.0.into() },
        ..container::Style::default()
    });
    let tip = format!("Their {} was lifted: noticed on {day}.", if vac { "VAC ban" } else { "game ban" });
    iced::widget::tooltip(badge, container(iced::widget::text(tip).size(13)).max_width(380).padding(8).style(card), iced::widget::tooltip::Position::Top).into()
}

/// A small "i" in a circle that shows `tip` on hover: what a stat means.
pub fn info<'a, M: 'a>(tip: &'a str) -> iced::Element<'a, M> {
    iced::widget::tooltip(
        container(iced::widget::text("i").size(11).font(BARLOW).color(MUTED)).padding([0, 5]).style(|_| container::Style {
            border: Border { color: MUTED, width: 1.0, radius: RADIUS.into() },
            ..container::Style::default()
        }),
        container(iced::widget::text(tip).size(13)).max_width(380).padding(8).style(card),
        iced::widget::tooltip::Position::Top,
    )
    .into()
}

/// What HS deaths means, for its info icons.
pub const HS_DEATHS_TIP: &str = "The share of deaths to an enemy's bullet that were headshots. Grenades, fire, knife, the bomb and team kills don't count. Lower is better: players who move well are harder to headshot.";

/// The aim stats: what each measures, for their info icons. CS2 matches only.
pub const PLACEMENT_TIP: &str = "Crosshair placement: how far the crosshair was from the enemy's head when the game spotted them, in degrees (the median over every time an enemy came into view). Lower is better: a crosshair already where enemies appear. The game marks an enemy spotted about a quarter of a second after they appear, so values are smaller than tools that use the map's walls. Scoped snipers don't count. CS2 matches only.";
pub const HEIGHT_TIP: &str = "Crosshair height: how far above or below the enemy's head the crosshair was when the game spotted them, in degrees (the median, when they appeared within 45° of the crosshair). Lower is better: the crosshair kept at head level. Scoped snipers don't count. CS2 matches only.";
pub const TIME_TO_DAMAGE_TIP: &str = "Time to damage: from the game spotting an enemy to the player's first hit on them, in milliseconds (the median over the times they hit within 2 seconds). Lower is better. The game marks an enemy spotted about a quarter of a second after they appear, so this starts late. Scoped snipers don't count. CS2 matches only.";

/// What round swing means, for its info icons.
pub const SWING_TIP: &str = "Round swing: how much the player changed their team's chance to win each round, on average per round. Kills raise it, deaths lower it, and so do plants and defuses. A kill counts most when it decides the round (an opening duel, a retake, evening a 2v3) and little against an eco or once the round is won or lost. Players who damaged the victim share the kill; a flash assist takes 10%. Computed by TopFrag Stats from your library's rounds, so it won't match HLTV's.";

/// The trade and utility stats' info icons.
pub const MISSED_TRADES_TIP: &str = "A teammate died and their killer survived the next 5 seconds while this player was alive within about 1,000 units of the killer (straight line, so walls aren't taken into account). \"Tried\": they damaged the killer meanwhile, or died to them.";
pub const NO_TRADE_SHARE_TIP: &str = "Share of deaths with teammates alive but none within about 1,500 units of the killer: nobody could trade. Beyond that distance fewer than 4% of deaths get traded. Lower is better.";
pub const OPENINGS_TIP: &str = "The round's first duel, as a share of the rounds played.\nKills: this player got the first kill.\nAttempts: they got it, or were the first to die.";
pub const TRADE_KILLS_TIP: &str = "Avenging a teammate within 5 seconds.\nOpportunities: a teammate died while this player was alive within 1,000 units (about 19 meters) of the killer. One that another teammate avenged first doesn't count.\nAttempts: they killed or damaged the killer, or died to them. The rate is out of the opportunities.\nSuccess: they killed them. The rate is out of the attempts.";
pub const TRADED_DEATHS_TIP: &str = "This player's own deaths, avenged by a teammate within 5 seconds.\nOpportunities: a teammate was alive within 1,000 units (about 19 meters) of the killer.\nAttempts: a teammate killed or damaged the killer, or died to them. The rate is out of the opportunities.\nSuccess: a teammate killed them. The rate is out of the attempts.";
pub const ISOLATED_DEATHS_TIP: &str = "This player's deaths with teammates alive but none within 1,500 units (about 29 meters) of the killer, so nobody could trade. The rate is out of all their deaths. Lower is better.";
pub const CLUTCHES_TIP: &str = "Rounds where this player was the last one alive on their team. 1v2: two enemies were left at that moment. – means they were never in that clutch.";
pub const FLASH_ASSISTS_TIP: &str = "The game's own count: a teammate killed an enemy who was blind from this player's flash.";
pub const TEAM_FLASH_DEATHS_TIP: &str = "Teammates the enemy killed while they were still blind from this player's flash. Lower is better.";
pub const UTILITY_ASSISTS_TIP: &str = "Teammates' kills this player's grenades set up: every flash assist, and any where the enemy was blind from their flash, or was forced off a held position by it and killed within 4 seconds, or was hurt enough by their HE or fire for the finishing hit to kill.";
pub const UNUSED_UTILITY_TIP: &str = "Grenades still held at death. Players who survive keep theirs, so they don't count.";

/// What counter-strafing means, for its info icons.
pub const COUNTER_STRAFING_TIP: &str = "The share of rifle shots fired slow enough to be accurate: below 34% of the weapon's max speed, where moving starts to cost accuracy. Only shots with an enemy in view count, and not fully crouched ones; a shot in the air counts as bad. Higher is better. Same rule as Leetify's.";
