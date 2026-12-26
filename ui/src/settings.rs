//! Settings: Profile, Steam, Demos, Background, Backup, Advanced, About. Only settings the
//! daemon acts on are shown: start at login only on Windows, where the service keeps
//! its startup entry, and the port read-only (the daemon listens on the one it was
//! started with).

use std::path::PathBuf;

use iced::task;
use iced::widget::qr_code;
use iced::{Alignment, Element, Length, Task};

use crate::client;
use crate::icons::Icon;
use crate::picker::{self, Picker};
use crate::rpc::pb;
use crate::style;
use crate::wizard::folders::update_settings;
use crate::wizard::{apikey, downloads, welcome};

use pb::start_game_coordinator_login_response::Event as LoginEvent;

mod pages;

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Section {
    General,
    Steam,
    Demos,
    Backup,
    About,
}

const SECTIONS: [(Section, &str, Icon); 5] = [
    (Section::General, "General", Icon::Sliders),
    (Section::Steam, "Steam", Icon::Person),
    (Section::Demos, "Demos", Icon::Folder),
    (Section::Backup, "Backups", Icon::Archive),
    (Section::About, "About", Icon::Info),
];

/// Parse workers: Auto (0) or 1 to 4.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Workers(i32);

impl std::fmt::Display for Workers {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self.0 {
            0 => write!(f, "Automatic"),
            1 => write!(f, "1 at a time"),
            n => write!(f, "{n} at a time"),
        }
    }
}

/// How often automatic backups are made, in days.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Every(i32);

impl std::fmt::Display for Every {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self.0 {
            1 => write!(f, "Every day"),
            7 => write!(f, "Every week"),
            30 => write!(f, "Every month"),
            d if d % 7 == 0 => write!(f, "Every {} weeks", d / 7),
            d => write!(f, "Every {d} days"),
        }
    }
}

/// The choices, plus the current value if it isn't one of them (set before the window offered them).
fn choices(list: &[i32], current: i32) -> Vec<i32> {
    let mut v = list.to_vec();
    if !v.contains(&current) {
        v.push(current);
        v.sort();
    }
    v
}

#[derive(Debug, Clone)]
pub struct Loaded {
    settings: pb::Settings,
    status: pb::GetStatusResponse,
    key: pb::CredentialStatus,
    accounts: Vec<pb::LinkedAccount>,
    login: pb::GetGameCoordinatorLoginResponse,
    history: pb::GetSteamHistoryResponse,
    folders: Vec<pb::DemoFolder>,
    backups: Vec<pb::Backup>,
    /// Why the last automatic backup failed, until one works.
    backup_error: String,
    viewing_as: Option<String>,
}

#[derive(Debug, Clone)]
pub enum Msg {
    Loaded(client::Result<Loaded>),
    Section(Section),
    Done,
    // Profile
    ChangeViewingAs,
    Picker(picker::Msg),
    UseViewingAs,
    ViewingAsSaved(client::Result<u64>),
    // Steam
    Offline(bool),
    Key(String),
    SaveKey,
    KeySaved(client::Result<pb::CredentialStatus>),
    RemoveKey,
    Unlink(u64),
    AddAccount,
    AuthCode(String),
    ShareCode(String),
    Link,
    Linked(client::Result<pb::LinkedAccount>),
    StartLogin,
    Login(client::Result<LoginEvent>),
    LoginEnded,
    LogOut,
    // Steam's match history
    GetHistory,
    StopHistory,
    HistoryStarted(client::Result<()>),
    History(client::Result<pb::GetSteamHistoryResponse>),
    PickHistoryPages,
    HistoryPages(Option<Result<pb::SteamHistoryResult, String>>),
    // Demos
    AddFolder,
    RemoveFolder(String),
    PickDownloadFolder,
    PickCs2Folder,
    Integration(bool),
    // Background
    Pause(Option<u32>),
    Resume,
    Workers(Workers),
    PauseWhileCs(bool),
    StartAtLogin(bool),
    NewBans(bool),
    NewVersions(bool),
    Quit,
    ConfirmQuit,
    QuitDone,
    // Backup
    PickBackupFolder,
    BackupEvery(Every),
    BackupKeep(i32),
    BackupNow,
    Restore(String),
    ConfirmRestore,
    Restored(client::Result<()>),
    Up(bool),
    /// Settings saved or an action done: reload, with a message for the user if any.
    Saved(client::Result<()>, Option<&'static str>),
    Picked(Target, Option<PathBuf>),
    Cancel,
    ShowDebugFile,
    ShowLicenses,
    CheckForUpdate,
    CheckedForUpdate(client::Result<Option<pb::UpdateStatus>>),
    InstallUpdate,
    InstallStarted(client::Result<()>),
    OpenUpdatePage,
    ToggleChangelog,
}

/// What a folder picker is for.
#[derive(Debug, Clone, Copy)]
pub enum Target {
    DemoFolder,
    DownloadFolder,
    Cs2Folder,
    BackupFolder,
}

pub enum Outcome {
    Close,
    /// "Viewing as" changed: the main window starts over from the new player's Home.
    ViewingAs(u64),
    /// The daemon is shutting down (Quit).
    Quit,
}

enum Login {
    Idle,
    Qr(qr_code::Data),
    Approve,
    Failed(String),
}

pub struct Settings {
    section: Section,
    loaded: Option<Loaded>,
    note: Option<String>,
    error: Option<String>,
    picker: Option<Picker>,
    key: String,
    linking: Option<(Picker, String, String)>,
    login: Login,
    login_task: Option<task::Handle>,
    confirm_quit: bool,
    confirm_restore: Option<String>,
    restoring: bool,
    /// Asking for the history import's progress every second.
    following: bool,
    /// "Check for updates" is asking.
    checking_update: bool,
    /// The full changelog is shown (About).
    changelog: bool,
}

impl Settings {
    pub fn new(section: Section) -> (Self, Task<Msg>) {
        let s = Settings {
            section,
            loaded: None,
            note: None,
            error: None,
            picker: None,
            key: String::new(),
            linking: None,
            login: Login::Idle,
            login_task: None,
            confirm_quit: false,
            confirm_restore: None,
            restoring: false,
            following: false, checking_update: false,
            changelog: false,
        };
        (s, load())
    }

    /// The history import's progress, in a second.
    fn follow(&mut self) -> Task<Msg> {
        self.following = true;
        Task::perform(
            async {
                tokio::time::sleep(std::time::Duration::from_secs(1)).await;
                let history = client::steam().get_steam_history(pb::GetSteamHistoryRequest {}).await?.into_inner();
                #[cfg(debug_assertions)]
                let history = shown_history(history);
                Ok(history)
            },
            Msg::History,
        )
    }

    pub fn reload(&self) -> Task<Msg> {
        load()
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Outcome>) {
        let t = match msg {
            Msg::Loaded(Ok(l)) => {
                let running = l.history.running;
                #[cfg(debug_assertions)]
                let l = Loaded { status: shown_update(l.status), ..l };
                self.loaded = Some(l);
                self.error = None;
                if running && !self.following { self.follow() } else { Task::none() }
            }
            Msg::Loaded(Err(e)) => {
                self.error = Some(if e.unreachable() { "Can't reach TopFrag Stats' background service.".into() } else { "Couldn't load the settings.".into() });
                Task::none()
            }
            Msg::Section(s) => {
                self.section = s;
                self.note = None;
                self.confirm_quit = false;
                self.confirm_restore = None;
                Task::none()
            }
            Msg::Done => return (Task::none(), Some(Outcome::Close)),
            Msg::CheckForUpdate => {
                self.checking_update = true;
                self.note = None;
                Task::perform(async { Ok(client::system().check_for_update(pb::CheckForUpdateRequest {}).await?.into_inner().update) }, Msg::CheckedForUpdate)
            }
            Msg::CheckedForUpdate(r) => {
                self.checking_update = false;
                match r {
                    Ok(u) => {
                        if let Some(l) = &mut self.loaded {
                            l.status.update = u;
                        }
                    }
                    Err(_) => self.note = Some("Couldn't check for a new version. Try again later.".into()),
                }
                Task::none()
            }
            Msg::InstallUpdate => {
                self.note = None;
                Task::perform(
                    async {
                        client::system().install_update(pb::InstallUpdateRequest {}).await?;
                        Ok(())
                    },
                    Msg::InstallStarted,
                )
            }
            Msg::InstallStarted(r) => {
                if r.is_err() {
                    self.note = Some("The update couldn't start.".into());
                }
                Task::none()
            }
            Msg::ToggleChangelog => {
                self.changelog = !self.changelog;
                Task::none()
            }
            Msg::OpenUpdatePage => {
                if let Some(u) = self.loaded.as_ref().and_then(|l| l.status.update.as_ref()).filter(|u| u.page_url.starts_with("https://")) {
                    let _ = open::that_detached(&u.page_url);
                }
                Task::none()
            }
            Msg::ShowLicenses => {
                if let Some(p) = licenses_file() {
                    let _ = open::that_detached(p);
                }
                Task::none()
            }
            Msg::ShowDebugFile => {
                crate::debugfile::show();
                Task::none()
            }
            Msg::Cancel => {
                self.picker = None;
                self.linking = None;
                self.confirm_quit = false;
                self.confirm_restore = None;
                Task::none()
            }

            Msg::ChangeViewingAs => {
                let current = self.loaded.as_ref().map(|l| l.settings.viewing_as_steam_id);
                let (p, t) = Picker::new(current);
                self.picker = Some(p);
                t.map(Msg::Picker)
            }
            Msg::Picker(m) => {
                if let Some((p, _, _)) = &mut self.linking {
                    return (p.update(m).map(Msg::Picker), None);
                }
                match &mut self.picker {
                    Some(p) => p.update(m).map(Msg::Picker),
                    None => Task::none(),
                }
            }
            Msg::UseViewingAs => {
                let Some(id) = self.picker.as_ref().and_then(|p| p.selected()).map(|p| p.steam_id) else { return (Task::none(), None) };
                Task::perform(
                    async move {
                        update_settings(pb::Settings { viewing_as_steam_id: id, ..Default::default() }, "viewing_as_steam_id").await?;
                        Ok(id)
                    },
                    Msg::ViewingAsSaved,
                )
            }
            Msg::ViewingAsSaved(Ok(id)) => return (Task::none(), Some(Outcome::ViewingAs(id))),
            Msg::ViewingAsSaved(Err(_)) => {
                self.error = Some("Couldn't save your choice. Try again.".into());
                Task::none()
            }

            Msg::Offline(on) => save(pb::Settings { offline_mode: on, ..Default::default() }, "offline_mode", None),
            Msg::Key(k) => {
                self.key = k;
                Task::none()
            }
            Msg::SaveKey => {
                let key = self.key.trim().to_string();
                Task::perform(
                    async move { Ok(client::steam().set_api_key(pb::SetApiKeyRequest { api_key: key }).await?.into_inner().status()) },
                    Msg::KeySaved,
                )
            }
            Msg::KeySaved(r) => {
                match r {
                    Ok(pb::CredentialStatus::Working) => {
                        self.key.clear();
                        self.note = Some("Key saved and working.".into());
                    }
                    Ok(pb::CredentialStatus::Unverified) => {
                        self.key.clear();
                        self.note = Some("Key saved. Steam couldn't be reached to check it; TopFrag Stats checks it later.".into());
                    }
                    Ok(_) => self.note = Some("Steam didn't accept this key.".into()),
                    Err(e) => self.note = Some(apikey::key_error(&e)),
                }
                load()
            }
            Msg::RemoveKey => Task::perform(
                async {
                    client::steam().clear_api_key(pb::ClearApiKeyRequest {}).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, Some("Key removed.")),
            ),
            Msg::Unlink(id) => Task::perform(
                async move {
                    client::steam().unlink_account(pb::UnlinkAccountRequest { steam_id: id }).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, Some("Account unlinked: its authentication code is deleted.")),
            ),
            Msg::AddAccount => {
                let (p, t) = Picker::new(self.loaded.as_ref().map(|l| l.settings.viewing_as_steam_id));
                self.linking = Some((p, String::new(), String::new()));
                t.map(Msg::Picker)
            }
            Msg::AuthCode(c) => {
                if let Some((_, a, _)) = &mut self.linking {
                    *a = c;
                }
                Task::none()
            }
            Msg::ShareCode(c) => {
                if let Some((_, _, s)) = &mut self.linking {
                    *s = c;
                }
                Task::none()
            }
            Msg::Link => {
                let Some((p, auth, share)) = &self.linking else { return (Task::none(), None) };
                let Some(id) = p.selected().map(|p| p.steam_id) else { return (Task::none(), None) };
                let req = pb::LinkAccountRequest { steam_id: id, auth_code: auth.trim().into(), share_code: share.trim().into() };
                self.note = Some("Checking with Steam…".into());
                Task::perform(
                    async move { Ok(client::steam().link_account(req).await?.into_inner().account.unwrap_or_default()) },
                    Msg::Linked,
                )
            }
            Msg::Linked(Ok(_)) => {
                self.linking = None;
                self.note = Some("Account linked.".into());
                load()
            }
            Msg::Linked(Err(e)) => {
                self.note = Some(downloads::link_error(&e));
                Task::none()
            }
            Msg::StartLogin => {
                let (t, h) = Task::run(downloads::login_stream(), Msg::Login).chain(Task::done(Msg::LoginEnded)).abortable();
                self.login_task = Some(h.abort_on_drop());
                self.login = Login::Idle;
                self.note = Some("Starting the login…".into());
                t
            }
            Msg::Login(Ok(ev)) => {
                self.note = None;
                match ev {
                    LoginEvent::QrChallengeUrl(url) => {
                        self.login = qr_code::Data::new(url).map(Login::Qr).unwrap_or(Login::Failed("Couldn't show the QR code.".into()))
                    }
                    LoginEvent::AwaitingMobileConfirmation(_) => self.login = Login::Approve,
                    LoginEvent::LoggedInAccount(name) => {
                        self.login = Login::Idle;
                        self.note = Some(format!("Logged in as {name}."));
                        return (load(), None);
                    }
                    LoginEvent::Failed(why) => self.login = Login::Failed(format!("The login didn't work: {why}")),
                    LoginEvent::SteamGuardPrompt(_) => self.login = Login::Failed("Steam asked for a code: use the QR code instead.".into()),
                }
                Task::none()
            }
            Msg::Login(Err(e)) => {
                self.login = Login::Failed(downloads::login_error(&e));
                Task::none()
            }
            Msg::LoginEnded => {
                self.login_task = None;
                if matches!(self.login, Login::Qr(_) | Login::Approve) {
                    self.login = Login::Failed("The login was interrupted. Try again.".into());
                }
                Task::none()
            }
            Msg::LogOut => Task::perform(
                async {
                    client::steam().log_out_game_coordinator(pb::LogOutGameCoordinatorRequest {}).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, Some("Logged out: downloads stop until you log in again.")),
            ),

            Msg::GetHistory => Task::perform(
                async {
                    client::steam().start_steam_history(pb::StartSteamHistoryRequest {}).await?;
                    Ok(())
                },
                Msg::HistoryStarted,
            ),
            Msg::HistoryStarted(Ok(())) => {
                self.note = None;
                if self.following { Task::none() } else { self.follow() }
            }
            Msg::HistoryStarted(Err(e)) => {
                self.note = Some(if e.reason == pb::ErrorReason::OfflineMode { "Offline mode is on.".into() } else { "Couldn't start. Try again.".into() });
                load()
            }
            Msg::StopHistory => Task::perform(
                async {
                    client::steam().stop_steam_history(pb::StopSteamHistoryRequest {}).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, None),
            ),
            Msg::History(r) => {
                self.following = false;
                match (r, &mut self.loaded) {
                    (Ok(h), Some(l)) => {
                        l.history = h;
                        if l.history.running { self.follow() } else { Task::none() }
                    }
                    _ => Task::none(),
                }
            }
            Msg::PickHistoryPages => Task::perform(import_pages(), Msg::HistoryPages),
            Msg::HistoryPages(None) => Task::none(),
            Msg::HistoryPages(Some(r)) => {
                self.note = Some(match r {
                    Ok(r) => history_result(&r),
                    Err(why) => why,
                });
                Task::none()
            }

            Msg::AddFolder => pick(Target::DemoFolder, "Choose a folder with demos"),
            Msg::PickDownloadFolder => pick(Target::DownloadFolder, "Choose where downloaded demos go"),
            Msg::PickCs2Folder => pick(Target::Cs2Folder, "Choose the Counter-Strike Global Offensive folder"),
            Msg::PickBackupFolder => pick(Target::BackupFolder, "Choose where backups go"),
            Msg::Picked(_, None) => Task::none(),
            Msg::Picked(target, Some(p)) => {
                let path = p.display().to_string();
                match target {
                    Target::DemoFolder => Task::perform(
                        async move {
                            client::library().add_demo_folder(pb::AddDemoFolderRequest { path }).await?;
                            Ok(())
                        },
                        |r| Msg::Saved(r, Some("Folder added: its demos are read in the background, newest first.")),
                    ),
                    Target::DownloadFolder => save(pb::Settings { download_folder: path, ..Default::default() }, "download_folder", Some("Download folder changed.")),
                    Target::Cs2Folder => save(pb::Settings { cs2_folder: path, ..Default::default() }, "cs2_folder", None),
                    Target::BackupFolder => save(
                        pb::Settings { backup: Some(pb::BackupSettings { folder: path, ..self.loaded.as_ref().and_then(|l| l.settings.backup.clone()).unwrap_or_default() }), ..Default::default() },
                        "backup.folder",
                        Some("Backup folder changed."),
                    ),
                }
            }
            Msg::RemoveFolder(path) => Task::perform(
                async move {
                    client::library().remove_demo_folder(pb::RemoveDemoFolderRequest { path }).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, Some("Folder removed. Its matches and stats stay in the library.")),
            ),
            Msg::Integration(on) => save(pb::Settings { game_integration: on, ..Default::default() }, "game_integration", None),

            Msg::Pause(hours) => Task::perform(
                async move {
                    let resume_at = hours.map(|h| {
                        let t = chrono::Utc::now() + chrono::Duration::hours(h as i64);
                        prost_types::Timestamp { seconds: t.timestamp(), nanos: 0 }
                    });
                    client::system().pause_background_work(pb::PauseBackgroundWorkRequest { resume_at }).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, None),
            ),
            Msg::Resume => Task::perform(
                async {
                    client::system().resume_background_work(pb::ResumeBackgroundWorkRequest {}).await?;
                    Ok(())
                },
                |r| Msg::Saved(r, None),
            ),
            Msg::BackupEvery(Every(days)) => save(
                pb::Settings { backup: Some(pb::BackupSettings { interval_days: days, ..Default::default() }), ..Default::default() },
                "backup.interval_days",
                None,
            ),
            Msg::BackupKeep(keep) => save(
                pb::Settings { backup: Some(pb::BackupSettings { keep_count: keep, ..Default::default() }), ..Default::default() },
                "backup.keep_count",
                None,
            ),
            Msg::Workers(w) => save(pb::Settings { parse_workers: w.0, ..Default::default() }, "parse_workers", None),
            Msg::NewBans(on) => save(
                pb::Settings { notifications: Some(pb::NotificationSettings { new_bans: on, ..Default::default() }), ..Default::default() },
                "notifications.new_bans",
                None,
            ),
            Msg::NewVersions(on) => save(
                pb::Settings { notifications: Some(pb::NotificationSettings { update_available: on, ..Default::default() }), ..Default::default() },
                "notifications.update_available",
                None,
            ),
            Msg::StartAtLogin(on) => save(pb::Settings { start_at_login: on, ..Default::default() }, "start_at_login", None),
            Msg::PauseWhileCs(on) => save(pb::Settings { parse_while_cs_running: !on, ..Default::default() }, "parse_while_cs_running", None),
            Msg::Quit => {
                self.confirm_quit = true;
                Task::none()
            }
            // The window closes once the daemon has the request (it answers before shutting down).
            Msg::ConfirmQuit => Task::perform(
                async {
                    let _ = client::system().shutdown(pb::ShutdownRequest {}).await;
                },
                |_| Msg::QuitDone,
            ),
            Msg::QuitDone => return (Task::none(), Some(Outcome::Quit)),

            Msg::BackupNow => {
                self.note = Some("Backing up…".into());
                Task::perform(
                    async {
                        client::system().create_backup(pb::CreateBackupRequest {}).await?;
                        Ok(())
                    },
                    |r| Msg::Saved(r, Some("Backup made.")),
                )
            }
            Msg::Restore(id) => {
                self.confirm_restore = Some(id);
                Task::none()
            }
            Msg::ConfirmRestore => {
                let Some(id) = self.confirm_restore.take() else { return (Task::none(), None) };
                self.restoring = true;
                self.note = Some("Restoring… TopFrag Stats restarts with the restored data in a moment.".into());
                Task::perform(
                    async move {
                        client::system()
                            .restore_backup(pb::RestoreBackupRequest { source: Some(pb::restore_backup_request::Source::BackupId(id)) })
                            .await?;
                        Ok(())
                    },
                    Msg::Restored,
                )
            }
            Msg::Restored(Err(e)) => {
                self.restoring = false;
                self.note = Some(welcome::restore_error(&e));
                Task::none()
            }
            Msg::Restored(Ok(())) | Msg::Up(false) => wait_until_up(),
            Msg::Up(true) => {
                // The restored data may have another "Viewing as": start over from it.
                self.restoring = false;
                return (
                    Task::perform(
                        async {
                            let s = client::system().get_settings(pb::GetSettingsRequest {}).await?.into_inner();
                            Ok(s.settings.map(|s| s.viewing_as_steam_id).unwrap_or(0))
                        },
                        Msg::ViewingAsSaved,
                    ),
                    None,
                );
            }

            Msg::Saved(r, note) => {
                match r {
                    Ok(()) => self.note = note.map(String::from),
                    Err(e) => {
                        self.note = Some(if e.reason == pb::ErrorReason::OfflineMode {
                            "Offline mode is on.".into()
                        } else if e.code == tonic::Code::NotFound {
                            "That folder isn't there.".into()
                        } else {
                            "Couldn't save that. Try again.".into()
                        })
                    }
                }
                load()
            }
        };
        (t, None)
    }
}

/// Every component's license text, which the installer puts beside the program
/// (installer/licenses/collect.py); none in a development build.
fn licenses_file() -> Option<std::path::PathBuf> {
    let p = std::env::current_exe().ok()?.with_file_name("LICENSES.txt");
    p.is_file().then_some(p)
}

/// Development only: another state of the update (TFPARSER_UI_UPDATE=latest, available, downloading,
/// installing, failed or manual).
#[cfg(debug_assertions)]
pub fn shown_update(mut s: pb::GetStatusResponse) -> pb::GetStatusResponse {
    use pb::update_status::State;
    let Ok(state) = std::env::var("TFPARSER_UI_UPDATE") else { return s };
    let at = Some(prost_types::Timestamp { seconds: chrono::Utc::now().timestamp() - 300, nanos: 0 });
    if let Some(c) = &mut s.steam {
        c.state = pb::steam_connection::State::Unspecified as i32; // offline has no button
    }
    s.update = Some(pb::UpdateStatus {
        state: match state.as_str() {
            "latest" => State::UpToDate,
            "downloading" => State::Downloading,
            "installing" => State::Installing,
            _ => State::Available,
        } as i32,
        version: "0.9.1".into(),
        notes: "- Faster start.\n- Fixed the map chart with few matches.".into(),
        percent: 45,
        error: if state == "failed" { "The update couldn't be downloaded. Check your connection and try again.".into() } else { String::new() },
        last_checked: at,
        can_install: state != "manual",
        page_url: "https://example.com/".into(),
    });
    s
}

/// CHANGELOG.md's versions, newest first: the heading ("0.9.1 (2027-01-05)") and its lines.
fn changelog(md: &'static str) -> Vec<(&'static str, Vec<&'static str>)> {
    let mut out: Vec<(&str, Vec<&str>)> = Vec::new();
    for l in md.lines().map(str::trim) {
        if let Some(h) = l.strip_prefix("## ") {
            out.push((h, Vec::new()));
        } else if let Some((_, lines)) = out.last_mut().filter(|_| !l.is_empty()) {
            lines.push(l);
        }
    }
    out
}

#[cfg(test)]
mod changelog_tests {
    #[test]
    fn reads_versions() {
        let c = super::changelog("# Changelog\n\n## 0.9.1 (2027-01-05)\n\n- One.\n- Two.\n\n## 0.9.0\nFirst.\n");
        assert_eq!(c, [("0.9.1 (2027-01-05)", vec!["- One.", "- Two."]), ("0.9.0", vec!["First."])]);
        let own = super::changelog(include_str!("../../CHANGELOG.md"));
        assert_eq!(own[0].0.split(' ').next(), Some(env!("CARGO_PKG_VERSION")), "the changelog starts with this version");
    }
}

fn integration_state(i: &pb::GameIntegration) -> String {
    use pb::game_integration::State;
    match i.state() {
        State::Ok if i.receiving_events => "Working: CS2 is sending events.".into(),
        State::Ok => "Set up. CS2 sends events once it's running.".into(),
        State::RestartCs2 => "Set up: takes effect the next time CS2 starts.".into(),
        State::Off => "Off.".into(),
        State::Cs2NotFound => "CS2 wasn't found.".into(),
        State::WriteFailed => format!("Couldn't write the file: {}", i.error),
        State::Unspecified => String::new(),
    }
}

fn download_status(s: pb::linked_account::DownloadStatus) -> &'static str {
    use pb::linked_account::DownloadStatus as D;
    match s {
        D::UpToDate => "Up to date",
        D::Downloading => "Downloading…",
        D::AuthCodeInvalid => "Code invalid: link it again",
        D::WaitingForCs2ToClose => "Waiting for CS2 to close",
        D::NoGameCoordinatorLogin => "Needs a download account",
        D::SteamUnreachable => "Steam unreachable",
        D::Unspecified => "",
    }
}

fn save(settings: pb::Settings, path: &'static str, note: Option<&'static str>) -> Task<Msg> {
    Task::perform(update_settings(settings, path), move |r| Msg::Saved(r, note))
}

/// Development only: the card in another state (TFPARSER_UI_HISTORY=ready, running, done or failed).
#[cfg(debug_assertions)]
fn shown_history(h: pb::GetSteamHistoryResponse) -> pb::GetSteamHistoryResponse {
    use pb::get_steam_history_response::Access;
    let Ok(state) = std::env::var("TFPARSER_UI_HISTORY") else { return h };
    let at = |seconds| Some(prost_types::Timestamp { seconds, nanos: 0 });
    pb::GetSteamHistoryResponse {
        access: Access::Ready as i32,
        running: state == "running",
        result: (state != "ready").then_some(pb::SteamHistoryResult { matches: 1964, added: 332, dated: 213 }),
        mode: pb::GameMode::Competitive as i32,
        reached: at(1_614_600_000),
        failed: if state == "failed" { "Steam's website doesn't answer (HTTP 503)".into() } else { String::new() },
        last_finished_at: if state == "done" { at(chrono::Utc::now().timestamp() - 300) } else { None },
    }
}

/// What an import did, in words.
fn history_result(r: &pb::SteamHistoryResult) -> String {
    let matches = |n: i32| if n == 1 { "1 match".to_string() } else { format!("{} matches", crate::format::thousands(n)) };
    let mut s = match r.added {
        0 => format!("{} read, none of them new.", matches(r.matches)),
        n => format!("{} read, {} of them new.", matches(r.matches), crate::format::thousands(n)),
    };
    match r.dated {
        0 => {}
        1 => s.push_str(" 1 demo got its real date."),
        n => s.push_str(&format!(" {} demos got their real date.", crate::format::thousands(n))),
    }
    s
}

/// Lets the user pick saved pages and imports them; None when they picked none.
async fn import_pages() -> Option<Result<pb::SteamHistoryResult, String>> {
    let files = rfd::AsyncFileDialog::new().set_title("Choose the saved pages").add_filter("Web pages", &["htm", "html", "mhtml"]).pick_files().await?;
    let mut all = pb::SteamHistoryResult::default();
    for f in files {
        let name = f.file_name();
        if name.to_lowercase().ends_with(".mhtml") {
            return Some(Err(format!("{name}: save it as \u{201c}Webpage, Complete\u{201d} instead.")));
        }
        let page = f.read().await;
        match client::steam().import_steam_history_page(pb::ImportSteamHistoryPageRequest { page }).await {
            Ok(r) => {
                let r = r.into_inner().result.unwrap_or_default();
                all.matches += r.matches;
                all.added += r.added;
                all.dated += r.dated;
            }
            Err(e) if e.code() == tonic::Code::InvalidArgument => return Some(Err(format!("There are no matches in {name}. Is it a match history page, in English?"))),
            Err(_) => return Some(Err(format!("Couldn't import {name}. Try again."))),
        }
    }
    Some(Ok(all))
}

fn pick(target: Target, title: &'static str) -> Task<Msg> {
    Task::perform(
        async move { rfd::AsyncFileDialog::new().set_title(title).pick_folder().await.map(|f| f.path().to_path_buf()) },
        move |p| Msg::Picked(target, p),
    )
}

fn wait_until_up() -> Task<Msg> {
    Task::perform(
        async {
            tokio::time::sleep(std::time::Duration::from_millis(500)).await;
            client::system().get_status(pb::GetStatusRequest {}).await.is_ok()
        },
        Msg::Up,
    )
}

fn load() -> Task<Msg> {
    Task::perform(
        async {
            let settings = client::system().get_settings(pb::GetSettingsRequest {}).await?.into_inner().settings.unwrap_or_default();
            let status = client::system().get_status(pb::GetStatusRequest {}).await?.into_inner();
            let key = client::steam().get_api_key_status(pb::GetApiKeyStatusRequest {}).await?.into_inner().status();
            let accounts = client::steam().list_linked_accounts(pb::ListLinkedAccountsRequest {}).await?.into_inner().accounts;
            let login = client::steam().get_game_coordinator_login(pb::GetGameCoordinatorLoginRequest {}).await?.into_inner();
            let history = client::steam().get_steam_history(pb::GetSteamHistoryRequest {}).await?.into_inner();
            #[cfg(debug_assertions)]
            let history = shown_history(history);
            let folders = client::library().list_demo_folders(pb::ListDemoFoldersRequest {}).await?.into_inner().folders;
            let pb::ListBackupsResponse { backups, automatic_error: backup_error } =
                client::system().list_backups(pb::ListBackupsRequest {}).await?.into_inner();
            let viewing_as = if settings.viewing_as_steam_id != 0 {
                client::players()
                    .get_player(pb::GetPlayerRequest { steam_id: settings.viewing_as_steam_id })
                    .await
                    .ok()
                    .map(|p| p.into_inner().current_name)
            } else {
                None
            };
            Ok(Loaded { settings, status, key, accounts, login, history, folders, backups, backup_error, viewing_as })
        },
        Msg::Loaded,
    )
}