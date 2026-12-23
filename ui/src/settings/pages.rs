//! What the settings look like: five
//! pages beside a menu, in a centered column. Every setting is one row: its name and what it does on
//! the left, its control on the right; rows that belong together share a card under a heading.

use iced::widget::{button, column, container, pick_list, qr_code, row, scrollable, text, text_input, toggler};

use super::*;
use crate::icons;

/// The widest the menu and the page get, so controls stay near their names on wide windows.
const WIDEST: f32 = 1080.0;
const MENU_W: f32 = 180.0;

fn heading(t: &str) -> Element<'_, Msg> {
    text(t).font(style::BARLOW).size(20).into()
}

fn muted<'a>(t: impl iced::widget::text::IntoFragment<'a>) -> Element<'a, Msg> {
    text(t).size(13).color(style::MUTED).into()
}

/// A setting: its name, what it does (may be empty), and its control.
fn setting<'a>(name: impl iced::widget::text::IntoFragment<'a>, about: impl Into<String>, control: impl Into<Element<'a, Msg>>) -> Element<'a, Msg> {
    let about = about.into();
    let mut left = column![text(name).size(15)].spacing(3).width(Length::Fill);
    if !about.is_empty() {
        left = left.push(muted(about));
    }
    row![left, control.into()].spacing(32).align_y(Alignment::Center).into()
}

/// Rows in one card, a thin line between them, under a heading.
fn group<'a>(name: &'a str, rows: Vec<Element<'a, Msg>>) -> Element<'a, Msg> {
    let mut c = column![];
    for (i, r) in rows.into_iter().enumerate() {
        if i > 0 {
            c = c.push(container(text("")).width(Length::Fill).height(1).style(|_| container::Style::default().background(style::SURFACE_HIGH)));
        }
        c = c.push(container(r).padding([14, 18]).width(Length::Fill));
    }
    column![heading(name), container(c).width(Length::Fill).style(style::card)].spacing(10).into()
}

fn page<'a>(groups: Vec<Element<'a, Msg>>) -> Element<'a, Msg> {
    column(groups).spacing(28).into()
}

/// A row's button.
fn act<'a>(label: &'a str, msg: Option<Msg>) -> Element<'a, Msg> {
    button(text(label).size(14)).on_press_maybe(msg).padding([7, 14]).style(|t, status| match status {
        // On a card, the usual disabled color can't be seen.
        button::Status::Disabled => button::Style { background: Some(style::mix(style::SURFACE, style::SURFACE_HIGH, 0.5).into()), ..style::secondary(t, status) },
        _ => style::secondary(t, status),
    }).into()
}

/// The one thing to do on a card.
fn main_act<'a>(label: &'a str, msg: Option<Msg>) -> Element<'a, Msg> {
    button(text(label).size(14)).on_press_maybe(msg).padding([7, 14]).style(style::primary).into()
}

fn switch<'a>(on: bool, msg: fn(bool) -> Msg) -> Element<'a, Msg> {
    toggler(on).size(20).on_toggle(msg).into()
}

/// How something stands: a dot in the color, and the words.
fn state<'a>(t: impl iced::widget::text::IntoFragment<'a>, color: iced::Color) -> Element<'a, Msg> {
    let dot = container(text("")).width(8).height(8).style(move |_| container::Style {
        background: Some(color.into()),
        border: iced::Border { radius: 4.0.into(), ..Default::default() },
        ..Default::default()
    });
    row![dot, text(t).size(14).color(style::SOFT)].spacing(8).align_y(Alignment::Center).into()
}

impl Settings {
    pub fn view(&self) -> Element<'_, Msg> {
        let menu = column(SECTIONS.iter().map(|&(s, label, icon)| {
            let on = self.section == s;
            let line = row![icons::icon(icon, 16.0, if on { style::ACCENT } else { style::MUTED }), text(label).size(15)].spacing(12).align_y(Alignment::Center);
            button(line).on_press(Msg::Section(s)).padding([9, 12]).width(Length::Fill).style(style::nav(on)).into()
        }))
        .spacing(2)
        .width(MENU_W);
        let mut body = column![].spacing(16);
        let says = |t: &'_ str, color| container(text(t.to_string()).size(14).color(color)).padding([10, 14]).width(Length::Fill).style(style::raised);
        if let Some(n) = &self.note {
            body = body.push(says(n, style::TEXT));
        }
        if let Some(e) = &self.error {
            body = body.push(says(e, style::LOSS_RED));
        }
        body = body.push(match &self.loaded {
            None => text("Loading…").color(style::MUTED).into(),
            Some(l) => match self.section {
                Section::General => self.general(l),
                Section::Steam => self.steam(l),
                Section::Demos => demos(l),
                Section::Backup => self.backup(l),
                Section::About => self.about(l),
            },
        });
        let head = row![
            text("Settings").font(style::BARLOW).size(32).width(Length::Fill),
            button(text("Done").size(15)).on_press(Msg::Done).padding([8, 18]).style(style::primary),
        ]
        .align_y(Alignment::Center);
        let body = scrollable(body.padding(iced::Padding::ZERO.right(16).bottom(24))).direction(style::thin()).style(style::scroll);
        let all = column![head, row![menu, body.height(Length::Fill).width(Length::Fill)].spacing(32)].spacing(20);
        container(container(all).max_width(WIDEST)).center_x(Length::Fill).padding([16, 24]).height(Length::Fill).style(style::page).into()
    }

    fn general<'a>(&'a self, l: &'a Loaded) -> Element<'a, Msg> {
        let you = match &self.picker {
            None => setting(
                l.viewing_as.clone().unwrap_or_else(|| "Nobody yet".into()),
                "The player whose matches and stats TopFrag Stats shows as yours. You can change it any time.",
                act("Change…", Some(Msg::ChangeViewingAs)),
            ),
            Some(p) => column![
                container(p.view().map(Msg::Picker)).height(300),
                row![main_act("Use this player", p.selected().map(|_| Msg::UseViewingAs)), act("Cancel", Some(Msg::Cancel))].spacing(8),
            ]
            .spacing(12)
            .into(),
        };

        let s = &l.status;
        let pause = if s.background_paused {
            let until = s
                .paused_until
                .as_ref()
                .and_then(|t| chrono::DateTime::<chrono::Utc>::from_timestamp(t.seconds, 0))
                .map(|t| format!("Paused until {}", t.with_timezone(&chrono::Local).format("%H:%M")))
                .unwrap_or_else(|| "Paused until you resume it".into());
            setting(until, "No demos are parsed meanwhile.", main_act("Resume now", Some(Msg::Resume)))
        } else {
            setting(
                "Pause parsing",
                "Demos are parsed in the background, also while this window is closed.",
                row![act("1 hour", Some(Msg::Pause(Some(1)))), act("4 hours", Some(Msg::Pause(Some(4)))), act("Until I resume", Some(Msg::Pause(None)))].spacing(8),
            )
        };
        let quit = if self.confirm_quit {
            setting(
                "Quit TopFrag Stats?",
                "Nothing is parsed or downloaded, and there are no notifications, until you open it again.",
                row![main_act("Quit", Some(Msg::ConfirmQuit)), act("Cancel", Some(Msg::Cancel))].spacing(8),
            )
        } else {
            setting("Quit TopFrag Stats", "Closes this window and stops the background work.", act("Quit…", Some(Msg::Quit)))
        };
        let mut background = Vec::new();
        if cfg!(windows) {
            background.push(setting(
                "Start with Windows",
                "In the background, with its tray icon: new matches download and bans are noticed without opening the window.",
                switch(l.settings.start_at_login, Msg::StartAtLogin),
            ));
        }
        background.extend([
            setting(
                "Offline mode",
                "No network requests at all: no Steam data, no automatic downloads and no update checks.",
                switch(l.settings.offline_mode, Msg::Offline),
            ),
            pause,
            quit,
        ]);

        let n = l.settings.notifications.as_ref();
        let notifications = vec![
            setting("New bans", "When a player you played with gets banned.", switch(n.is_some_and(|n| n.new_bans), Msg::NewBans)),
            setting("New versions", "When a new version of TopFrag Stats is out.", switch(n.is_some_and(|n| n.update_available), Msg::NewVersions)),
            muted(if cfg!(windows) {
                "Shown by Windows, also while this window is closed. During a CS2 match they wait until it's over."
            } else {
                "Not shown on Linux yet."
            }),
        ];
        page(vec![group("Viewing as", vec![you]), group("Background", background), group("Notifications", notifications)])
    }

    fn steam<'a>(&'a self, l: &'a Loaded) -> Element<'a, Msg> {
        let offline = l.settings.offline_mode;
        let mut groups = Vec::new();
        if offline {
            groups.push(
                container(
                    row![text("Offline mode is on: TopFrag Stats doesn't contact Steam.").size(14).width(Length::Fill), act("Turn it off", Some(Msg::Offline(false)))]
                        .spacing(16)
                        .align_y(Alignment::Center),
                )
                .padding([12, 18])
                .width(Length::Fill)
                .style(style::warning)
                .into(),
            );
        }

        // The Web API key.
        let (words, color) = match l.key {
            pb::CredentialStatus::Working => ("Working", style::WIN_GREEN),
            pb::CredentialStatus::Unverified => ("Saved, not checked yet", style::T_GOLD),
            pb::CredentialStatus::Invalid => ("Steam refuses this key", style::LOSS_RED),
            _ => ("Not set", style::MUTED),
        };
        let has_key = matches!(l.key, pb::CredentialStatus::Working | pb::CredentialStatus::Unverified | pb::CredentialStatus::Invalid);
        let mut enter = row![
            text_input(if has_key { "Enter a new key to replace it" } else { "32 letters and digits" }, &self.key)
                .style(style::input)
                .on_input(Msg::Key)
                .on_submit(Msg::SaveKey)
                .secure(true)
                .size(14)
                .padding(8),
            main_act("Save", (!self.key.trim().is_empty() && !offline).then_some(Msg::SaveKey)),
        ]
        .spacing(8)
        .align_y(Alignment::Center);
        if has_key {
            enter = enter.push(act("Remove", Some(Msg::RemoveKey)));
        }
        groups.push(group(
            "Steam API key",
            vec![column![setting("Key", "For players' names, avatars and bans, and to find your new matches.", state(words, color)), enter].spacing(12).into()],
        ));

        // Automatic downloads: whose matches, and the login that fetches them.
        let mut accounts: Vec<Element<'a, Msg>> = l
            .accounts
            .iter()
            .map(|a| {
                let name = if a.name.is_empty() { a.steam_id.to_string() } else { a.name.clone() };
                let color = match a.download_status() {
                    pb::linked_account::DownloadStatus::UpToDate | pb::linked_account::DownloadStatus::Downloading => style::WIN_GREEN,
                    _ => style::T_GOLD,
                };
                setting(
                    name,
                    "Its new matches are downloaded, whoever you're viewing as.",
                    row![state(download_status(a.download_status()), color), act("Unlink", Some(Msg::Unlink(a.steam_id)))].spacing(16).align_y(Alignment::Center),
                )
            })
            .collect();
        accounts.push(match &self.linking {
            None => setting(
                if l.accounts.is_empty() { "Link your account" } else { "Link another account" },
                if has_key { "TopFrag Stats downloads its new matches a few minutes after they end." } else { "It needs a Steam API key first." },
                act("Link…", (has_key && !offline).then_some(Msg::AddAccount)),
            ),
            Some((p, auth, share)) => column![
                container(p.view().map(Msg::Picker)).height(220),
                text_input("Game authentication code (AAAA-AAAAA-AAAA)", auth).style(style::input).on_input(Msg::AuthCode).secure(true).size(14).padding(8),
                text_input("Most recent share code (CSGO-xxxxx-…)", share).style(style::input).on_input(Msg::ShareCode).size(14).padding(8),
                row![main_act("Link account", Some(Msg::Link)), act("Cancel", Some(Msg::Cancel))].spacing(8),
            ]
            .spacing(8)
            .into(),
        });
        groups.push(group("Linked accounts", accounts));
        groups.push(group("Download account", vec![self.login(l, offline)]));
        groups.push(group("Match history from Steam", history(&l.history, offline)));
        page(groups)
    }

    /// The Game Coordinator login.
    fn login<'a>(&'a self, l: &'a Loaded, offline: bool) -> Element<'a, Msg> {
        const ABOUT: &str = "TopFrag Stats logs in with it to fetch demos from Valve. With your own account, it also reads your old matches from Steam, but downloads wait while you play CS2. \
            With a secondary account they don't wait.";
        if l.login.status() == pb::CredentialStatus::Working {
            let about = if l.login.is_linked_account { "This is a linked account, so downloads wait while you play CS2 on it." } else { ABOUT };
            return setting(
                l.login.account_name.clone(),
                about,
                row![state("Logged in", style::WIN_GREEN), act("Log out", Some(Msg::LogOut))].spacing(16).align_y(Alignment::Center),
            );
        }
        let name = if l.login.status() == pb::CredentialStatus::Invalid { "The login expired: log in again" } else { "Not logged in" };
        let start = |label| main_act(label, (!offline).then_some(Msg::StartLogin));
        match &self.login {
            Login::Idle => setting(name, ABOUT, start("Log in with a QR code")),
            Login::Failed(why) => setting(why.clone(), ABOUT, start("Try again")),
            Login::Approve => setting("Approve the login in the Steam mobile app", ABOUT, text("")),
            Login::Qr(d) => row![
                container(qr_code(d).cell_size(4)).padding(8).style(|_| container::Style::default().background(iced::Color::WHITE)),
                column![text("Scan this code with the Steam mobile app").size(15), muted("Signed in to the account you want to use here. No password is typed in TopFrag Stats."), muted(ABOUT)]
                    .spacing(8)
                    .width(Length::Fill),
            ]
            .spacing(20)
            .align_y(Alignment::Center)
            .into(),
        }
    }

    fn backup<'a>(&'a self, l: &'a Loaded) -> Element<'a, Msg> {
        let b = l.settings.backup.as_ref();
        let folder = b.map(|b| b.folder.clone()).unwrap_or_default();
        let (days, keep) = b.map(|b| (b.interval_days, b.keep_count)).unwrap_or((7, 4));
        let every: Vec<Every> = choices(&[1, 3, 7, 14, 30], days).into_iter().map(Every).collect();
        let keeps = choices(&(1..=10).collect::<Vec<_>>(), keep);
        let mut rows = vec![
            setting(
                "Back up now",
                "Your stats, names, match groups and settings. Not the demo files, and not your Steam keys.",
                main_act("Back up", (!self.restoring).then_some(Msg::BackupNow)),
            ),
            setting(
                "Automatic backups",
                "",
                pick_list(every, Some(Every(days)), Msg::BackupEvery).style(style::picks).menu_style(style::picks_menu).text_size(14),
            ),
            setting(
                "Automatic backups to keep",
                "Older automatic ones are deleted. Those you make yourself never are.",
                pick_list(keeps, Some(keep), Msg::BackupKeep).style(style::picks).menu_style(style::picks_menu).text_size(14),
            ),
            setting("Folder", folder, act("Change…", Some(Msg::PickBackupFolder))),
        ];
        if !l.backup_error.is_empty() {
            rows.push(text(format!("The last automatic backup failed: {}", l.backup_error)).size(14).color(style::LOSS_RED).into());
        }
        let mut made: Vec<Element<'a, Msg>> = l
            .backups
            .iter()
            .map(|b| {
                let when = b.created_at.as_ref().map(|t| welcome::format_utc(t.seconds)).unwrap_or_default();
                let auto = if b.automatic { " · automatic" } else { "" };
                let about = format!("{} · TopFrag Stats {}{auto}", welcome::size(b.size_bytes), b.app_version);
                if self.confirm_restore.as_deref() == Some(b.id.as_str()) {
                    return setting(
                        format!("Restore {when}?"),
                        "Your current data is backed up first, then replaced by this backup. TopFrag Stats restarts.",
                        row![main_act("Restore", Some(Msg::ConfirmRestore)), act("Cancel", Some(Msg::Cancel))].spacing(8),
                    );
                }
                setting(when, about, act("Restore…", (!self.restoring).then(|| Msg::Restore(b.id.clone()))))
            })
            .collect();
        if made.is_empty() {
            made.push(muted("None yet."));
        }
        page(vec![group("Backups", rows), group("Restore a backup", made)])
    }

    fn about<'a>(&'a self, l: &'a Loaded) -> Element<'a, Msg> {
        let version = version(l, self.checking_update);
        let versions = changelog(include_str!("../../../CHANGELOG.md"));
        let mut news = Vec::new();
        let more = versions.len() > 1;
        for (heading, lines) in versions.into_iter().take(if self.changelog { usize::MAX } else { 1 }) {
            let mut v = column![text(format!("Version {heading}")).size(15)].spacing(5);
            for l in lines {
                v = v.push(match l.strip_prefix("- ") {
                    Some(item) => Element::from(row![text("•").size(14).color(style::MUTED), text(item).size(14).color(style::SOFT).width(Length::Fill)].spacing(8)),
                    None => text(l).size(14).color(style::SOFT).into(),
                });
            }
            news.push(v.into());
        }
        if more {
            news.push(act(if self.changelog { "Show only the latest" } else { "Full changelog" }, Some(Msg::ToggleChangelog)));
        }
        let help = vec![
            setting(
                "Debug file",
                "Every error TopFrag Stats meets, to attach when you report a problem. Never keys, codes or passwords, but it can have folder paths (with your user name) and SteamIDs. It's never sent by itself.",
                act("Show the file", (!l.status.debug_file.is_empty()).then_some(Msg::ShowDebugFile)),
            ),
            setting(
                "Background service",
                client::URL.get().cloned().unwrap_or_default(),
                state(if l.status.version == env!("CARGO_PKG_VERSION") { "Running".to_string() } else { format!("Running, version {}", l.status.version) }, style::WIN_GREEN),
            ),
            setting(
                "Free software",
                "TopFrag Stats is open source, under the GNU GPL version 3: its code is at github.com/jonasfs/topfrag-stats. It's built with Iced, demoinfocs-golang, SQLite, ConnectRPC, SteamKit2, the Inter and Barlow Condensed fonts, and many more.",
                act("Show licenses", licenses_file().map(|_| Msg::ShowLicenses)),
            ),
        ];
        page(vec![group("TopFrag Stats", version), group("What's new", news), group("Help and details", help)])
    }
}

fn demos(l: &Loaded) -> Element<'_, Msg> {
    let mut folders: Vec<Element<'_, Msg>> = l
        .folders
        .iter()
        .map(|f| {
            setting(
                f.path.as_str(),
                format!("{} demos · {}", crate::format::thousands(f.demo_count), welcome::size(f.total_bytes)),
                act("Remove", Some(Msg::RemoveFolder(f.path.clone()))),
            )
        })
        .collect();
    folders.push(setting("Add a folder", "TopFrag Stats watches it for new demos. Removing one keeps its matches and stats.", act("Add…", Some(Msg::AddFolder))));

    let integration = l.status.game.as_ref().and_then(|g| g.integration.clone()).unwrap_or_default();
    let found = !integration.cs2_folder.is_empty();
    let download = match (l.settings.download_folder.is_empty(), found) {
        (false, _) => l.settings.download_folder.clone(),
        (true, true) => "CS2's replays folder".to_string(),
        (true, false) => "Nowhere yet: pick a folder, or CS2's folder".to_string(),
    };
    let cs2 = vec![
        setting("CS2 folder", if found { integration.cs2_folder.clone() } else { "Not found".into() }, act("Change…", Some(Msg::PickCs2Folder))),
        setting("Downloaded demos go to", download, act("Change…", Some(Msg::PickDownloadFolder))),
        if found {
            setting(
                "Let CS2 say when a match ends",
                format!("New matches come sooner, and parsing pauses only during matches. Adds one file to CS2's cfg folder. {}", integration_state(&integration)),
                switch(l.settings.game_integration, Msg::Integration),
            )
        } else {
            setting("Let CS2 say when a match ends", "It needs CS2's folder.", toggler(false).size(20))
        },
    ];
    let workers = [0, 1, 2, 3, 4].map(Workers);
    let parsing = vec![
        setting(
            "Pause while CS is running",
            "So parsing never costs you frames. When CS2 says when a match ends, only during matches.",
            switch(!l.settings.parse_while_cs_running, Msg::PauseWhileCs),
        ),
        setting(
            "Demos parsed at once",
            "Automatic goes by your PC's processor and memory.",
            pick_list(workers, Some(Workers(l.settings.parse_workers)), Msg::Workers).style(style::picks).menu_style(style::picks_menu).text_size(14),
        ),
    ];
    page(vec![group("Demo folders", folders), group("CS2", cs2), group("Parsing", parsing)])
}

/// The version, and the new one when there is one.
fn version(l: &Loaded, checking: bool) -> Vec<Element<'_, Msg>> {
    use pb::update_status::State;
    let here = format!("Version {}", env!("CARGO_PKG_VERSION"));
    let Some(u) = &l.status.update else { return vec![text(here).size(15).into()] };
    let online = !l.settings.offline_mode;
    if matches!(u.state(), State::Unspecified | State::UpToDate) {
        let about = match u.last_checked.as_ref() {
            Some(t) => format!("The latest version. Checked {}.", crate::format::ago(t, chrono::Utc::now())),
            None => "TopFrag Stats looks for a new version every day.".into(),
        };
        return vec![setting(here, about, act(if checking { "Checking…" } else { "Check for updates" }, (!checking && online).then_some(Msg::CheckForUpdate)))];
    }
    let doing = |t: String| -> Element<'_, Msg> { text(t).size(14).color(style::SOFT).into() };
    let (about, control) = match u.state() {
        State::Downloading => ("It installs when the download is done.", doing(format!("Downloading… {}%", u.percent))),
        State::Installing => ("TopFrag Stats closes and opens again by itself.", doing("Installing…".into())),
        _ if u.can_install => ("TopFrag Stats closes for a moment and opens again. Your stats and settings are kept.", main_act("Update now", online.then_some(Msg::InstallUpdate))),
        _ if u.page_url.is_empty() => ("", doing(String::new())),
        _ => ("This copy wasn't installed with the installer, so it's updated by hand.", main_act("Open the download page", Some(Msg::OpenUpdatePage))),
    };
    let mut new = column![row![
        column![text(format!("Version {} is available", u.version)).size(15).color(style::T_GOLD), muted(about)].spacing(3).width(Length::Fill),
        control
    ]
    .spacing(32)
    .align_y(Alignment::Center)]
    .spacing(12);
    if !u.error.is_empty() {
        new = new.push(text(&u.error).size(14).color(style::LOSS_RED));
    }
    if !u.notes.is_empty() {
        new = new.push(text(u.notes.replace("- ", "•  ")).size(14).color(style::SOFT));
    }
    vec![new.into(), text(format!("You have {}", here.to_lowercase())).size(14).color(style::MUTED).into()]
}

/// Steam's match history: matches without their demo.
fn history(h: &pb::GetSteamHistoryResponse, offline: bool) -> Vec<Element<'_, Msg>> {
    use pb::get_steam_history_response::Access;
    const WHAT: &str = "Steam remembers your matches long after their demos are gone. They count in your matches, win rates and teammates; K/D, ADR and the rest still come only from demos.";
    const HOW: &str = "Open steamcommunity.com/my/gcpd/730 in your browser, with Steam in English, and sign in. For each of Premier Matches, Ranked Competitive Matches, \
        Competitive Matches and Wingman Matches, press \u{201c}Load More History\u{201d} as far back as you want and save the page with Ctrl+S.";
    if h.running {
        let r = h.result.unwrap_or_default();
        let reached = h
            .reached
            .as_ref()
            .and_then(|t| chrono::DateTime::<chrono::Utc>::from_timestamp(t.seconds, 0))
            .map(|t| format!(", back to {}", t.with_timezone(&chrono::Local).format("%B %Y")))
            .unwrap_or_default();
        let so_far = format!("{} read, {} new. It goes on in the background: you can close this window or play.", crate::format::thousands(r.matches), crate::format::thousands(r.added));
        return vec![setting(format!("Reading {} matches{reached}…", crate::format::mode_name(h.mode())), so_far, act("Stop", Some(Msg::StopHistory)))];
    }
    let mut rows = Vec::new();
    if h.access() == Access::Ready {
        let done = h.last_finished_at.is_some();
        let when = match h.last_finished_at.as_ref() {
            Some(t) => format!("Last read {}. {WHAT}", crate::format::ago(t, chrono::Utc::now())),
            None => format!("Read by itself once you log in, in about half an hour, in the background. {WHAT}"),
        };
        let (name, label) = if done { ("Your old matches", "Look for new ones") } else { ("Your old matches", "Read them now") };
        rows.push(setting(name, when, act(label, (!offline).then_some(Msg::GetHistory))));
    } else {
        rows.push(setting(
            "Your old matches",
            match h.access() {
                Access::OtherAccount => format!("{WHAT} Steam shows them only to their owner, and the download account isn't the one you're viewing as: import saved pages instead."),
                _ => format!("{WHAT} Log in above with your own account and TopFrag Stats reads them by itself."),
            },
            text(""),
        ));
    }
    if !h.failed.is_empty() {
        rows.push(text(format!("It stopped early: {}. The matches read so far are kept.", h.failed)).size(14).color(style::LOSS_RED).into());
    } else if let Some(r) = h.result.as_ref().filter(|r| r.matches > 0) {
        rows.push(text(history_result(r)).size(14).color(style::SOFT).into());
    }
    rows.push(setting(
        "Import saved pages",
        "",
        row![style::info(HOW), act("Pick files…", Some(Msg::PickHistoryPages))].spacing(12).align_y(Alignment::Center),
    ));
    rows
}
