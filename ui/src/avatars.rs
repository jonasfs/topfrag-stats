//! Players' avatars, fetched once from the daemon's cache (the UI never asks Steam), kept for
//! the window's life. Players without one get TopFrag Stats' default image.

use std::collections::HashMap;
use std::sync::{LazyLock, Mutex};

use iced::widget::{image, svg};
use iced::{Element, Task};

use crate::client;
use crate::rpc::pb;
use crate::style;

/// None: asked for and not available (yet).
static CACHE: LazyLock<Mutex<HashMap<u64, Option<image::Handle>>>> = LazyLock::new(Default::default);

/// Fetches the avatars of these players that aren't cached yet; `done` is sent once they're in,
/// so the view redraws with them.
pub fn fetch<M: Send + 'static>(ids: impl IntoIterator<Item = u64>, done: M) -> Task<M> {
    let missing: Vec<u64> = {
        let mut cache = CACHE.lock().expect("avatar cache");
        let mut missing = Vec::new();
        for id in ids {
            if id != 0 && !cache.contains_key(&id) {
                cache.insert(id, None);
                missing.push(id);
            }
        }
        missing
    };
    if missing.is_empty() {
        return Task::none();
    }
    Task::perform(
        async move {
            for id in missing {
                if let Ok(r) = client::players().get_avatar(pb::GetAvatarRequest { steam_id: id }).await {
                    let handle = image::Handle::from_bytes(r.into_inner().image);
                    CACHE.lock().expect("avatar cache").insert(id, Some(handle));
                }
            }
        },
        move |_| done,
    )
}

/// Players' Steam data changed: ask again for avatars that weren't available.
pub fn forget_missing() {
    CACHE.lock().expect("avatar cache").retain(|_, h| h.is_some());
}

/// A player's avatar, or the default image.
pub fn view<'a, M: 'a>(id: u64, size: f32) -> Element<'a, M> {
    match CACHE.lock().expect("avatar cache").get(&id).cloned().flatten() {
        Some(h) => image(h).width(size).height(size).border_radius(size / 2.0).into(),
        None => svg(style::default_avatar()).width(size).height(size).into(),
    }
}
