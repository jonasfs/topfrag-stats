//! Map badges and loading screenshots, read by the daemon from the user's CS2 install and kept for
//! the window's life. Maps without a badge (CS2 not found, old CSGO maps, workshop maps) show their
//! name instead; without a screenshot, the Maps tab's card has a plain header.

use std::collections::HashMap;
use std::sync::{LazyLock, Mutex};

use iced::widget::{image, svg};
use iced::Task;

use crate::client;
use crate::rpc::pb;

/// Keyed by the map's own name ("de_mirage"); None: asked for and not available.
static CACHE: LazyLock<Mutex<HashMap<String, Option<svg::Handle>>>> = LazyLock::new(Default::default);

fn key(map: &str) -> String {
    map.rsplit(['/', '\\']).next().unwrap_or(map).to_lowercase()
}

/// Fetches the badges of these maps that aren't cached yet; `done` is sent once they're in.
pub fn fetch<'a, M: Send + 'static>(maps: impl IntoIterator<Item = &'a str>, done: M) -> Task<M> {
    let missing: Vec<String> = {
        let mut cache = CACHE.lock().expect("map icon cache");
        let mut missing = Vec::new();
        for map in maps {
            let k = key(map);
            if !k.is_empty() && !cache.contains_key(&k) {
                cache.insert(k.clone(), None);
                missing.push(k);
            }
        }
        missing
    };
    if missing.is_empty() {
        return Task::none();
    }
    Task::perform(
        async move {
            for map in missing {
                if let Ok(r) = client::matches().get_map_icon(pb::GetMapIconRequest { map: map.clone() }).await {
                    let handle = svg::Handle::from_memory(r.into_inner().svg);
                    CACHE.lock().expect("map icon cache").insert(map, Some(handle));
                }
            }
        },
        move |_| done,
    )
}

/// Screenshots, keyed like CACHE; None: asked for and not available.
static IMAGES: LazyLock<Mutex<HashMap<String, Option<image::Handle>>>> = LazyLock::new(Default::default);

/// Fetches the loading screenshots of these maps that aren't cached yet; `done` once they're in.
pub fn fetch_images<'a, M: Send + 'static>(maps: impl IntoIterator<Item = &'a str>, done: M) -> Task<M> {
    let missing: Vec<String> = {
        let mut cache = IMAGES.lock().expect("map image cache");
        let mut missing = Vec::new();
        for k in maps.into_iter().map(key) {
            if !k.is_empty() && !cache.contains_key(&k) {
                cache.insert(k.clone(), None);
                missing.push(k);
            }
        }
        missing
    };
    if missing.is_empty() {
        return Task::none();
    }
    Task::perform(
        async move {
            for map in missing {
                if let Ok(r) = client::matches().get_map_image(pb::GetMapImageRequest { map: map.clone() }).await {
                    let png = r.into_inner().png;
                    let (banner, header, png) =
                        tokio::task::spawn_blocking(move || (fade(&png, BANNER), fade(&png, HEADER), png)).await.unwrap_or_default();
                    if let Some(header) = header {
                        HEADERS.lock().expect("map header cache").insert(map.clone(), header);
                    }
                    if let Some(banner) = banner {
                        BANNERS.lock().expect("map banner cache").insert(map.clone(), banner);
                    }
                    let handle = image::Handle::from_bytes(png);
                    IMAGES.lock().expect("map image cache").insert(map, Some(handle));
                }
            }
        },
        move |_| done,
    )
}

/// A match row's picture: a strip of the screenshot, see-through toward its right end, so it
/// fades into the row's color, also hovered or tinted red. Ready at its own size: drawing the full
/// screenshot that small looks jagged.
static BANNERS: LazyLock<Mutex<HashMap<String, image::Handle>>> = LazyLock::new(Default::default);

/// The strip's size in the row; the picture has twice the pixels, for scaled screens.
pub const BANNER: (f32, f32) = (340.0, 48.0);

/// The same for the match view's header.
static HEADERS: LazyLock<Mutex<HashMap<String, image::Handle>>> = LazyLock::new(Default::default);
pub const HEADER: (f32, f32) = (560.0, 84.0);

pub fn header(map: &str) -> Option<image::Handle> {
    HEADERS.lock().expect("map header cache").get(&key(map)).cloned()
}

fn fade(png: &[u8], size: (f32, f32)) -> Option<image::Handle> {
    let (w, h) = (size.0 as u32 * 2, size.1 as u32 * 2);
    let mut strip = ::image::load_from_memory(png).ok()?.resize_to_fill(w, h, ::image::imageops::FilterType::Triangle).into_rgba8();
    for (x, _, p) in strip.enumerate_pixels_mut() {
        p.0[3] = (opacity(x as f32 / w as f32) * f32::from(p.0[3])) as u8;
    }
    Some(image::Handle::from_rgba(w, h, strip.into_raw()))
}

/// How much of the picture shows at `x` (0 to 1): dim enough for the map's name on the left half,
/// then gone by the end.
fn opacity(x: f32) -> f32 {
    if x < 0.45 { 0.45 - 0.05 * x / 0.45 } else { 0.40 * (1.0 - (x - 0.45) / 0.55).max(0.0) }
}

/// A map's strip for the match list, if it's in.
pub fn banner(map: &str) -> Option<image::Handle> {
    BANNERS.lock().expect("map banner cache").get(&key(map)).cloned()
}

/// A map's loading screenshot, if it's in.
pub fn screenshot(map: &str) -> Option<image::Handle> {
    IMAGES.lock().expect("map image cache").get(&key(map)).cloned().flatten()
}

/// A map's badge, if it's in.
pub fn handle(map: &str) -> Option<svg::Handle> {
    CACHE.lock().expect("map icon cache").get(&key(map)).cloned().flatten()
}

#[cfg(test)]
mod tests {
    use super::{BANNER, fade, opacity};

    #[test]
    fn the_strip_fades_out() {
        let mut png = std::io::Cursor::new(Vec::new());
        ::image::RgbImage::from_pixel(1280, 720, ::image::Rgb([200, 100, 50])).write_to(&mut png, ::image::ImageFormat::Png).expect("a png");
        let Some(iced::widget::image::Handle::Rgba { width, height, pixels, .. }) = fade(png.get_ref(), BANNER) else { panic!("no strip") };
        assert_eq!((width as f32, height as f32), (BANNER.0 * 2.0, BANNER.1 * 2.0));
        let alpha = |x: usize| pixels[x * 4 + 3];
        assert!(alpha(0) > 100 && alpha(width as usize - 1) < 2);
        assert!((1..=100).all(|i| opacity(i as f32 / 100.0) <= opacity((i - 1) as f32 / 100.0) + 1e-4));
        assert!(fade(b"not a png", BANNER).is_none());
    }
}
