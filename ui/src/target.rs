//! The window's `--open` argument: a screen to open at start, e.g. a clicked notification's.
//! Shared by the window and the tray, which starts the window with it.
//!
//!     --open player:<SteamID64> | match:<id> | settings:steam|demos|backup

use crate::rpc::pb;
use pb::open_target::Target;

#[allow(dead_code)] // the window only reads it
pub fn to_arg(t: &pb::OpenTarget) -> Option<String> {
    Some(match t.target.as_ref()? {
        Target::SteamId(id) => format!("player:{id}"),
        Target::MatchId(id) => format!("match:{id}"),
        Target::SettingsSection(s) => {
            let name = match pb::SettingsSection::try_from(*s).ok()? {
                pb::SettingsSection::Steam => "steam",
                pb::SettingsSection::Demos => "demos",
                pb::SettingsSection::Backup => "backup",
                pb::SettingsSection::About => "about",
                pb::SettingsSection::Unspecified => return None,
            };
            format!("settings:{name}")
        }
    })
}

#[allow(dead_code)] // the tray only writes it
pub fn parse(arg: &str) -> Option<pb::OpenTarget> {
    let (kind, value) = arg.split_once(':')?;
    let target = match kind {
        "player" => Target::SteamId(value.parse().ok()?),
        "match" if !value.is_empty() => Target::MatchId(value.to_string()),
        "settings" => Target::SettingsSection(
            match value {
                "steam" => pb::SettingsSection::Steam,
                "demos" => pb::SettingsSection::Demos,
                "backup" => pb::SettingsSection::Backup,
                "about" => pb::SettingsSection::About,
                _ => return None,
            } as i32,
        ),
        _ => return None,
    };
    Some(pb::OpenTarget { target: Some(target) })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn round_trip() {
        for arg in ["player:76561198000000001", "match:abc123", "settings:steam", "settings:backup"] {
            let t = parse(arg).unwrap_or_else(|| panic!("{arg} didn't parse"));
            assert_eq!(to_arg(&t).as_deref(), Some(arg));
        }
        for bad in ["", "player:", "player:x", "match:", "settings:other", "profile:1", "player"] {
            assert_eq!(parse(bad), None, "{bad}");
        }
    }
}
