//! Weapon icons, read by the daemon from the user's CS2 install and kept for the window's
//! life: white silhouettes, drawn in the text's color. Without one (CS2 not found) the weapon's
//! name stands alone.

use std::collections::HashMap;
use std::sync::{LazyLock, Mutex};

use iced::widget::{Space, svg};
use iced::{Color, Element, Length, Task};

use crate::client;
use crate::rpc::pb;

/// Keyed by CS2 icon name ("ak47"); None: asked for and not available.
static CACHE: LazyLock<Mutex<HashMap<String, Option<svg::Handle>>>> = LazyLock::new(Default::default);

/// Fetches the icons of these weapons that aren't cached yet; `done` is sent once they're in.
pub fn fetch<'a, M: Send + 'static>(weapons: impl IntoIterator<Item = &'a str>, done: M) -> Task<M> {
    let missing: Vec<String> = {
        let mut cache = CACHE.lock().expect("weapon icon cache");
        let mut missing = Vec::new();
        for w in weapons {
            if !w.is_empty() && !cache.contains_key(w) {
                cache.insert(w.to_string(), None);
                missing.push(w.to_string());
            }
        }
        missing
    };
    if missing.is_empty() {
        return Task::none();
    }
    Task::perform(
        async move {
            for weapon in missing {
                if let Ok(r) = client::matches().get_weapon_icon(pb::GetWeaponIconRequest { weapon: weapon.clone() }).await {
                    let handle = svg::Handle::from_memory(r.into_inner().svg);
                    CACHE.lock().expect("weapon icon cache").insert(weapon, Some(handle));
                }
            }
        },
        move |_| done,
    )
}

/// Whether a weapon's icon is in.
pub fn has(weapon: &str) -> bool {
    CACHE.lock().expect("weapon icon cache").get(weapon).is_some_and(Option::is_some)
}

/// A weapon's icon, `height` tall in a `width` box (the icons' widths vary: a pistol is narrow, an
/// AWP long), tinted `color`; an empty box of the same size until it's in or without one.
pub fn view<'a, M: 'a>(weapon: &str, width: f32, height: f32, color: Color) -> Element<'a, M> {
    match CACHE.lock().expect("weapon icon cache").get(weapon).cloned().flatten() {
        Some(h) => svg(h)
            .width(Length::Fixed(width))
            .height(Length::Fixed(height))
            .content_fit(iced::ContentFit::Contain)
            .opacity(color.a) // the tint's own is ignored
            .style(move |_, _| svg::Style { color: Some(color) })
            .into(),
        None => Space::new().width(width).height(height).into(),
    }
}

/// An icon in its own colors (a game mode's badge); an empty box until it's in.
pub fn colored<'a, M: 'a>(icon: &str, width: f32, height: f32) -> Element<'a, M> {
    match CACHE.lock().expect("weapon icon cache").get(icon).cloned().flatten() {
        Some(h) => svg(h).width(Length::Fixed(width)).height(Length::Fixed(height)).content_fit(iced::ContentFit::Contain).into(),
        None => Space::new().width(width).height(height).into(),
    }
}
