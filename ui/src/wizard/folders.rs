//! The demo folders, with CS2's suggested. Folders are added on Continue; the daemon starts reading
//! them right away.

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
    Continue,
    Saved(client::Result<()>),
    Back,
}

#[derive(Debug, Clone)]
pub struct Loaded {
    suggested: Vec<pb::SuggestedFolder>,
    watched: Vec<pb::DemoFolder>,
    game: Option<pb::GameStatus>,
}

pub struct Folders {
    restored: bool,
    loaded: Option<Loaded>,
    /// Which suggestions are ticked, by index.
    ticked: Vec<bool>,
    saving: bool,
    error: Option<String>,
}

impl Folders {
    pub fn new(restored: bool) -> (Self, Task<Msg>) {
        let f = Folders { restored, loaded: None, ticked: Vec::new(), saving: false, error: None };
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
                    // With no demos anywhere yet, all of them: that's where CS2 will put them.
                    let none = l.suggested.iter().all(|s| s.demo_count == 0);
                    self.ticked = l.suggested.iter().map(|s| none || s.demo_count > 0).collect();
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
                return (
                    Task::perform(
                        async move {
                            for path in add {
                                client::library().add_demo_folder(pb::AddDemoFolderRequest { path }).await?;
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
        if !self.cs2_found() {
            body = body.push(
                row![
                    text("CS2 wasn't found on this PC.").color(style::MUTED),
                    button(text("Find CS2…")).on_press(Msg::FindCs2).padding(0).style(style::link),
                ]
                .spacing(10),
            );
        }
        body = body.push(
            container(
                column![
                    text("No demos yet?").size(15),
                    text("In CS2, open Watch, then Your Matches, and download the ones you want. CS2 saves them in its replays folder, and TopFrag Stats picks up new ones by itself.")
                        .size(14)
                        .color(style::MUTED),
                ]
                .spacing(3),
            )
            .padding(14)
            .width(Length::Fill)
            .style(style::card),
        );
        if let Some(e) = &self.error {
            body = body.push(text(e).color(style::LOSS_RED));
        }

        let can_continue = !self.saving && self.chosen() > 0;
        frame(
            1,
            "Where are your demos?",
            "Your stats come from these files. TopFrag Stats only reads them: it never changes, moves or uploads a demo.",
            super::scrolled(body.into()),
            footer(Some(Msg::Back), "Continue", can_continue.then_some(Msg::Continue)),
        )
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
            Ok(Loaded { suggested, watched, game: status.game })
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
