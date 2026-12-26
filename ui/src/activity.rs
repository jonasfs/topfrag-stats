//! How the status line words what automatic downloads are doing, shared by the window
//! and the tray so both say the same.

use crate::rpc::pb;

/// "Downloading demo… 45%", "Downloading demo 1 of 2… 45%", or "Checking for new matches…";
/// None when downloads are idle.
pub fn downloads(d: Option<&pb::DownloadsStatus>) -> Option<String> {
    let d = d?;
    if d.downloading_index > 0 {
        let which = if d.downloading_count > 1 { format!(" {} of {}", d.downloading_index, d.downloading_count) } else { String::new() };
        let percent = d.downloading_percent.map(|p| format!(" {p}%")).unwrap_or_default();
        return Some(format!("Downloading demo{which}…{percent}"));
    }
    d.checking.then(|| "Checking for new matches…".to_string())
}

/// "Getting Steam history… Mar 2021": how far back it is; None when it isn't being read.
pub fn history(h: Option<&pb::SteamHistoryStatus>) -> Option<String> {
    let back = h?
        .reached
        .as_ref()
        .and_then(|t| chrono::DateTime::<chrono::Utc>::from_timestamp(t.seconds, 0))
        .map(|t| format!(" {}", t.with_timezone(&chrono::Local).format("%b %Y")))
        .unwrap_or_default();
    Some(format!("Getting Steam history…{back}"))
}

/// "New app version 0.9.1", "Updating the app… 45%"; None when there's no new version.
pub fn update(u: Option<&pb::UpdateStatus>) -> Option<String> {
    use pb::update_status::State;
    let u = u?;
    match u.state() {
        State::Available => Some(format!("New app version {}", u.version)),
        State::Downloading => Some(format!("Updating the app… {}%", u.percent)),
        State::Installing => Some("Updating the app…".into()),
        State::Unspecified | State::UpToDate => None,
    }
}

/// "Last checked 23:10", for the status line's tooltip; None before the first check.
pub fn last_checked(d: Option<&pb::DownloadsStatus>) -> Option<String> {
    let t = d?.last_checked.as_ref()?;
    let t = chrono::DateTime::<chrono::Utc>::from_timestamp(t.seconds, 0)?;
    Some(format!("Last checked {}", t.with_timezone(&chrono::Local).format("%H:%M")))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn wording() {
        let d = |checking, index, count, percent| pb::DownloadsStatus {
            checking,
            downloading_index: index,
            downloading_count: count,
            downloading_percent: percent,
            ..Default::default()
        };
        assert_eq!(downloads(None), None);
        assert_eq!(downloads(Some(&d(false, 0, 0, None))), None);
        assert_eq!(downloads(Some(&d(true, 0, 0, None))).as_deref(), Some("Checking for new matches…"));
        assert_eq!(downloads(Some(&d(false, 1, 1, None))).as_deref(), Some("Downloading demo…"));
        assert_eq!(downloads(Some(&d(false, 1, 1, Some(45)))).as_deref(), Some("Downloading demo… 45%"));
        assert_eq!(downloads(Some(&d(true, 2, 3, Some(7)))).as_deref(), Some("Downloading demo 2 of 3… 7%"));
        assert_eq!(history(None), None);
        assert_eq!(history(Some(&pb::SteamHistoryStatus::default())).as_deref(), Some("Getting Steam history…"));
        let reached = Some(prost_types::Timestamp { seconds: 1_615_800_000, nanos: 0 }); // mid-March
        assert_eq!(history(Some(&pb::SteamHistoryStatus { reached, percent: 0 })).as_deref(), Some("Getting Steam history… Mar 2021"));
        assert_eq!(last_checked(Some(&d(false, 0, 0, None))), None);
        let u = |state: pb::update_status::State| pb::UpdateStatus { state: state as i32, version: "0.9.1".into(), percent: 45, ..Default::default() };
        assert_eq!(update(None), None);
        assert_eq!(update(Some(&u(pb::update_status::State::UpToDate))), None);
        assert_eq!(update(Some(&u(pb::update_status::State::Available))).as_deref(), Some("New app version 0.9.1"));
        assert_eq!(update(Some(&u(pb::update_status::State::Downloading))).as_deref(), Some("Updating the app… 45%"));
    }
}
