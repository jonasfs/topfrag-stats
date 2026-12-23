//! Step 2: the demo folders, with CS2's suggested, and the CS2 integration question.
//! Folders are added on Continue; the daemon starts reading them right away.

use std::path::PathBuf;

use iced::widget::{button, checkbox, column, container, row, text};
use iced::{Alignment, Element, Length, Task};

use super::welcome::size;
use super::{Done, footer, frame};
use crate::client;
use crate::rpc::pb;
use crate::style;

use pb::game_integration::State as Gsi;

#[derive(Debug, Clone)]
pub enum Msg {
    Loaded(client::Result<Loaded>),
    Toggle(usize, bool),
    AddOther,
    Picked(Option<PathBuf>),
    Added(client::Result<()>),
    Remove(String),
    FindCs2,
    Cs2Picked(Option<PathBuf>),
    Integration(bool),
    StartAtLogin(bool),
    Continue,
    Saved(client::Result<()>),
    Back,
}

#[derive(Debug, Clone)]
pub struct Loaded {
    suggested: Vec<pb::SuggestedFolder>,
    watched: Vec<pb::DemoFolder>,
    game: Option<pb::GameStatus>,
    /// The setting now: off for a first install, the backup's after a restore.
    start_at_login: bool,
}

pub struct Folders {
    restored: bool,
    loaded: Option<Loaded>,
    /// Which suggestions are ticked, by index.
    ticked: Vec<bool>,
    integration: bool,
    /// Start at sign-in (Windows): the user's choice, from the setting when loaded.
    start_at_login: bool,
    saving: bool,
    error: Option<String>,
}

impl Folders {
    pub fn new(restored: bool) -> (Self, Task<Msg>) {
        let f = Folders { restored, loaded: None, ticked: Vec::new(), integration: true, start_at_login: false, saving: false, error: None };
        (f, load())
    }

    fn watched(&self, path: &str) -> bool {
        self.loaded.as_ref().is_some_and(|l| l.watched.iter().any(|w| same_path(&w.path, path)))
    }

    fn cs2_found(&self) -> bool {
        self.loaded
            .as_ref()
            .and_then(|l| l.game.as_ref())
            .and_then(|g| g.integration.as_ref())
            .is_some_and(|i| i.state() != Gsi::Cs2NotFound && i.state() != Gsi::Unspecified)
    }

    /// Folders that will be watched after Continue.
    fn chosen(&self) -> usize {
        let Some(l) = &self.loaded else { return 0 };
        let new = l
            .suggested
            .iter()
            .zip(&self.ticked)
            .filter(|(s, t)| **t && !self.watched(&s.path))
            .count();
        l.watched.len() + new
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::Loaded(Ok(l)) => {
                let first = self.loaded.is_none();
                // Tick suggestions with demos the first time; keep the user's choices on reloads.
                if first || self.ticked.len() != l.suggested.len() {
                    self.ticked = l.suggested.iter().map(|s| s.demo_count > 0).collect();
                }
                if first {
                    self.start_at_login = l.start_at_login;
                }
                self.loaded = Some(l);
            }
            Msg::Loaded(Err(e)) => self.error = Some(error(&e)),
            Msg::Toggle(i, on) => {
                if let Some(t) = self.ticked.get_mut(i) {
                    *t = on;
                }
            }
            Msg::AddOther => {
                return (
                    Task::perform(
                        async {
                            rfd::AsyncFileDialog::new()
                                .set_title("Choose a folder with demos")
                                .pick_folder()
                                .await
                                .map(|f| f.path().to_path_buf())
                        },
                        Msg::Picked,
                    ),
                    None,
                );
            }
            Msg::Picked(Some(p)) => {
                let path = p.display().to_string();
                return (
                    Task::perform(
                        async move {
                            client::library().add_demo_folder(pb::AddDemoFolderRequest { path }).await?;
                            Ok(())
                        },
                        Msg::Added,
                    ),
                    None,
                );
            }
            Msg::Picked(None) => {}
            Msg::Added(r) => {
                if let Err(e) = r {
                    self.error = Some(error(&e));
                }
                return (load(), None);
            }
            Msg::Remove(path) => {
                return (
                    Task::perform(
                        async move {
                            client::library().remove_demo_folder(pb::RemoveDemoFolderRequest { path }).await?;
                            Ok(())
                        },
                        Msg::Added,
                    ),
                    None,
                );
            }
            Msg::FindCs2 => {
                return (
                    Task::perform(
                        async {
                            rfd::AsyncFileDialog::new()
                                .set_title("Choose the Counter-Strike Global Offensive folder")
                                .pick_folder()
                                .await
                                .map(|f| f.path().to_path_buf())
                        },
                        Msg::Cs2Picked,
                    ),
                    None,
                );
            }
            Msg::Cs2Picked(Some(p)) => {
                let folder = p.display().to_string();
                return (
                    Task::perform(
                        async move {
                            update_settings(pb::Settings { cs2_folder: folder, ..Default::default() }, "cs2_folder").await
                        },
                        Msg::Added,
                    ),
                    None,
                );
            }
            Msg::Cs2Picked(None) => {}
            Msg::Integration(on) => self.integration = on,
            Msg::StartAtLogin(on) => self.start_at_login = on,
            Msg::Continue => {
                let Some(l) = &self.loaded else { return (Task::none(), None) };
                self.saving = true;
                self.error = None;
                let add: Vec<String> = l
                    .suggested
                    .iter()
                    .zip(&self.ticked)
                    .filter(|(s, t)| **t && !self.watched(&s.path))
                    .map(|(s, _)| s.path.clone())
                    .collect();
                let integration = self.cs2_found().then_some(self.integration);
                let start_at_login = cfg!(windows).then_some(self.start_at_login);
                return (
                    Task::perform(
                        async move {
                            for path in add {
                                client::library().add_demo_folder(pb::AddDemoFolderRequest { path }).await?;
                            }
                            if let Some(on) = integration {
                                update_settings(pb::Settings { game_integration: on, ..Default::default() }, "game_integration")
                                    .await?;
                            }
                            if let Some(on) = start_at_login {
                                update_settings(pb::Settings { start_at_login: on, ..Default::default() }, "start_at_login").await?;
                            }
                            Ok(())
                        },
                        Msg::Saved,
                    ),
                    None,
                );
            }
            Msg::Saved(Ok(())) => return (Task::none(), Some(Done::Next)),
            Msg::Saved(Err(e)) => {
                self.saving = false;
                self.error = Some(error(&e));
            }
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        let mut body = column![].spacing(18);
        if self.restored {
            body = body.push(
                container(
                    text("Your data is restored. Add your demo folders so TopFrag Stats can find the demos again: they're matched by content, without parsing them again.")
                        .size(14),
                )
                .padding(12)
                .width(Length::Fill)
                .style(style::card),
            );
        }
        let Some(l) = &self.loaded else {
            return frame(1, "Where are your demos?", "", text("Looking for demo folders…").color(style::MUTED).into(), footer(Some(Msg::Back), "Continue", None));
        };

        let mut list = column![].spacing(8);
        for (i, s) in l.suggested.iter().enumerate() {
            let watched = self.watched(&s.path);
            let ticked = watched || self.ticked.get(i).copied().unwrap_or(false);
            let detail = format!("{} · {} demos · {}", s.label, s.demo_count, size(s.total_bytes));
            list = list.push(folder_row(
                checkbox(ticked).style(style::check).on_toggle_maybe((!watched).then_some(move |on| Msg::Toggle(i, on))).into(),
                &s.path,
                detail,
                None,
            ));
        }
        for w in l.watched.iter().filter(|w| !l.suggested.iter().any(|s| same_path(&s.path, &w.path))) {
            let detail = if w.demo_count > 0 { format!("{} demos · {}", w.demo_count, size(w.total_bytes)) } else { "Added".into() };
            list = list.push(folder_row(
                checkbox(true).style(style::check).into(),
                &w.path,
                detail,
                Some(Msg::Remove(w.path.clone())),
            ));
        }
        if l.suggested.is_empty() && l.watched.is_empty() {
            list = list.push(text("No demo folders found on this PC. Add the folder where your demos are.").color(style::MUTED));
        }
        body = body.push(list).push(button(text("Add another folder…")).on_press(Msg::AddOther).padding(0).style(style::link));
        body = body.push(self.integration_view());
        if cfg!(windows) {
            body = body.push(self.start_at_login_view());
        }
        if let Some(e) = &self.error {
            body = body.push(text(e).color(style::LOSS_RED));
        }

        let can_continue = !self.saving && self.chosen() > 0;
        frame(
            1,
            "Where are your demos?",
            "TopFrag Stats reads the demos in these folders, newest first, and watches them for new ones. Your demo files are never changed.",
            body.into(),
            footer(Some(Msg::Back), "Continue", can_continue.then_some(Msg::Continue)),
        )
    }

    fn integration_view(&self) -> Element<'_, Msg> {
        let game = self.loaded.as_ref().and_then(|l| l.game.as_ref());
        if !self.cs2_found() {
            return column![
                text("CS2 wasn't found on this PC.").color(style::MUTED),
                button(text("Find CS2…")).on_press(Msg::FindCs2).padding(0).style(style::link),
            ]
            .spacing(4)
            .into();
        }
        let mut col = column![
            checkbox(self.integration).style(style::check)
                .label("Let CS2 tell TopFrag Stats when a match ends (adds one file to CS2's cfg folder)")
                .on_toggle(Msg::Integration),
            text("TopFrag Stats then pauses parsing only while you're in a match, and downloads your new demos right after it ends. It uses CS2's official game state integration.")
                .size(13)
                .color(style::MUTED),
        ]
        .spacing(6);
        if game.is_some_and(|g| g.running) && self.integration {
            col = col.push(text("CS2 is running: this takes effect the next time CS2 starts.").size(13).color(style::T_GOLD));
        }
        container(col).padding(14).width(Length::Fill).style(style::card).into()
    }
}

impl Folders {
    /// Start at sign-in: offered here and in Settings, never turned on by the installer.
    fn start_at_login_view(&self) -> Element<'_, Msg> {
        let col = column![
            checkbox(self.start_at_login).style(style::check).label("Start TopFrag Stats when you sign in to Windows").on_toggle(Msg::StartAtLogin),
            text("It then runs in the background with its icon next to the clock, so new matches download and are read before you open it. You can change this in Settings.")
                .size(13)
                .color(style::MUTED),
        ]
        .spacing(6);
        container(col).padding(14).width(Length::Fill).style(style::card).into()
    }
}

fn folder_row<'a>(check: Element<'a, Msg>, path: &'a str, detail: String, remove: Option<Msg>) -> Element<'a, Msg> {
    let mut r = row![
        check,
        column![text(path), text(detail).size(12).color(style::MUTED)].spacing(2).width(Length::Fill),
    ]
    .spacing(12)
    .align_y(Alignment::Center);
    if let Some(m) = remove {
        r = r.push(button(text("Remove")).on_press(m).padding(0).style(style::link));
    }
    container(r).padding([10, 12]).width(Length::Fill).style(style::card).into()
}

fn load() -> Task<Msg> {
    Task::perform(
        async {
            let suggested = client::library().suggest_demo_folders(pb::SuggestDemoFoldersRequest {}).await?.into_inner().folders;
            let watched = client::library().list_demo_folders(pb::ListDemoFoldersRequest {}).await?.into_inner().folders;
            let status = client::system().get_status(pb::GetStatusRequest {}).await?.into_inner();
            let settings = client::system().get_settings(pb::GetSettingsRequest {}).await?.into_inner().settings;
            Ok(Loaded { suggested, watched, game: status.game, start_at_login: settings.is_some_and(|s| s.start_at_login) })
        },
        Msg::Loaded,
    )
}

pub async fn update_settings(settings: pb::Settings, path: &str) -> client::Result<()> {
    client::system()
        .update_settings(pb::UpdateSettingsRequest {
            settings: Some(settings),
            update_mask: Some(prost_types::FieldMask { paths: vec![path.to_string()] }),
        })
        .await?;
    Ok(())
}

fn error(e: &client::Error) -> String {
    match e.code {
        _ if e.unreachable() => "Can't reach TopFrag Stats' background service.".into(),
        tonic::Code::NotFound => "That folder isn't there anymore.".into(),
        _ => "Something went wrong saving the folders. Try again.".into(),
    }
}

/// Whether two paths name the same folder: Windows paths aren't case-sensitive.
fn same_path(a: &str, b: &str) -> bool {
    if cfg!(windows) { a.eq_ignore_ascii_case(b) } else { a == b }
}
