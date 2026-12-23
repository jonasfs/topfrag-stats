//! Renders assets/icon/tfparser.svg into tfparser.ico (16 to 256 px, PNG entries, for the
//! programs, the shortcuts and the installer) and tfparser-256.png (the window's icon).
//! Run after changing the SVG: `cargo run --example make_icon`.

use resvg::{tiny_skia, usvg};

fn main() {
    let dir = concat!(env!("CARGO_MANIFEST_DIR"), "/assets/icon");
    let svg = std::fs::read(format!("{dir}/tfparser.svg")).expect("tfparser.svg");
    let tree = usvg::Tree::from_data(&svg, &usvg::Options::default()).expect("valid SVG");
    let sizes = [16u32, 20, 24, 32, 40, 48, 64, 128, 256];
    let pngs: Vec<Vec<u8>> = sizes
        .iter()
        .map(|&n| {
            let mut pixmap = tiny_skia::Pixmap::new(n, n).unwrap();
            let scale = n as f32 / tree.size().width();
            resvg::render(&tree, tiny_skia::Transform::from_scale(scale, scale), &mut pixmap.as_mut());
            pixmap.encode_png().unwrap()
        })
        .collect();

    // ICO: a 6-byte header, a 16-byte entry per image, then the images (PNG, Vista and later).
    let mut ico = vec![0, 0, 1, 0];
    ico.extend((sizes.len() as u16).to_le_bytes());
    let mut offset = 6 + 16 * sizes.len() as u32;
    for (&n, png) in sizes.iter().zip(&pngs) {
        let side = if n >= 256 { 0 } else { n as u8 };
        ico.extend([side, side, 0, 0]);
        ico.extend(1u16.to_le_bytes()); // planes
        ico.extend(32u16.to_le_bytes()); // bits per pixel
        ico.extend((png.len() as u32).to_le_bytes());
        ico.extend(offset.to_le_bytes());
        offset += png.len() as u32;
    }
    for png in &pngs {
        ico.extend(png);
    }
    std::fs::write(format!("{dir}/tfparser.ico"), ico).unwrap();
    std::fs::write(format!("{dir}/tfparser-256.png"), pngs.last().unwrap()).unwrap();
}
