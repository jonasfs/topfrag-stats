//! Small line icons, drawn here instead of characters such as ▾ and ✕, which come from
//! whatever font has them and look different from one to the next.

use iced::widget::{row, svg, text};
use iced::{Alignment, Color, Element, Theme};

use crate::style;

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Icon {
    Down,
    Up,
    Left,
    Right,
    Close,
    Check,
    Warning,
    /// Opens in the browser.
    External,
    // The settings' menu.
    Sliders,
    Person,
    Folder,
    Archive,
    Info,
    /// What's going on, in the status.
    Sync,
    Download,
    Gear,
    Chart,
    /// Back in time.
    History,
    Offline,
    Pause,
    /// What keeps the user safe.
    Shield,
}

impl Icon {
    fn path(self) -> &'static str {
        match self {
            Icon::Down => "M6 9l6 6 6-6",
            Icon::Up => "M6 15l6-6 6 6",
            Icon::Left => "M15 6l-6 6 6 6",
            Icon::Right => "M9 6l6 6-6 6",
            Icon::Close => "M6 6l12 12M18 6L6 18",
            Icon::Check => "M5 12.5l4.5 4.5L19 7.5",
            Icon::Warning => "M12 4L2.8 20h18.4zM12 10v4.5M12 17.2v.3",
            Icon::External => "M7 17L17 7M9 7h8v8",
            Icon::Sliders => "M4 8h9M19 8h1M4 16h1M11 16h9M16 5.5v5M8 13.5v5",
            Icon::Person => "M12 11.5a3.8 3.8 0 1 0 0-7.6 3.8 3.8 0 0 0 0 7.6zM4.5 20c1.2-3.4 4-5 7.500-5s6.300 1.600 7.500 5",
            Icon::Folder => "M3.500 6.500h6l2 2.500h9v10h-17z",
            Icon::Archive => "M3.500 4.500h17v4.500h-17zM5.500 9v10.500h13V9M10 13h4",
            Icon::Shield => "M12 3l7.500 2.800v5.700c0 4.600-3.100 7.900-7.500 9.500-4.400-1.600-7.500-4.900-7.500-9.500V5.800zM8.700 12l2.400 2.400 4.300-4.500",
            Icon::Sync => "M20 11a8 8 0 0 0-14.300-4L4 9M4 4v5h5M4 13a8 8 0 0 0 14.300 4L20 15M20 20v-5h-5",
            Icon::Download => "M12 4v11M7 10.500l5 5 5-5M5 20h14",
            Icon::Chart => "M4 20h16M6.500 16v-4M12 16V5M17.500 16V9",
            Icon::Gear => "M9.895 5.115L9.939 1.398L14.061 1.398L14.105 5.115L16.910 6.734L20.151 4.915L22.212 8.484L19.015 10.380L19.015 13.620L22.212 15.516L20.151 19.085L16.910 17.266L14.105 18.885L14.061 22.602L9.939 22.602L9.895 18.885L7.090 17.266L3.849 19.085L1.788 15.516L4.985 13.620L4.985 10.380L1.788 8.484L3.849 4.915L7.090 6.734zM12 14.800a2.800 2.800 0 1 0 0-5.600 2.800 2.800 0 0 0 0 5.600z",
            Icon::History => "M3.500 4v5.500H9M4 9.500A8.800 8.800 0 1 1 3.300 13.500M12 7.500V12.500l3.500 2",
            Icon::Offline => "M4 4l16 16M7 9.500a4.500 4.500 0 0 0 .500 9h9M10.500 6.200A5.500 5.500 0 0 1 17.500 11a3.800 3.800 0 0 1 2.800 5.500",
            Icon::Pause => "M9 6v12M15 6v12",
            Icon::Info => "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 11v5M12 7.700v.2",
        }
    }
}

pub fn icon<'a>(i: Icon, size: f32, color: Color) -> svg::Svg<'a, Theme> {
    let source = format!(
        r##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="{}"/></svg>"##,
        i.path()
    );
    svg(svg::Handle::from_memory(source.into_bytes())).width(size).height(size).style(move |_, _| svg::Style { color: Some(color) })
}

/// An icon, if any, in a ring that fills up with how far it is, in percent; without one, the ring stays empty.
pub fn ring<'a>(i: Option<Icon>, percent: Option<f32>, size: f32, color: Color) -> svg::Svg<'a, Theme> {
    const R: f32 = 16.0;
    let around = 2.0 * std::f32::consts::PI * R;
    let done = around * percent.map_or(0.0, |p| p.clamp(3.0, 100.0)) / 100.0;
    let source = format!(
        r##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 36" fill="none"><circle cx="18" cy="18" r="{R}" stroke="{line}" stroke-width="3"/><circle cx="18" cy="18" r="{R}" stroke="{color}" stroke-width="3" stroke-dasharray="{done:.1} {around:.1}" transform="rotate(-90 18 18)"/><g transform="translate(9 9) scale(.75)" stroke="{color}" stroke-width="2.8" stroke-linecap="round" stroke-linejoin="round"><path d="{path}"/></g></svg>"##,
        line = Color::from_rgb8(0x45, 0x52, 0x60),
        path = i.map_or("", Icon::path),
    );
    svg(svg::Handle::from_memory(source.into_bytes())).width(size).height(size)
}

/// The arrow of a dropdown's button.
pub fn arrow<'a>(open: bool) -> svg::Svg<'a, Theme> {
    icon(if open { Icon::Up } else { Icon::Down }, 14.0, style::MUTED)
}

/// Text with an icon before it.
pub fn before<'a, M: 'a>(i: Icon, label: impl text::IntoFragment<'a>, size: f32, color: Color) -> Element<'a, M> {
    row![icon(i, size, color), text(label).size(size).color(color)].spacing(6).align_y(Alignment::Center).into()
}

/// Text with an icon after it.
pub fn after<'a, M: 'a>(label: impl text::IntoFragment<'a>, i: Icon, size: f32, color: Color) -> Element<'a, M> {
    row![text(label).size(size).color(color), icon(i, size, color)].spacing(4).align_y(Alignment::Center).into()
}

/// A column header: `sorted` is the arrow when the list is sorted by it.
pub fn head<'a, M: 'a>(label: &'a str, sorted: Option<Icon>) -> Element<'a, M> {
    match sorted {
        Some(i) => row![text(label).size(13).color(style::TEXT), icon(i, 13.0, style::ACCENT)].spacing(3).align_y(Alignment::Center).into(),
        None => text(label).size(13).color(style::MUTED).into(),
    }
}
