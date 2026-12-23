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
